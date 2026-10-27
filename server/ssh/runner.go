package ssh

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/metadata"
	xssh "golang.org/x/crypto/ssh"
)

// The runner protocol.
//
// A runner connects over the same SSH transport as everything else, so it
// authenticates with a key and needs no token: the account it connects as decides
// which repositories it may run jobs for. One JSON object per line, one reply per
// request, on a single channel.
//
//	{"op":"lease"}                       -> {"run":{...}} or {}
//	{"op":"heartbeat","run":"<id>"}      -> {"ok":true|false}
//	{"op":"finish","run":"<id>"}         -> {"ok":true|false}
//
// A finish carries no result: the result is on the branch already. The runner
// uploads its log and artifacts, commits the attempt's record under
// `runs/<run id>/<attempt>/` together with any release pointers the build published,
// pushes that once, and only then says it is done. `pre-receive` is what accepts or
// refuses it, which is where the runner allowlist and the signature are checked; this
// channel can only close the lease and mirror what the push already established.
// Nothing here writes a result, so there is nothing here for the instance to vouch
// for.
//
// "ok":false means the lease is gone — another runner has the job — and the runner
// must stop rather than report a result nobody will record.

const (
	// eligibleFor is how long a session reuses its repository list. Access rules live
	// in the instance database and only change when an admin edits them, so a runner
	// re-derives its list on the roster's five-second beat instead of on every poll.
	eligibleFor = 5 * time.Second
	// maxLeaseWait caps what a runner may ask for. The wait is a hint — the lease
	// remains the database's decision — so all a long wait holds is one SSH channel.
	maxLeaseWait = 60 * time.Second
	// maxRunnerRequestBytes bounds one request line. A runner request is a few
	// hundred bytes of JSON; the field a hostile client would grow is --repos, and
	// each name in it is looked up against the instance's repositories. The bound
	// is per line, so a long-lived runner is not limited in total.
	maxRunnerRequestBytes = 1 << 20
)

// errRequestTooLarge ends a runner session whose request line outgrew the bound.
var errRequestTooLarge = errors.New("runner request line is too large")

// lineLimitReader fails once a single newline-terminated line passes limit bytes.
// It counts bytes as they cross the reader, so json.Decoder's internal buffering
// cannot hide a large request, and it resets at every newline so one oversized
// line is the only thing it refuses.
type lineLimitReader struct {
	r     io.Reader
	limit int64
	line  int64
}

func (l *lineLimitReader) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	for _, b := range p[:n] {
		if b == '\n' {
			l.line = 0
			continue
		}
		l.line++
		if l.line > l.limit {
			return 0, errRequestTooLarge
		}
	}
	return n, err
}

type runnerRequest struct {
	Op  string `json:"op"`
	Run string `json:"run"`
	// Repos narrows this session's leases to the repositories the runner was started
	// for (--repos). It is applied as an intersection with what the account's runner
	// allowlists grant, so it can only subtract: a runner cannot ask its way into a
	// repository no allowlist names. Empty means "no narrowing", which keeps the list
	// following allowlist edits instead of freezing it at connect time.
	Repos []string `json:"repos,omitempty"`
	// Labels are what this machine is (--label), and a job is only leased to a runner
	// carrying every label the job asked for with runs-on. They describe a machine, not
	// a permission: a runner that claims a label it does not have only hurts itself,
	// which is why this is a client claim where --repos is server-enforced.
	Labels []string `json:"labels,omitempty"`
	// Wait is how many seconds an idle lease may park before answering "nothing to
	// do". Zero answers at once, which is what a one-shot runner wants: it is here to
	// run the job it was started for, not to wait for the next one.
	Wait int `json:"wait,omitempty"`
}

type runnerStep struct {
	Name    string `json:"name"`
	Run     string `json:"run"`
	Timeout string `json:"timeout"`
}

type runnerJob struct {
	ID   string `json:"id"`
	Repo string `json:"repo"`
	SHA  string `json:"sha"`
	// Attempt is which try at this job this is. The record lives under it, so the
	// runner has to know the number it is reporting.
	Attempt int `json:"attempt"`
	// Ref, WorkflowSHA and StepsSHA are what the runner signs when the attempt ends:
	// the exact revision, the exact workflow file, and the digest of the steps that
	// were pinned when the job was queued. Without them the record could only say
	// "some job", which is not a statement anybody can check later.
	Ref         string       `json:"ref"`
	WorkflowSHA string       `json:"workflow_sha"`
	StepsSHA    string       `json:"steps_sha"`
	Branch      string       `json:"branch"`
	Workflow    string       `json:"workflow"`
	Job         string       `json:"job"`
	Steps       []runnerStep `json:"steps"`
	// Image is a registry reference or "file:<name>". For the latter, ImageDefinition
	// is the pinned recipe and ImageSHA is its digest; the runner builds it locally.
	Image           string `json:"image"`
	ImageFile       string `json:"image_file,omitempty"`
	ImageDefinition string `json:"image_definition,omitempty"`
	ImageSHA        string `json:"image_sha,omitempty"`
	// Env is the job's declared environment, pinned when the run was queued.
	Env map[string]string `json:"env,omitempty"`
	// Artifacts are the declared patterns the runner expands and uploads after the
	// steps succeed.
	Artifacts []string `json:"artifacts,omitempty"`
	// Tag is set for a tag-triggered run: the release being built. TagAnnotated says
	// whether that tag carries notes, which is what makes it a release.
	Tag          string `json:"tag,omitempty"`
	TagAnnotated bool   `json:"tag_annotated,omitempty"`
	// ReleaseArtifacts are the patterns that also publish to the tag's release.
	ReleaseArtifacts []string `json:"release_artifacts,omitempty"`
	// Pages is the site deploy this run performs, if any. The branch comes from
	// instance configuration, which is why it is in the payload rather than in the
	// ci.
	Pages *runnerPages `json:"pages,omitempty"`
}

type runnerPages struct {
	Path string `json:"path"`
	Ref  string `json:"ref"`
}

type runnerReply struct {
	Op    string     `json:"op"`
	Error string     `json:"error,omitempty"`
	Run   *runnerJob `json:"run,omitempty"`
	OK    bool       `json:"ok"`
	Lease int        `json:"lease,omitempty"`
	// Who am I: the account name this channel authenticated as. A runner answers
	// "ping" with this so it can say whose results it will be reporting, and so a
	// --repos filter can be checked against what the account may run.
	Name string `json:"name,omitempty"`
	// Repos are the repositories this account may run jobs for, sent with "ping" so
	// a runner started with --repos can find out at startup that its filter matches
	// nothing — a typo it would otherwise discover as a permanently idle runner —
	// instead of after the first build that never arrived.
	Repos []string `json:"repos,omitempty"`
}

// serveRunner answers one runner session until it disconnects.
func (s *Server) serveRunner(ch xssh.Channel, user string) {
	defer ch.Close()
	cfg := s.cfg
	if cfg.Runs == nil {
		_ = json.NewEncoder(ch).Encode(runnerReply{Op: "error", Error: "the run queue is not configured on this server"})
		return
	}
	dec := json.NewDecoder(&lineLimitReader{r: ch, limit: maxRunnerRequestBytes})
	enc := json.NewEncoder(ch)
	owner := user
	// Presence is one row per channel: a pool of three runners on one account is
	// three rows, and the row goes away when the channel does. Nothing else records
	// that a runner exists, so this is what the runners page shows.
	sessionID, err := id.New(time.Now().UTC())
	if err != nil {
		_ = enc.Encode(runnerReply{Op: "error", Error: err.Error()})
		return
	}
	if err := cfg.Runs.TouchSession(sessionID, user, nil, time.Now().UTC()); err != nil {
		cfg.Log.Warn("runner: cannot record the session", "user", user, "err", err)
	}
	defer cfg.Runs.DropSession(sessionID)
	// repos is this session's eligibility list, reused for one poll window. Reading
	// every repository's rules on every lease request is O(repos) per idle runner, and
	// the answer changes only when an admin edits an allowlist — so it is refreshed on
	// the same five-second beat the roster is, and not once per request.
	var repos []string
	var reposAt time.Time
	cfg.Log.Info("runner connected", "user", user)

	for {
		var req runnerRequest
		if err := dec.Decode(&req); err != nil {
			if errors.Is(err, errRequestTooLarge) {
				_ = enc.Encode(runnerReply{Op: "error", Error: fmt.Sprintf(
					"a runner request must fit in %d bytes", maxRunnerRequestBytes)})
				cfg.Log.Warn("runner: refused an oversized request", "user", user)
			}
			return // disconnected, or refused
		}
		switch req.Op {
		case "lease":
			now := time.Now().UTC()
			// A runner may only run jobs for repositories whose runner allowlist it is
			// on: running a job executes that repository's code, which is a bigger
			// power than writing to it.
			if reposAt.IsZero() || now.Sub(reposAt) > eligibleFor {
				list, err := s.runnableRepos(user)
				if err != nil {
					_ = enc.Encode(runnerReply{Op: "lease", Error: err.Error()})
					continue
				}
				repos, reposAt = list, now
			}
			// --repos narrows the grant. The intersection is computed here rather than
			// trusted from the runner, so the worst a hostile client can do is ask for
			// nothing — never for a repository no allowlist gave it.
			want := narrow(repos, req.Repos)
			// Take the wake-up before asking, so a run queued between the lease and the
			// wait closes a channel somebody is holding. Asking first and waiting second
			// loses exactly that race.
			wake := cfg.Runs.Work()
			lease := runs.LeaseRequest{
				Owner: owner, Repos: want, Labels: req.Labels,
				TTL: cfg.Lease, MaxPerRepo: cfg.MaxJobsPerRepo,
			}
			run, err := cfg.Runs.Lease(lease, now)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "lease", Error: err.Error()})
				continue
			}
			if run == nil && req.Wait > 0 {
				wait := time.Duration(req.Wait) * time.Second
				if wait > maxLeaseWait {
					wait = maxLeaseWait
				}
				select {
				case <-wake:
				case <-time.After(wait):
				}
				// Ask again rather than assume: the wake-up may belong to a job another
				// runner took first, and a lease is the only thing that hands work out.
				run, err = cfg.Runs.Lease(lease, time.Now().UTC())
				if err != nil {
					_ = enc.Encode(runnerReply{Op: "lease", Error: err.Error()})
					continue
				}
			}
			if run == nil {
				// An idle runner is still connected: refresh its presence so the page can
				// say "waiting for work" instead of showing a runner that vanished. The
				// labels ride along, because a runner waiting for the wrong kind of work
				// is exactly what this row is for.
				_ = cfg.Runs.TouchSession(sessionID, user, req.Labels, time.Now().UTC())
				_ = enc.Encode(runnerReply{Op: "lease", OK: true})
				continue
			}
			job := &runnerJob{
				ID: run.ID, Repo: run.Repo, SHA: run.SHA, Attempt: run.Attempts, Branch: run.Branch,
				Ref: run.Ref, Workflow: run.Workflow, WorkflowSHA: run.WorkflowSHA,
				StepsSHA: run.StepsSHA, Job: run.Job, Artifacts: run.Artifacts,
				Image: run.Image, ImageFile: run.ImageFile, ImageDefinition: run.ImageDefinition,
				ImageSHA: run.ImageSHA,
				Env:      run.Env,
				Tag:      run.Tag, TagAnnotated: run.TagAnnotated, ReleaseArtifacts: run.ReleaseArtifacts,
			}
			if run.PagesPath != "" {
				ref := cfg.PagesRef
				if ref == "" {
					ref = "pages"
				}
				job.Pages = &runnerPages{Path: run.PagesPath, Ref: ref}
			}
			for _, st := range run.Steps {
				job.Steps = append(job.Steps, runnerStep{Name: st.Name, Run: st.Run, Timeout: st.Timeout})
			}
			cfg.Log.Info("runner leased a job", "user", user, "repo", run.Repo,
				"job", run.Job, "sha", run.SHA[:8], "run", run.ID, "attempt", run.Attempts)
			_ = cfg.Runs.SessionWorking(sessionID, run.Repo, run.ID, time.Now().UTC())
			_ = enc.Encode(runnerReply{Op: "lease", OK: true, Run: job, Lease: int(cfg.Lease.Seconds())})

		case "heartbeat":
			// Liveness only: the lease is what a heartbeat buys. Presence is refreshed
			// here too, so a long build does not make its runner look gone.
			_ = cfg.Runs.TouchSession(sessionID, user, nil, time.Now().UTC())
			ok, err := cfg.Runs.Heartbeat(req.Run, owner, cfg.Lease, time.Now().UTC())
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "heartbeat", Error: err.Error()})
				continue
			}
			_ = enc.Encode(runnerReply{Op: "heartbeat", OK: ok})

		case "finish":
			// Nothing is created here. The runner's record is already on the branch,
			// checked by `pre-receive`; this closes the lease and mirrors the record
			// into the queue so a page or a gate needs no tree walk.
			//
			// The session goes idle either way: whether the finish is accepted or the
			// lease was already taken away, this runner is no longer building anything.
			_ = cfg.Runs.SessionIdle(sessionID, time.Now().UTC())
			run, err := cfg.Runs.Get(req.Run)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			if run == nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf("no run %s", req.Run)})
				continue
			}
			now := time.Now().UTC()
			// The queue may already have given this job away: a runner whose lease was
			// taken over is finishing an attempt somebody else owns.
			held, err := cfg.Runs.Held(run.ID, owner)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			if !held {
				_ = enc.Encode(runnerReply{Op: "finish", OK: false})
				continue
			}
			m, err := cfg.Repos.Open(run.Repo)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf("cannot open %s: %v", run.Repo, err)})
				continue
			}
			rec, err := runs.ReadRecord(m.Git(), metadata.Ref, run.ID)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf("cannot read the record for %s: %v", run.ID, err)})
				continue
			}
			switch {
			case rec == nil:
				_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf(
					"no record for run %s on %s: a runner reports a result by pushing %s, and nothing is recorded without one",
					run.ID, metadata.Ref, runs.RecordPath(run.ID, run.Attempts))})
				continue
			case rec.Attempt != run.Attempts:
				_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf(
					"the record for %s is attempt %d but this runner holds attempt %d",
					run.ID, rec.Attempt, run.Attempts)})
				continue
			case rec.Signer != user:
				_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf(
					"the record for %s was reported by another account; %s cannot finish it",
					run.ID, user)})
				continue
			}
			if len(rec.Artifacts) > 0 {
				ok, err := cfg.Runs.RecordArtifacts(run.ID, owner, rec.Artifacts)
				if err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
				if !ok {
					_ = enc.Encode(runnerReply{Op: "finish", OK: false})
					continue
				}
			}
			if rec.Log != nil {
				recorded, err := cfg.Runs.RecordLog(run.ID, owner, rec.Log.OID, rec.Log.Size, now)
				if err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
				if !recorded {
					_ = enc.Encode(runnerReply{Op: "finish", OK: false})
					continue
				}
			}
			// The machine and container environment are claims from the record, mirrored
			// under the same rule as the log and the artifacts: written only while this
			// runner still holds the lease, so a runner that was overtaken leaves no claim
			// behind.
			if mirrored, err := cfg.Runs.RecordEnvironment(run.ID, owner, rec.OS, rec.Arch,
				rec.Image, rec.ImageFile, rec.ImageSHA, rec.Runtime); err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			} else if !mirrored {
				_ = enc.Encode(runnerReply{Op: "finish", OK: false})
				continue
			}
			attested, err := cfg.Runs.RecordAttestation(run.ID, owner, runs.Attestation{
				Signer:   rec.Signer,
				CommitID: rec.Commit,
			}, now)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			if !attested {
				_ = enc.Encode(runnerReply{Op: "finish", OK: false})
				continue
			}
			ok, err := cfg.Runs.Finish(run.ID, owner, rec.Exit, now)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			cfg.Log.Info("run finished", "user", user, "run", run.ID, "exit", rec.Exit,
				"signer", rec.Signer, "commit", rec.Commit, "recorded", ok)
			_ = enc.Encode(runnerReply{Op: "finish", OK: ok})

		case "ping":
			reply := runnerReply{Op: "ping", OK: true, Name: user}
			// What this account may run, so a runner started with --repos can say at
			// startup that its filter matches nothing rather than idling in silence.
			if granted, gerr := s.runnableRepos(user); gerr == nil {
				reply.Repos = granted
			} else {
				cfg.Log.Warn("runner: cannot list runnable repositories", "user", user, "err", gerr)
			}
			_ = enc.Encode(reply)

		default:
			_ = enc.Encode(runnerReply{Op: req.Op, Error: "unknown op"})
		}
	}
}

// runnableRepos lists the repositories this account may execute jobs for.
func (s *Server) runnableRepos(name string) ([]string, error) {
	repos, err := s.cfg.Repos.List()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range repos {
		a, err := m.ACL()
		if err != nil {
			continue // a repository without readable rules grants nothing
		}
		// Whose results count is the same list as whose job may be leased: running a
		// job executes that repository's code, and a result from an account the
		// repository will not count is only worth refusing here rather than after
		// the build.
		if a.CanReport(name) {
			out = append(out, m.Name)
		}
	}
	return out, nil
}

// narrow keeps only the repositories a runner asked for, and is the whole of what
// --repos is allowed to do. The granted list is what the account's runner allowlists
// produce; the asked list comes from the client. Intersecting them means the worst a
// client can do is run less than it was allowed to — the alternative, honouring the
// client's list, would make an SSH flag an access-control decision.
//
// An empty asked list means "no narrowing" rather than "nothing": that is what a runner
// without --repos sends, and it keeps such a runner following allowlist edits instead
// of freezing its list at connect time. Asked names that were never granted simply
// disappear, which the runner reports on startup because it can see both lists.
func narrow(granted, asked []string) []string {
	if len(asked) == 0 {
		return granted
	}
	want := make(map[string]bool, len(asked))
	for _, r := range asked {
		want[r] = true
	}
	out := make([]string, 0, len(granted))
	for _, r := range granted {
		if want[r] {
			out = append(out, r)
		}
	}
	return out
}

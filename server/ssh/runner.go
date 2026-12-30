package ssh

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/internal/coverage"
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
//	{"op":"log","run":"<id>","log":{...}} -> {"ok":true|false,"log_size":N}
//	{"op":"step","run":"<id>","step":{...}} -> {"ok":true|false}
//	{"op":"finish","run":"<id>","record":{...}} -> {"ok":true|false}
//
// A finish carries the attempt's record: the runner uploads its log, artifacts and
// coverage report, then sends the record on this channel. The server checks that it
// names the account that holds the lease, that it describes the job the queue handed
// out, and that every log, artifact and coverage pointer exists in the object store.
// It then stores the attempt, any parsed coverage, and the run's result in one
// transaction. The record is not a git commit; CI history is instance-local.
//
// A tagged build that publishes release artifacts still pushes the release pointers
// to the metadata branch after the record is stored. Releases are product metadata,
// not CI history.
//
// "ok":false means the lease is gone — another runner has the job — and the runner
// must stop rather than report a result nobody will record. A retry of the same
// record after a lost reply is answered "ok":true, because the bytes are already
// stored and the attempt is append-only.

const (
	// eligibleFor is how long a session reuses its repository list. Access rules live
	// in the instance database and only change when an admin edits them, so a runner
	// re-derives its list on the roster's five-second beat instead of on every poll.
	eligibleFor = 5 * time.Second
	// maxLeaseWait caps what a runner may ask for. The wait is a hint — the lease
	// remains the database's decision — so all a long wait holds is one SSH channel.
	maxLeaseWait = 60 * time.Second
	// maxRunnerRequestBytes bounds one request line. A lease is small, but a finish
	// carries the attempt's steps and artifact names, so the bound has room for a
	// run at the artifact cap. It is per line, so a long-lived runner is not limited
	// in total.
	maxRunnerRequestBytes = 4 << 20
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
	// role grants, so it can only subtract: a runner cannot ask its way into a
	// repository no role names. Empty means "no narrowing", which keeps the list
	// following role edits instead of freezing it at connect time.
	Repos []string `json:"repos,omitempty"`
	// Labels are what this machine is (--label), and a job is only leased to a runner
	// carrying every label the job asked for with runs-on. They describe a machine, not
	// a permission: a runner that claims a label it does not have only hurts itself,
	// which is why this is a client claim where --repos is server-enforced.
	Labels []string `json:"labels,omitempty"`
	// Guests are the platform/architecture pairs this runner can execute, as
	// `linux/arm64` strings. A job is only leased to a runner advertising the pair
	// it declared with platform: and architecture:. Like a label, this is a client
	// claim; the executor still checks the image's own guest before it starts.
	Guests []string `json:"guests,omitempty"`
	// Network is the network this machine can give, derived from --network.
	// A job that declares `network: bridge` is only leased to a runner that says it can
	// provide one, so the job waits for a capable machine instead of running without
	// the network it asked for. A runner that claims more than it can give only fails
	// its own jobs, which is the same trade as a label.
	Network string `json:"network,omitempty"`
	// Policy reports that this runner can enforce a host-side egress policy. A job
	// that declares a policy is only leased to a runner that says it can enforce one.
	Policy bool `json:"policy,omitempty"`
	// Version is the runner binary's version, reported with ping and every lease so
	// the admin page can tell an old agent from a current one.
	Version string `json:"version,omitempty"`
	// Host is the runner's machine name and HostPlatform its OS/architecture, so
	// sessions sharing an account can be told apart.
	Host         string `json:"host,omitempty"`
	HostPlatform string `json:"host_platform,omitempty"`
	// Wait is how many seconds an idle lease may park before answering "nothing to
	// do". Zero answers at once, which is what a one-shot runner wants: it is here to
	// run the job it was started for, not to wait for the next one.
	Wait int `json:"wait,omitempty"`
	// Record is the attempt's result, sent with finish. The runner no longer
	// publishes it to Git: this channel is where the server receives it, checks it
	// against the lease, and stores it.
	Record *runs.Record `json:"record,omitempty"`
	// Log is one chunk of the attempt's log, sent while the job runs.
	Log *runnerLogChunk `json:"log,omitempty"`
	// Step is one live step transition, sent while the job runs. The finish
	// record remains the authoritative step list.
	Step *runs.StepEvent `json:"step,omitempty"`
}

// runnerLogChunk is one piece of an attempt's log. Offset is where it starts in
// the attempt's file, so the server can refuse a gap or a duplicate.
type runnerLogChunk struct {
	Attempt int    `json:"attempt"`
	Offset  int64  `json:"offset"`
	Data    []byte `json:"data"`
}

// runnerCredential is the private half of a run's key. It is delivered once, written
// into the job's run directory, and never stored by the instance.
type runnerCredential struct {
	PrivateKey  string `json:"private_key"`
	Fingerprint string `json:"fingerprint"`
}

// runnerSecret is one delivered value and the version it came from, so the attempt
// record can say which value ran without carrying it.
type runnerSecret struct {
	Version int    `json:"version"`
	Value   string `json:"value"`
	// Source names the caller-repository secret a shared job definition alias read.
	Source string `json:"source,omitempty"`
}

// runnerSecretIssue is a declared secret the repository could not supply. Reason is
// empty when the reason is simply that nobody has stored that name.
type runnerSecretIssue struct {
	Name   string `json:"name"`
	Source string `json:"source,omitempty"`
	Reason string `json:"reason,omitempty"`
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
	// Trigger and EventPayload are the pinned event that requested this run. The
	// runner writes the payload into a file and sets VOLE_EVENT, VOLE_EVENT_ACTION
	// and VOLE_EVENT_PATH; it is data, never an interpolated command.
	Trigger       string `json:"trigger,omitempty"`
	TriggerAction string `json:"trigger_action,omitempty"`
	EventPayload  string `json:"event_payload,omitempty"`
	// Network is the isolation the job asked for with `network:`, or empty when the
	// workflow did not say. The runner applies it to the container it starts, so a job
	// that asks for none gets none even on a machine that could provide a bridge.
	Network string `json:"network,omitempty"`
	// Policy, PolicyFile, PolicyDefinition and PolicySHA are the pinned egress policy
	// declaration. A runner refuses a job whose policy it cannot enforce or validate
	// rather than running it with unrestricted NAT.
	Policy           string `json:"policy,omitempty"`
	PolicyFile       string `json:"policy_file,omitempty"`
	PolicyDefinition string `json:"policy_definition,omitempty"`
	PolicySHA        string `json:"policy_sha,omitempty"`
	// Bot is the account this job acts as, and Credential is the key it may do it with.
	// The private half is here and nowhere else: the queue holds the public half and
	// the account name, so a credential can be refused the moment the run ends.
	Bot        string            `json:"bot,omitempty"`
	Credential *runnerCredential `json:"credential,omitempty"`
	// CredentialError says the job asked to act as an account it cannot have. The
	// runner fails the job with this line rather than running it without the key,
	// because a step that cannot write is a broken job, not a degraded one.
	CredentialError string `json:"credential_error,omitempty"`
	// HostKey is where to find the instance when the job pushes, paired with the
	// credential above.
	HostKey string `json:"host_key,omitempty"`
	// Timeout is the job's budget as a duration string, or empty when it has none.
	Timeout string `json:"timeout,omitempty"`
	// Image is a registry reference or "file:<name>". For the latter, ImageDefinition
	// is the pinned recipe and ImageSHA is its digest; the runner builds it locally.
	Image             string `json:"image"`
	ImageFile         string `json:"image_file,omitempty"`
	ImageDefinition   string `json:"image_definition,omitempty"`
	ImageSHA          string `json:"image_sha,omitempty"`
	ImageRepo         string `json:"image_repo,omitempty"`
	ImagePath         string `json:"image_path,omitempty"`
	ImageRef          string `json:"image_ref,omitempty"`
	ImageRequestedRef string `json:"image_requested_ref,omitempty"`
	// Library provenance and pinned .vole/ tree for a job from a shared definition. Empty
	// for ordinary jobs.
	LibraryRepo           string           `json:"library_repo,omitempty"`
	LibraryPath           string           `json:"library_path,omitempty"`
	LibraryRef            string           `json:"library_ref,omitempty"`
	LibraryRequestedRef   string           `json:"library_requested_ref,omitempty"`
	LibraryWorkflowSHA    string           `json:"library_workflow_sha,omitempty"`
	LibraryWorkflowDigest string           `json:"library_workflow_digest,omitempty"`
	LibraryDigest         string           `json:"library_digest,omitempty"`
	LibraryFiles          []ci.LibraryFile `json:"library_files,omitempty"`
	// Platform and Architecture are the guest the run asked for, pinned when it was
	// queued. The runner refuses the lease if its executor cannot boot the pair, and
	// the paca executor checks the image against it before a VM starts.
	Platform     string `json:"platform"`
	Architecture string `json:"architecture"`
	// Env is the job's declared environment, pinned when the run was queued.
	Env map[string]string `json:"env,omitempty"`
	// Secrets are the values the job declared that this repository has, and Missing
	// are the names it declared that it does not. A missing name is not a failure:
	// the variable is left unset and the runner says so at the top of the log. The
	// values travel here and nowhere else — the queue row holds the names only.
	Secrets map[string]runnerSecret `json:"secrets,omitempty"`
	Missing []runnerSecretIssue     `json:"missing_secrets,omitempty"`
	// Artifacts are the declared patterns the runner expands and uploads after the
	// steps succeed.
	Artifacts []string `json:"artifacts,omitempty"`
	// ArtifactDecls are the full declarations with optional names and release
	// flags. A named declaration becomes an immutable artifact set a later job or
	// workflow can pin as an input.
	ArtifactDecls []runnerArtifactDecl `json:"artifact_decls,omitempty"`
	// Inputs are the pinned artifact sets the runner materializes before its first
	// step. InputError is a resolution failure; the runner fails setup with it
	// instead of running without a declared input.
	Inputs     []runnerInput `json:"inputs,omitempty"`
	InputError string        `json:"input_error,omitempty"`
	// CoveragePath and CoverageFormat name the coverage report the runner uploads.
	CoveragePath   string `json:"coverage_path,omitempty"`
	CoverageFormat string `json:"coverage_format,omitempty"`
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

type runnerArtifactDecl struct {
	Name    string `json:"name,omitempty"`
	Path    string `json:"path"`
	Release bool   `json:"release,omitempty"`
}

type runnerInputFile struct {
	Name string `json:"name"`
	OID  string `json:"oid"`
	Size int64  `json:"size"`
	Mode uint32 `json:"mode,omitempty"`
}

type runnerInput struct {
	Artifact        string            `json:"artifact"`
	Path            string            `json:"path"`
	ProducerRun     string            `json:"producer_run"`
	ProducerAttempt int               `json:"producer_attempt"`
	ProducerJob     string            `json:"producer_job,omitempty"`
	Digest          string            `json:"digest"`
	Files           []runnerInputFile `json:"files"`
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
	// LogSize is how much of the log the server has after a log chunk.
	LogSize int64 `json:"log_size,omitempty"`
	// Cancel names the account that asked this running job to stop. It rides the
	// heartbeat reply, so stopping a run needs no new traffic and a runner too old to
	// know the field ignores it. Empty means nobody has asked.
	Cancel string `json:"cancel,omitempty"`
}

// serveRunner answers one runner session until it disconnects.
func (s *Server) serveRunner(ch Session, user string) {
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
	if err := cfg.Runs.TouchSession(sessionID, user, runs.SessionCapabilities{}, time.Now().UTC()); err != nil {
		cfg.Log.Warn("runner: cannot record the session", "user", user, "err", err)
	}
	defer func() {
		if err := cfg.Runs.DropSession(sessionID); err != nil {
			cfg.Log.Warn("runner: cannot drop session", "session", sessionID, "err", err)
		}
	}()
	// repos is this session's eligibility list, reused for one poll window. Reading
	// every repository's rules on every lease request is O(repos) per idle runner, and
	// the answer changes only when an admin edits a role — so it is refreshed on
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
			// A malformed guest pair would simply match nothing and leave the runner
			// looking healthy while every job stayed queued, so it is refused here.
			guests, err := ci.ParseGuests(req.Guests)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "lease", Error: fmt.Sprintf("guests: %v", err)})
				continue
			}
			var guestStrings []string
			if req.Guests != nil {
				guestStrings = ci.GuestStrings(guests)
			}
			// Record what this session can take before it leases or parks. A runner
			// that gets work immediately would otherwise keep the empty row created at
			// connect for the whole job, and the page would call it "any guest" with no
			// network instead of showing why it can or cannot take a job.
			if err := cfg.Runs.TouchSession(sessionID, user, runs.SessionCapabilities{
				Labels: req.Labels, Guests: guestStrings, RepoFilter: req.Repos,
				Network: req.Network, Version: req.Version, Host: req.Host, HostPlatform: req.HostPlatform,
			}, now); err != nil {
				cfg.Log.Warn("runner: cannot record capabilities", "user", user, "err", err)
			}
			// A runner may only run jobs for repositories where its account holds the
			// runner role: running a job executes that repository's code, which is a
			// bigger power than writing to it.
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
			// nothing — never for a repository no role gave it.
			want := narrow(repos, req.Repos)
			// Take the wake-up before asking, so a run queued between the lease and the
			// wait closes a channel somebody is holding. Asking first and waiting second
			// loses exactly that race.
			wake := cfg.Runs.Work()
			lease := runs.LeaseRequest{
				Owner: owner, Repos: want, Labels: req.Labels, Guests: guestStrings,
				Network: req.Network, Policy: req.Policy,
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
				case <-s.done:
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
				// capabilities were recorded before the wait, so this only refreshes the
				// timestamp.
				_ = cfg.Runs.TouchSession(sessionID, user, runs.SessionCapabilities{}, time.Now().UTC())
				_ = enc.Encode(runnerReply{Op: "lease", OK: true})
				continue
			}
			// The values are resolved here, at the moment the job is handed out, so
			// the queue never holds one and a rotation between queueing and leasing
			// delivers the value the job actually ran with.
			secrets, missing := s.leaseSecrets(run, user)
			inputs, inputErr := s.resolveInputs(run)
			artifactDecls := make([]runnerArtifactDecl, 0, len(run.ArtifactDecls))
			for _, d := range run.ArtifactDecls {
				artifactDecls = append(artifactDecls, runnerArtifactDecl{Name: d.Name, Path: d.Path, Release: d.Release})
			}
			job := &runnerJob{
				ID: run.ID, Repo: run.Repo, SHA: run.SHA, Attempt: run.Attempts, Branch: run.Branch,
				Ref: run.Ref, Workflow: run.Workflow, WorkflowSHA: run.WorkflowSHA,
				StepsSHA: run.StepsSHA, Job: run.Job, Artifacts: run.Artifacts,
				ArtifactDecls: artifactDecls, Inputs: inputs, InputError: inputErr,
				CoveragePath: run.CoveragePath, CoverageFormat: run.CoverageFormat,
				Trigger: run.Trigger, TriggerAction: run.TriggerAction, EventPayload: run.EventPayload,
				Image: run.Image, ImageFile: run.ImageFile, ImageDefinition: run.ImageDefinition,
				ImageSHA: run.ImageSHA, ImageRepo: run.ImageRepo, ImagePath: run.ImagePath, ImageRef: run.ImageRef, ImageRequestedRef: run.ImageRequestedRef,
				LibraryRepo: run.LibraryRepo, LibraryPath: run.LibraryPath, LibraryRef: run.LibraryRef, LibraryRequestedRef: run.LibraryRequestedRef,
				LibraryWorkflowSHA: run.LibraryWorkflowSHA, LibraryWorkflowDigest: run.LibraryWorkflowDigest,
				LibraryDigest: run.LibraryDigest, LibraryFiles: run.LibraryFiles,
				Platform: run.Platform, Architecture: run.Architecture,
				Network: run.Network,
				Policy:  run.Policy, PolicyFile: run.PolicyFile, PolicyDefinition: run.PolicyDefinition, PolicySHA: run.PolicySHA,
				Timeout: run.Timeout,
				Env:     run.Env,
				Secrets: secrets, Missing: missing,
				Tag: run.Tag, TagAnnotated: run.TagAnnotated, ReleaseArtifacts: run.ReleaseArtifacts,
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
			// A job that acts as a bot gets a key for this run only. The account and
			// the repository are pinned in the row, so the hook can refuse a write that
			// the account's role would not allow and the key stops working when the run
			// ends. A bot that cannot be used fails the job here rather than at its
			// first push, which is a much better place to learn it.
			if run.Bot != "" {
				cred, hostKey, reason := s.mintCredential(run, now)
				if reason != "" {
					job.CredentialError = reason
				} else {
					job.Bot, job.Credential, job.HostKey = run.Bot, cred, hostKey
				}
			}
			cfg.Log.Info("runner leased a job", "user", user, "repo", run.Repo,
				"job", run.Job, "sha", run.SHA[:8], "run", run.ID, "attempt", run.Attempts)
			_ = cfg.Runs.SessionWorking(sessionID, run.Repo, run.ID, time.Now().UTC())
			_ = enc.Encode(runnerReply{Op: "lease", OK: true, Run: job, Lease: int(cfg.Lease.Seconds())})

		case "log":
			if req.Log == nil {
				_ = enc.Encode(runnerReply{Op: "log", Error: "a log request carries no chunk"})
				continue
			}
			run, err := cfg.Runs.Get(req.Run)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "log", Error: err.Error()})
				continue
			}
			if run == nil {
				_ = enc.Encode(runnerReply{Op: "log", Error: fmt.Sprintf("no run %s", req.Run)})
				continue
			}
			if req.Log.Attempt != run.Attempts {
				_ = enc.Encode(runnerReply{Op: "log", Error: fmt.Sprintf(
					"%s: the log is attempt %d but this runner holds attempt %d",
					req.Run, req.Log.Attempt, run.Attempts)})
				continue
			}
			held, err := cfg.Runs.Held(run.ID, owner)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "log", Error: err.Error()})
				continue
			}
			if !held {
				_ = enc.Encode(runnerReply{Op: "log", OK: false})
				continue
			}
			if cfg.Logs == nil {
				_ = enc.Encode(runnerReply{Op: "log", Error: "this instance has no log directory"})
				continue
			}
			size, err := cfg.Logs.Append(run.Repo, run.ID, req.Log.Attempt, req.Log.Offset, req.Log.Data)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "log", Error: err.Error()})
				continue
			}
			if ok, err := cfg.Runs.RecordLogSize(run.ID, owner, req.Log.Attempt, size, time.Now().UTC()); err != nil {
				_ = enc.Encode(runnerReply{Op: "log", Error: err.Error()})
				continue
			} else if !ok {
				_ = enc.Encode(runnerReply{Op: "log", OK: false})
				continue
			}
			_ = enc.Encode(runnerReply{Op: "log", OK: true, LogSize: size})

		case "step":
			if req.Step == nil {
				_ = enc.Encode(runnerReply{Op: "step", Error: "a step request carries no event"})
				continue
			}
			run, err := cfg.Runs.Get(req.Run)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "step", Error: err.Error()})
				continue
			}
			if run == nil {
				_ = enc.Encode(runnerReply{Op: "step", Error: fmt.Sprintf("no run %s", req.Run)})
				continue
			}
			if req.Step.Attempt != run.Attempts {
				_ = enc.Encode(runnerReply{Op: "step", Error: fmt.Sprintf(
					"%s: the step is attempt %d but this runner holds attempt %d",
					req.Run, req.Step.Attempt, run.Attempts)})
				continue
			}
			// Step 0 is the runner's own setup, which no workflow step can be: the
			// workflow's steps are numbered from 1. Every other event has to name a
			// step the pinned workflow declared.
			switch {
			case req.Step.Number == 0 && req.Step.Name != runs.SetupStepName:
				_ = enc.Encode(runnerReply{Op: "step", Error: fmt.Sprintf(
					"%s: the setup step is named %q", req.Run, req.Step.Name)})
				continue
			case req.Step.Number < 0 || req.Step.Number > len(run.Steps):
				_ = enc.Encode(runnerReply{Op: "step", Error: fmt.Sprintf(
					"%s: step %d does not match the pinned workflow", req.Run, req.Step.Number)})
				continue
			case req.Step.Number > 0 && run.Steps[req.Step.Number-1].Name != req.Step.Name:
				_ = enc.Encode(runnerReply{Op: "step", Error: fmt.Sprintf(
					"%s: step %d does not match the pinned workflow", req.Run, req.Step.Number)})
				continue
			}
			if !validStepStatus(req.Step.Status) {
				_ = enc.Encode(runnerReply{Op: "step", Error: fmt.Sprintf(
					"%s: step %d has status %q", req.Run, req.Step.Number, req.Step.Status)})
				continue
			}
			ok, err := cfg.Runs.RecordStepEvent(run.ID, owner, *req.Step, time.Now().UTC())
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "step", Error: err.Error()})
				continue
			}
			_ = enc.Encode(runnerReply{Op: "step", OK: ok})

		case "heartbeat":
			// Liveness only: the lease is what a heartbeat buys. Presence is refreshed
			// here too, so a long build does not make its runner look gone. A stop request
			// rides the same reply rather than a new message: the runner already asks this
			// question every few seconds, and a runner that does not know the field keeps
			// working exactly as before.
			_ = cfg.Runs.TouchSession(sessionID, user, runs.SessionCapabilities{}, time.Now().UTC())
			held, cancelBy, err := cfg.Runs.Heartbeat(req.Run, owner, cfg.Lease, time.Now().UTC())
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "heartbeat", Error: err.Error()})
				continue
			}
			_ = enc.Encode(runnerReply{Op: "heartbeat", OK: held, Cancel: cancelBy})

		case "finish":
			// The result arrives here, not on the metadata branch. The record is
			// checked against the lease and the job it claims to describe, then
			// stored with the run's status in one transaction.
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
			if req.Record == nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf(
					"%s: this runner did not send a record; upgrade the runner and the server together", req.Run)})
				continue
			}
			if req.Record.Attempt != run.Attempts {
				_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf(
					"%s: the record is attempt %d but this runner holds attempt %d",
					req.Run, req.Record.Attempt, run.Attempts)})
				continue
			}
			if req.Record.Signer != owner {
				_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf(
					"%s: the record names %s as the reporter, but %s reported it",
					req.Run, req.Record.Signer, owner)})
				continue
			}
			if err := checkRecordPointers(cfg.LFS, run.Repo, *req.Record); err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			cov := parseCoverage(cfg, run, *req.Record)
			if req.Record.LogSize == 0 {
				// A failed stream leaves a partial file, and an attempt that produced
				// no output leaves none. Either way the result names no log.
				if cfg.Logs != nil {
					if err := cfg.Logs.Remove(run.Repo, run.ID, req.Record.Attempt); err != nil {
						_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
						continue
					}
				}
			} else {
				if cfg.Logs == nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: "this instance has no log directory"})
					continue
				}
				size, err := cfg.Logs.Size(run.Repo, run.ID, req.Record.Attempt)
				if err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
				if size != req.Record.LogSize {
					_ = enc.Encode(runnerReply{Op: "finish", Error: fmt.Sprintf(
						"%s: the log is %d bytes but the record says %d",
						req.Run, size, req.Record.LogSize)})
					continue
				}
				if err := cfg.Logs.Sync(run.Repo, run.ID, req.Record.Attempt); err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
			}
			ok, err := cfg.Runs.RecordAttemptWithCoverage(run.ID, owner, *req.Record, cov, time.Now().UTC())
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			// The run is over, so the key it could act with is over too. The expiry would
			// catch it eventually; this is the part that does not wait.
			if err := cfg.Runs.DropRunCredentials(run.ID); err != nil {
				cfg.Log.Warn("runner: cannot drop the run credential", "run", run.ID, "err", err)
			}
			cfg.Log.Info("run finished", "user", user, "run", run.ID, "exit", req.Record.Exit,
				"signer", req.Record.Signer, "recorded", ok)
			// A stored result is the moment an armed landing was waiting for. The
			// call only signals: the gate itself runs off this session.
			if ok && cfg.RunFinished != nil {
				cfg.RunFinished()
			}
			_ = enc.Encode(runnerReply{Op: "finish", OK: ok})

		case "ping":
			// A runner may also announce its capabilities with the identity query,
			// so the page is right from the first connection rather than the first
			// idle lease. An older runner sends none and leaves the row as it was.
			if len(req.Guests) > 0 || len(req.Labels) > 0 || len(req.Repos) > 0 || req.Network != "" ||
				req.Version != "" || req.Host != "" || req.HostPlatform != "" {
				var guestStrings []string
				if req.Guests != nil {
					guests, err := ci.ParseGuests(req.Guests)
					if err != nil {
						_ = enc.Encode(runnerReply{Op: "ping", Error: fmt.Sprintf("guests: %v", err)})
						continue
					}
					guestStrings = ci.GuestStrings(guests)
				}
				if err := cfg.Runs.TouchSession(sessionID, user, runs.SessionCapabilities{
					Labels: req.Labels, Guests: guestStrings, RepoFilter: req.Repos,
					Network: req.Network, Version: req.Version, Host: req.Host, HostPlatform: req.HostPlatform,
				}, time.Now().UTC()); err != nil {
					cfg.Log.Warn("runner: cannot record capabilities", "user", user, "err", err)
				}
			}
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

func validStepStatus(status string) bool {
	switch status {
	case runs.StatusRunning, runs.StatusSuccess, runs.StatusFailed, runs.StatusCanceled:
		return true
	}
	return false
}

// checkRecordPointers refuses a record whose log or artifacts are not actually in
// the object store. A push used to be checked for pointer hygiene at the boundary;
// the finish channel is the boundary now.
func checkRecordPointers(objects *lfs.Store, repoName string, rec runs.Record) error {
	for _, a := range rec.Artifacts {
		if err := checkPointer(objects, repoName, lfs.Pointer{OID: a.OID, Size: a.Size}); err != nil {
			return fmt.Errorf("artifact %s: %w", a.Name, err)
		}
	}
	for _, set := range rec.ArtifactSets {
		for _, a := range set.Files {
			if err := checkPointer(objects, repoName, lfs.Pointer{OID: a.OID, Size: a.Size}); err != nil {
				return fmt.Errorf("artifact set %s file %s: %w", set.Name, a.Name, err)
			}
		}
	}
	if c := rec.Coverage; c != nil {
		if err := checkPointer(objects, repoName, lfs.Pointer{OID: c.OID, Size: c.Size}); err != nil {
			return fmt.Errorf("coverage report %s: %w", c.Path, err)
		}
	}
	return nil
}

// parseCoverage reads the raw coverage report the finish record points at and
// builds the canonical model the server stores. A parse failure is recorded on the
// attempt rather than failing the finish: the test result is still real evidence
// about the commit.
func parseCoverage(cfg Config, run *runs.Run, rec runs.Record) *runs.CoverageResult {
	if rec.Coverage == nil {
		return nil
	}
	if cfg.LFS == nil {
		return &runs.CoverageResult{Err: "this instance has no object store for the coverage report"}
	}
	f, _, err := cfg.LFS.Open(run.Repo, rec.Coverage.OID)
	if err != nil {
		return &runs.CoverageResult{Err: "cannot open coverage report: " + err.Error()}
	}
	defer f.Close()
	var opts coverage.Options
	if cfg.Repos != nil {
		if m, err := cfg.Repos.Meta(run.Repo); err == nil {
			if mod, err := m.Git().BlobAt(run.SHA, "go.mod"); err == nil {
				opts.ModulePath = coverage.ModulePath(mod)
			}
		}
	}
	rep, err := coverage.Parse(rec.Coverage.Format, f, opts)
	if err != nil {
		return &runs.CoverageResult{Err: err.Error()}
	}
	return &runs.CoverageResult{Report: rep}
}

func checkPointer(objects *lfs.Store, repoName string, p lfs.Pointer) error {
	if objects == nil {
		return fmt.Errorf("this instance has no object store for run outputs")
	}
	size, err := objects.Stat(repoName, p.OID)
	if err != nil {
		return fmt.Errorf("object %s is missing: %w", p.OID, err)
	}
	if size != p.Size {
		return fmt.Errorf("object %s is %d bytes, pointer says %d", p.OID, size, p.Size)
	}
	return nil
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
// --repos is allowed to do. The granted list is what the account's runner role
// produces; the asked list comes from the client. Intersecting them means the worst a
// client can do is run less than it was allowed to — the alternative, honouring the
// client's list, would make an SSH flag an access-control decision.
//
// An empty asked list means "no narrowing" rather than "nothing": that is what a runner
// without --repos sends, and it keeps such a runner following role edits instead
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

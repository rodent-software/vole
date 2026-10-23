package sshserver

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rodent-software/vole/internal/lfs"
	"github.com/rodent-software/vole/internal/runs"
	"golang.org/x/crypto/ssh"
)

// maxRunArtifacts bounds one run's output list. It is a page of downloads, not a
// package index.
const maxRunArtifacts = 64

// The runner protocol.
//
// A runner connects over the same SSH transport as everything else, so it
// authenticates with a key and needs no token: the account it connects as decides
// which repositories it may run jobs for. One JSON object per line, one reply per
// request, on a single channel.
//
//	{"op":"lease"}                                   -> {"run":{...}} or {}
//	{"op":"heartbeat","run":"<id>"}                  -> {"ok":true|false}
//	{"op":"finish","run":"<id>","exit":0,
//	 "log_oid":"<sha256>","log_size":1234}          -> {"ok":true|false}
//
// "ok":false means the lease is gone — another runner has the job — and the runner
// must stop rather than report a result nobody will record.
//
// A log is not streamed. The runner uploads its own bytes through the same
// git-lfs-transfer put-object path it uses for artifacts, and names the object here:
// the id is computed from the content by the party that produced it, so the
// archived log is something that party can attest to rather than a record the
// server assembled.

type runnerRequest struct {
	Op   string `json:"op"`
	Run  string `json:"run"`
	Exit int    `json:"exit"`
	// LogOID names the log object the runner uploaded for this attempt, and
	// LogSize is how many bytes it holds. Both are absent when a log could not be
	// stored: a result is worth recording even when its output is not.
	LogOID  string `json:"log_oid,omitempty"`
	LogSize int64  `json:"log_size,omitempty"`
	// Artifacts arrive with the finish, not as a separate call: a job's outputs
	// and its result are one fact, so there is no window in which a successful run
	// has no artifacts or a failed one has some.
	Artifacts []runnerArtifact `json:"artifacts,omitempty"`
	// Finished is the runner's own unix time for when the attempt ended, and
	// Signature is its signature over the claim that includes it. A finish without
	// a signature is refused: an unattributed result is what the queue already had,
	// and the runner is the only party that can be held to it.
	Finished  int64  `json:"finished,omitempty"`
	Signature []byte `json:"signature,omitempty"`
}

type runnerArtifact struct {
	Name string `json:"name"`
	OID  string `json:"oid"`
	Size int64  `json:"size"`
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
	// Ref, WorkflowSHA and StepsSHA are what the runner signs when the attempt ends:
	// the exact revision, the exact workflow file, and the digest of the steps that
	// were pinned when the job was queued. Without them the claim could only say
	// "some job", which is not a statement anybody can check later.
	Ref         string       `json:"ref"`
	WorkflowSHA string       `json:"workflow_sha"`
	StepsSHA    string       `json:"steps_sha"`
	Branch      string       `json:"branch"`
	Workflow    string       `json:"workflow"`
	Job         string       `json:"job"`
	Steps       []runnerStep `json:"steps"`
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
	// workflow.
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
	// Who am I: the account this channel authenticated as, and the fingerprints of
	// its keys. A runner answers "ping" with these so it can check, before it runs
	// anything, that the key it is going to sign with is one the server will accept.
	// Learning that after a ten-minute build is too late to be useful.
	Account string   `json:"account,omitempty"`
	Name    string   `json:"name,omitempty"`
	Keys    []string `json:"keys,omitempty"`
}

// serveRunner answers one runner session until it disconnects.
func (s *Server) serveRunner(ch ssh.Channel, user, accountID string) {
	defer ch.Close()
	cfg := s.cfg
	if cfg.Runs == nil {
		_ = json.NewEncoder(ch).Encode(runnerReply{Op: "error", Error: "the run queue is not configured on this server"})
		return
	}
	dec := json.NewDecoder(ch)
	enc := json.NewEncoder(ch)
	owner := accountID
	cfg.Log.Info("runner connected", "user", user)

	for {
		var req runnerRequest
		if err := dec.Decode(&req); err != nil {
			return // disconnected
		}
		switch req.Op {
		case "lease":
			// A runner may only run jobs for repositories it administers: running a
			// job executes that repository's code, which is a bigger power than
			// writing to it.
			repos, err := s.runnableRepos(accountID)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "lease", Error: err.Error()})
				continue
			}
			run, err := cfg.Runs.Lease(owner, repos, cfg.Lease, time.Now().UTC())
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "lease", Error: err.Error()})
				continue
			}
			if run == nil {
				_ = enc.Encode(runnerReply{Op: "lease", OK: true})
				continue
			}
			job := &runnerJob{
				ID: run.ID, Repo: run.Repo, SHA: run.SHA, Branch: run.Branch,
				Ref: run.Ref, Workflow: run.Workflow, WorkflowSHA: run.WorkflowSHA,
				StepsSHA: run.StepsSHA, Job: run.Job, Artifacts: run.Artifacts,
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
			cfg.Log.Info("runner leased a job", "user", user, "repo", run.Repo,
				"job", run.Job, "sha", run.SHA[:8], "run", run.ID, "attempt", run.Attempts)
			_ = enc.Encode(runnerReply{Op: "lease", OK: true, Run: job, Lease: int(cfg.Lease.Seconds())})

		case "heartbeat":
			// Liveness only: the lease is what a heartbeat buys.
			ok, err := cfg.Runs.Heartbeat(req.Run, owner, cfg.Lease, time.Now().UTC())
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "heartbeat", Error: err.Error()})
				continue
			}
			_ = enc.Encode(runnerReply{Op: "heartbeat", OK: ok})

		case "finish":
			// Everything is checked before anything is recorded. A finish that
			// cannot be attributed must not leave artifacts, a log or a result
			// behind: the point of the signature is that the record names the party
			// that produced it, and half a record is worse than none.
			//
			// Artifacts and the log are checked against the store — a runner naming
			// bytes it never uploaded would otherwise produce a download that 404s —
			// and the claim is assembled from the row plus what the runner says it
			// produced, then verified under the account the channel authenticated as.
			arts, err := s.checkArtifacts(req.Artifacts)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			if req.LogOID != "" {
				if err := s.checkRunLog(req.LogOID, req.LogSize); err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
			}
			payload, err := s.claimFor(req, arts)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			if len(req.Signature) == 0 {
				_ = enc.Encode(runnerReply{Op: "finish",
					Error: "a finish must be signed by the runner that ran the job: run `vole runner --key <private key>`"})
				continue
			}
			fingerprint, err := s.verifyClaim(accountID, payload, req.Signature)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}

			now := time.Now().UTC()
			if len(arts) > 0 {
				ok, err := cfg.Runs.RecordArtifacts(req.Run, owner, arts)
				if err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
				if !ok {
					// The lease moved: report nothing, exactly like a lost finish.
					_ = enc.Encode(runnerReply{Op: "finish", OK: false})
					continue
				}
			}
			if req.LogOID != "" {
				recorded, err := cfg.Runs.RecordLog(req.Run, owner, req.LogOID, req.LogSize, now)
				if err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
				if !recorded {
					_ = enc.Encode(runnerReply{Op: "finish", OK: false})
					continue
				}
			}
			attested, err := cfg.Runs.RecordAttestation(req.Run, owner, runs.Attestation{
				Signer:      accountID,
				Fingerprint: fingerprint,
				Payload:     payload,
				Signature:   req.Signature,
			}, now)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			if !attested {
				_ = enc.Encode(runnerReply{Op: "finish", OK: false})
				continue
			}
			ok, err := cfg.Runs.Finish(req.Run, owner, req.Exit, now)
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			cfg.Log.Info("run finished", "user", user, "run", req.Run, "exit", req.Exit,
				"signer", accountID, "key", fingerprint, "recorded", ok)
			_ = enc.Encode(runnerReply{Op: "finish", OK: ok})

		case "ping":
			reply := runnerReply{Op: "ping", OK: true, Account: accountID}
			if acct, aerr := cfg.Identity.Find(accountID); aerr == nil && acct != nil {
				reply.Name = acct.Name
				for _, k := range acct.Keys {
					reply.Keys = append(reply.Keys, k.Fingerprint)
				}
			}
			_ = enc.Encode(reply)

		default:
			_ = enc.Encode(runnerReply{Op: req.Op, Error: "unknown op"})
		}
	}
}

// checkArtifacts validates what a runner claims it uploaded. The store is the
// authority on whether the bytes exist; this only refuses claims that are not
// downloadable at all.
// claimFor assembles the statement a runner signs: the job as the server recorded
// it, plus what the runner reports it produced. Both sides build it from one value,
// so a disagreement in either direction is a claim that does not verify.
func (s *Server) claimFor(req runnerRequest, arts []runs.Artifact) ([]byte, error) {
	run, err := s.cfg.Runs.Get(req.Run)
	if err != nil {
		return nil, fmt.Errorf("reading run %s: %w", req.Run, err)
	}
	if run == nil {
		return nil, fmt.Errorf("no run %s", req.Run)
	}
	return runs.Claim{
		RunID:       run.ID,
		Repo:        run.Repo,
		Ref:         run.Ref,
		SHA:         run.SHA,
		Workflow:    run.Workflow,
		WorkflowSHA: run.WorkflowSHA,
		Job:         run.Job,
		StepsSHA:    run.StepsSHA,
		Exit:        req.Exit,
		LogOID:      req.LogOID,
		LogSize:     req.LogSize,
		Artifacts:   arts,
		Finished:    req.Finished,
	}.Canonical()
}

// verifyClaim checks a signature over the claim against the keys of the account the
// channel authenticated as, and returns the fingerprint that matched.
//
// The account is not the claim's to choose: it is the identity the server resolved
// from the SSH key that opened the connection. The signing key may differ from the
// connecting one — an agent-held key to connect, a file to sign — but it must belong
// to the same account, or a runner could sign as somebody else.
func (s *Server) verifyClaim(accountID string, payload, sig []byte) (string, error) {
	acct, err := s.cfg.Identity.Find(accountID)
	if err != nil || acct == nil {
		return "", fmt.Errorf("cannot read the account %s: %v", accountID, err)
	}
	for _, k := range acct.Keys {
		pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(k.Line))
		if err != nil {
			continue
		}
		cpk, ok := pub.(ssh.CryptoPublicKey)
		if !ok {
			continue
		}
		ed, ok := cpk.CryptoPublicKey().(ed25519.PublicKey)
		if !ok {
			continue
		}
		if ed25519.Verify(ed, payload, sig) {
			return k.Fingerprint, nil
		}
	}
	return "", fmt.Errorf("the signature does not verify under any key of %s: sign with the key you push with", acct.Name)
}

// checkRunLog verifies a log claim the way checkArtifacts verifies an artifact
// claim: the bytes must be in the store, and the declared size must be theirs.
func (s *Server) checkRunLog(oid string, size int64) error {
	if !lfs.ValidOID(oid) {
		return fmt.Errorf("log: %q is not a sha256 object id", oid)
	}
	if s.cfg.LFS == nil {
		return fmt.Errorf("this instance has no object store, so a log cannot be archived")
	}
	n, err := s.cfg.LFS.Stat(oid)
	if err != nil {
		return fmt.Errorf("log names object %s, which is not in the store: upload it before finishing", oid[:12])
	}
	if size != n {
		return fmt.Errorf("log says %d bytes but the stored object is %d", size, n)
	}
	return nil
}

func (s *Server) checkArtifacts(in []runnerArtifact) ([]runs.Artifact, error) {
	if len(in) > maxRunArtifacts {
		return nil, fmt.Errorf("%d artifacts, limit %d", len(in), maxRunArtifacts)
	}
	seen := make(map[string]bool, len(in))
	out := make([]runs.Artifact, 0, len(in))
	for _, a := range in {
		if err := runs.ValidArtifactName(a.Name); err != nil {
			return nil, err
		}
		if seen[a.Name] {
			return nil, fmt.Errorf("two artifacts are named %q", a.Name)
		}
		seen[a.Name] = true
		if !lfs.ValidOID(a.OID) {
			return nil, fmt.Errorf("artifact %q: %q is not a sha256 object id", a.Name, a.OID)
		}
		if s.cfg.LFS == nil {
			return nil, fmt.Errorf("this instance has no object store, so artifacts cannot be published")
		}
		n, err := s.cfg.LFS.Stat(a.OID)
		if err != nil {
			return nil, fmt.Errorf("artifact %q names object %s, which is not in the store: "+
				"upload it before finishing the run", a.Name, a.OID[:12])
		}
		if a.Size != n {
			return nil, fmt.Errorf("artifact %q says %d bytes but the stored object is %d",
				a.Name, a.Size, n)
		}
		out = append(out, runs.Artifact{Name: a.Name, OID: a.OID, Size: n})
	}
	return out, nil
}

// runnableRepos lists the repositories this account may execute jobs for.
func (s *Server) runnableRepos(accountID string) ([]string, error) {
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
		if a.CanReport(accountID) {
			out = append(out, m.Name)
		}
	}
	return out, nil
}

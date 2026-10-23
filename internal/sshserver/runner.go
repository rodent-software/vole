package sshserver

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/rodent-software/vole/internal/acl"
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
	ID       string       `json:"id"`
	Repo     string       `json:"repo"`
	SHA      string       `json:"sha"`
	Branch   string       `json:"branch"`
	Workflow string       `json:"workflow"`
	Job      string       `json:"job"`
	Steps    []runnerStep `json:"steps"`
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
				Workflow: run.Workflow, Job: run.Job, Artifacts: run.Artifacts,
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
			// Artifacts are recorded while the lease is still held, and only if the
			// objects are really in the store: a runner naming bytes it never
			// uploaded would otherwise produce a download that 404s.
			if len(req.Artifacts) > 0 {
				arts, err := s.checkArtifacts(req.Artifacts)
				if err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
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
			// The log is the runner's own bytes, uploaded to the content-addressed
			// store before this message: the store is the authority on whether they
			// exist, exactly as for artifacts, and the object id was computed by the
			// party that wrote them. The server never assembles a log, which is what
			// makes the archived bytes something a runner can attest to.
			if req.LogOID != "" {
				if err := s.checkRunLog(req.LogOID, req.LogSize); err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
				recorded, err := cfg.Runs.RecordLog(req.Run, owner, req.LogOID, req.LogSize, time.Now().UTC())
				if err != nil {
					_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
					continue
				}
				if !recorded {
					// The lease moved: report nothing, like a lost finish.
					_ = enc.Encode(runnerReply{Op: "finish", OK: false})
					continue
				}
			}
			ok, err := cfg.Runs.Finish(req.Run, owner, req.Exit, time.Now().UTC())
			if err != nil {
				_ = enc.Encode(runnerReply{Op: "finish", Error: err.Error()})
				continue
			}
			cfg.Log.Info("run finished", "user", user, "run", req.Run, "exit", req.Exit, "recorded", ok)
			_ = enc.Encode(runnerReply{Op: "finish", OK: ok})

		case "ping":
			_ = enc.Encode(runnerReply{Op: "ping", OK: true})

		default:
			_ = enc.Encode(runnerReply{Op: req.Op, Error: "unknown op"})
		}
	}
}

// checkArtifacts validates what a runner claims it uploaded. The store is the
// authority on whether the bytes exist; this only refuses claims that are not
// downloadable at all.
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
		if a.Can(accountID, acl.Admin) {
			out = append(out, m.Name)
		}
	}
	return out, nil
}

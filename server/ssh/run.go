package ssh

// Managing a run over the SSH channel.
//
//	vole-run-cancel <repository> <run-id>
//	vole-run-rerun  <repository> <run-id>
//
// Canceling and rerunning are writes to the queue, and the queue is instance-side,
// so the CLI asks the server the same way `vole change merge` does. They are the
// counterparts of the browser's buttons on a run page: the same account that may act
// from the page may act here, the same status decides what the command means, and
// the audit record names the account, the repository, and the run.
//
// The verbs are not a shell. Each takes one repository and one run id and answers one
// line: a queued run is retired, a running one is asked to stop at its runner's next
// heartbeat, and a finished one can be queued again with the same pinned job.

import (
	"fmt"
	"strings"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/internal/audit"
)

// openRunFor resolves the target of a run-management verb. It writes the refusal to
// ch and reports false when the caller should stop. Both verbs ask the same
// questions in the same order, so a name that is refused for one is refused for the
// other with the same words: the account, the repository, the maintainer capability,
// and then the run.
func (s *Server) openRunFor(ch xssh.Channel, argv []string, user, usage string) (*runs.Run, string, bool) {
	if len(argv) != 3 {
		fmt.Fprintf(ch, "vole: usage: %s\n", usage)
		return nil, "", false
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return nil, "", false
	}
	runID := strings.TrimSpace(argv[2])
	if !id.Valid(runID) {
		fmt.Fprintf(ch, "vole: %q is not a run id; use the 26-character id from the run page\n", runID)
		return nil, "", false
	}
	if s.cfg.Runs == nil {
		fmt.Fprint(ch, "vole: this instance has no CI queue\n")
		return nil, "", false
	}
	m, err := s.cfg.Repos.Open(name)
	if err != nil {
		fmt.Fprintf(ch, "vole: repository %q not found\n", name)
		return nil, "", false
	}
	a, err := m.ACL()
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read access rules for %s\n", name)
		return nil, "", false
	}
	// Managing a run is the maintainer capability, not triage of one item. This is
	// the same check the browser's actions make, on the account this key resolved to.
	if !a.CanTriage(user) {
		fmt.Fprintf(ch, "vole: %s may not manage runs in %s; only a maintainer or admin may manage CI\n", user, name)
		return nil, "", false
	}
	run, err := s.cfg.Runs.Get(runID)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read run %s: %v\n", runID, err)
		return nil, "", false
	}
	if run == nil || run.Repo != name {
		fmt.Fprintf(ch, "vole: no run %s in %s\n", runID, name)
		return nil, "", false
	}
	return run, name, true
}

func (s *Server) serveRunCancel(ch xssh.Channel, argv []string, user string) int {
	run, name, ok := s.openRunFor(ch, argv, user, "vole-run-cancel <repository> <run-id>")
	if !ok {
		return 129
	}
	now := time.Now().UTC()
	switch run.Status {
	case runs.StatusQueued:
		canceled, err := s.cfg.Runs.CancelQueued(run.ID, name, user, now)
		if err != nil {
			fmt.Fprintf(ch, "vole: cannot cancel %s: %v\n", run.ID, err)
			return 1
		}
		if !canceled {
			fmt.Fprintf(ch, "vole: %s started before it could be canceled; try again\n", run.ID)
			return 1
		}
		s.auditRun("run.cancel", user, name, run.ID)
		fmt.Fprintf(ch, "canceled %s while it was waiting for a runner\n", run.ID)
		return 0
	case runs.StatusRunning:
		canceled, err := s.cfg.Runs.CancelRunning(run.ID, name, user, now)
		if err != nil {
			fmt.Fprintf(ch, "vole: cannot stop %s: %v\n", run.ID, err)
			return 1
		}
		if !canceled {
			fmt.Fprintf(ch, "vole: %s finished before it could be stopped\n", run.ID)
			return 1
		}
		s.auditRun("run.cancel", user, name, run.ID)
		fmt.Fprintf(ch, "asked %s to stop; its runner stops at the next heartbeat\n", run.ID)
		return 0
	default:
		fmt.Fprintf(ch, "vole: %s is %s and cannot be canceled; only a queued or running run can be canceled\n",
			run.ID, run.Status)
		return 1
	}
}

func (s *Server) serveRunRerun(ch xssh.Channel, argv []string, user string) int {
	run, name, ok := s.openRunFor(ch, argv, user, "vole-run-rerun <repository> <run-id>")
	if !ok {
		return 129
	}
	if run.Status == runs.StatusQueued || run.Status == runs.StatusRunning {
		fmt.Fprintf(ch, "vole: %s is %s and has not finished yet; only a finished run can be rerun\n",
			run.ID, run.Status)
		return 1
	}
	queued, err := s.cfg.Runs.Requeue(run.ID, name, time.Now().UTC())
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot queue %s again: %v\n", run.ID, err)
		return 1
	}
	if !queued {
		fmt.Fprintf(ch, "vole: %s changed before it could be rerun; try again\n", run.ID)
		return 1
	}
	s.auditRun("run.rerun", user, name, run.ID)
	fmt.Fprintf(ch, "queued %s again with the same pinned job\n", run.ID)
	return 0
}

// auditRun records the decision. It is the same action name the browser writes,
// because it is the same action: the transport is not what an operator looking for
// canceled or rerun work wants to filter on. A failure is reported in the server log
// rather than refusing the action, which has already happened in the queue — the
// rule the browser's audit follows for the same reason.
func (s *Server) auditRun(action, user, repo, runID string) {
	if err := audit.Append(s.cfg.AuditPath, audit.Record{
		Action:  action,
		Actor:   user,
		Subject: repo,
		Detail:  runID,
	}); err != nil {
		s.cfg.Log.Error("audit log write failed", "account", user, "repo", repo, "run", runID, "error", err)
	}
}

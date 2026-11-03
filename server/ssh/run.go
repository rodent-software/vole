package ssh

// Canceling a run over the SSH channel.
//
//	vole-run-cancel <repository> <run-id>
//
// Canceling is a write to the queue, and the queue is instance-side, so the CLI
// asks the server the same way `vole change merge` does. This is the counterpart of
// the browser's cancel button: the same account that may cancel from the page may
// cancel here, the same two outcomes follow from the run's status, and the audit
// record names the account, the repository, and the run.
//
// The verb is not a shell. It takes one repository and one run id and answers one
// line; a queued run is retired, and a running one is asked to stop at its runner's
// next heartbeat, exactly as the page does.

import (
	"fmt"
	"strings"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/internal/audit"
)

func (s *Server) serveRunCancel(ch xssh.Channel, argv []string, user string) int {
	if len(argv) != 3 {
		fmt.Fprint(ch, "vole: usage: vole-run-cancel <repository> <run-id>\n")
		return 129
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return 129
	}
	runID := strings.TrimSpace(argv[2])
	if !id.Valid(runID) {
		fmt.Fprintf(ch, "vole: %q is not a run id; use the 26-character id from the run page\n", runID)
		return 129
	}
	if s.cfg.Runs == nil {
		fmt.Fprint(ch, "vole: this instance has no CI queue\n")
		return 1
	}
	m, err := s.cfg.Repos.Open(name)
	if err != nil {
		fmt.Fprintf(ch, "vole: repository %q not found\n", name)
		return 1
	}
	a, err := m.ACL()
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read access rules for %s\n", name)
		return 1
	}
	// Managing a run is the maintainer capability, not triage of one item. This is
	// the same check the browser's action makes, on the account this key resolved to.
	if !a.CanTriage(user) {
		fmt.Fprintf(ch, "vole: %s may not cancel runs in %s; only a maintainer or admin may manage CI\n", user, name)
		return 1
	}
	run, err := s.cfg.Runs.Get(runID)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read run %s: %v\n", runID, err)
		return 1
	}
	if run == nil || run.Repo != name {
		fmt.Fprintf(ch, "vole: no run %s in %s\n", runID, name)
		return 1
	}

	now := time.Now().UTC()
	switch run.Status {
	case runs.StatusQueued:
		ok, err := s.cfg.Runs.CancelQueued(run.ID, name, user, now)
		if err != nil {
			fmt.Fprintf(ch, "vole: cannot cancel %s: %v\n", run.ID, err)
			return 1
		}
		if !ok {
			fmt.Fprintf(ch, "vole: %s started before it could be canceled; try again\n", run.ID)
			return 1
		}
		s.auditRunCancel(user, name, run.ID)
		fmt.Fprintf(ch, "canceled %s while it was waiting for a runner\n", run.ID)
		return 0
	case runs.StatusRunning:
		ok, err := s.cfg.Runs.CancelRunning(run.ID, name, user, now)
		if err != nil {
			fmt.Fprintf(ch, "vole: cannot stop %s: %v\n", run.ID, err)
			return 1
		}
		if !ok {
			fmt.Fprintf(ch, "vole: %s finished before it could be stopped\n", run.ID)
			return 1
		}
		s.auditRunCancel(user, name, run.ID)
		fmt.Fprintf(ch, "asked %s to stop; its runner stops at the next heartbeat\n", run.ID)
		return 0
	default:
		fmt.Fprintf(ch, "vole: %s is %s and cannot be canceled; only a queued or running run can be canceled\n",
			run.ID, run.Status)
		return 1
	}
}

// auditRunCancel records the decision. It is the same action name the browser
// writes, because it is the same action: the transport is not what an operator
// looking for a canceled run wants to filter on. A failure is reported in the
// server log rather than refusing the cancel, which has already happened in the
// queue — the rule the browser's audit follows for the same reason.
func (s *Server) auditRunCancel(user, repo, runID string) {
	if err := audit.Append(s.cfg.AuditPath, audit.Record{
		Action:  "run.cancel",
		Actor:   user,
		Subject: repo,
		Detail:  runID,
	}); err != nil {
		s.cfg.Log.Error("audit log write failed", "account", user, "repo", repo, "run", runID, "error", err)
	}
}

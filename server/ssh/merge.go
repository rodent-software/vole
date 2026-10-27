package ssh

// `vole change merge` over the SSH channel.
//
// Landing moves a branch, so it has to happen where the rules live: the ACL, the
// approval files and the run results are all instance-side, and a clone holds none
// of them. The CLI therefore asks the server, over the key it already pushes with,
// and the server runs forge/landing.Land — the same operation the browser's merge
// button runs and the same gate the pre-receive hook applies to a push.
//
// This is not a shell. The verb takes a repository name and a request id, nothing
// else, and answers one line.

import (
	"fmt"
	"strings"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/forge/landing"
	"github.com/rodent-software/vole/internal/format"
)

// serveChangeMerge runs one landing for the caller. Every refusal is written to the
// channel with a "vole:" prefix, which is what the client turns into the error.
func (s *Server) serveChangeMerge(ch xssh.Channel, argv []string, user, remote string) int {
	if len(argv) != 3 {
		fmt.Fprint(ch, "vole: usage: vole-change-merge <repository> <request-id>\n")
		return 129
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return 129
	}
	id := strings.TrimSpace(argv[2])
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
	// Merging is the approve capability: landing is the act of accepting the review.
	// The author may do it once somebody else approved; whether enough approvals
	// exist is the gate's question, asked inside Land.
	if !a.CanTriage(user) {
		fmt.Fprintf(ch, "vole: %s may not merge change requests in %s\n", user, name)
		return 1
	}
	gate := landing.Gate{
		Repo: m.Git(), Name: m.Name, ACL: a, Actor: user,
		Role: a.EffectiveRole(user, s.cfg.Identity.IsAdmin(user)),
		Runs: func() (*runs.Store, error) { return s.cfg.Runs, nil },
	}
	res, err := landing.Land(gate, id, user, time.Now().UTC())
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	switch {
	case res.AlreadyLanded:
		fmt.Fprintf(ch, "already merged: %s at %s\n", id, format.SHA(res.Request.MergedHead))
	case res.FastForward:
		fmt.Fprintf(ch, "merged %s into %s at %s\n", id, res.Base, format.SHA(res.NewTip))
	default:
		fmt.Fprintf(ch, "merged %s into %s at %s (merge commit %s)\n",
			id, res.Base, format.SHA(res.NewTip), format.SHA(res.Request.Head))
	}
	for _, issue := range res.ClosedIssues {
		fmt.Fprintf(ch, "closed issue %s\n", issue)
	}
	s.cfg.Log.Info("ssh: merged a change request", "user", user, "repo", name,
		"request", id, "base", res.Base, "tip", res.NewTip, "closed", res.ClosedIssues)
	return 0
}

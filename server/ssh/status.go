package ssh

// `vole change show` asks the instance whether the landing tree has been tested.
// A clone can see the commits and the refs, but not the approvals or the run
// results that decide whether a landing is allowed, so the answer comes from the
// same plan the merge button and the push hook use.

import (
	"fmt"
	"strings"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/landing"
	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
)

func (s *Server) serveChangeStatus(ch xssh.Channel, argv []string, user, remote string) int {
	if len(argv) != 3 {
		fmt.Fprint(ch, "vole: usage: vole-change-status <repository> <request-id>\n")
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
	role := a.EffectiveRole(user, s.cfg.Identity != nil && s.cfg.Identity.IsAdmin(user))
	if !role.AtLeast(access.Read) {
		fmt.Fprintf(ch, "vole: %s may not read change requests in %s\n", user, name)
		return 1
	}
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	if !req.Open() {
		fmt.Fprintf(ch, "combined: not needed (%s)\n", req.State)
		return 0
	}
	gate := landing.Gate{
		Repo: m.Git(), Name: m.Name, ACL: a,
		Actor: user, Role: role,
		Runs: func() (*runs.Store, error) { return s.cfg.Runs, nil },
	}
	plan, err := landing.Prepare(gate, req.ID, user, time.Now().UTC())
	if err != nil {
		fmt.Fprintf(ch, "combined: cannot tell (%v)\n", err)
		return 0
	}
	switch {
	case len(plan.Conflicts) > 0:
		fmt.Fprintf(ch, "combined: conflict with %s in %s\n", plan.Base, strings.Join(plan.Conflicts, ", "))
	case !plan.MergeCommit:
		fmt.Fprint(ch, "combined: not needed (fast-forward)\n")
	case plan.Ready:
		fmt.Fprintf(ch, "combined: passed %s\n", format.SHA(plan.NewTip))
	case !plan.Checks:
		fmt.Fprintf(ch, "combined: no checks required %s\n", format.SHA(plan.NewTip))
	case len(plan.Gaps) == 0:
		fmt.Fprintf(ch, "combined: untested %s\n", format.SHA(plan.NewTip))
	case plan.Pending:
		fmt.Fprintf(ch, "combined: testing %s\n", format.SHA(plan.NewTip))
	default:
		fmt.Fprintf(ch, "combined: failed %s\n", format.SHA(plan.NewTip))
	}
	if plan.Blocked != "" {
		fmt.Fprintf(ch, "landing: blocked (%s)\n", plan.Blocked)
	} else if plan.Ready {
		fmt.Fprint(ch, "landing: ready\n")
	} else if len(plan.Gaps) > 0 {
		fmt.Fprint(ch, "landing: waiting for the combined result\n")
	}
	return 0
}

package ssh

// `vole change merge` over the SSH channel.
//
// Landing moves a branch, so it has to happen where the rules live: the ACL, the
// approval files and the run results are all instance-side, and a clone holds none
// of them. The CLI therefore asks the server, over the key it already pushes with,
// and the server runs forge/landing.Land — the same operation the browser's merge
// button runs and the same gate the pre-receive hook applies to a push.
//
// This is not a shell. The verb takes a repository name and a request reference —
// the ULID, a prefix of it, or the shared `#42` number — nothing else, and answers
// one line.

import (
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/landing"
	"rodent.software/vole/forge/workflows"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

// serveChangeMerge runs one landing for the caller. Every refusal is written to the
// channel with a "vole:" prefix, which is what the client turns into the error.
func (s *Server) serveChangeMerge(ch Session, argv []string, user, remote string) int {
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
	// The only verb that resolves its argument here rather than in the clone: the
	// landing happens on the server, so the number alias has to be read from the
	// instance's metadata branch. A prefix is accepted the same way `change show`
	// accepts one, and the ULID is what the plan, the arm and the record all take.
	req, err := metadata.FindRequest(m.Git(), id)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	id = req.ID
	gate := landing.Gate{
		Repo: m.Git(), Name: m.Name, ACL: a, Actor: user,
		Role:   a.EffectiveRole(user, s.cfg.Identity.IsAdmin(user)),
		Images: workflows.Resolver{Repos: s.cfg.Repos},
		Runs:   func() (*runs.Store, error) { return s.cfg.Runs, nil },
	}
	now := time.Now().UTC()
	// Ask the same plan the page does. If the combined result is still building, a
	// CLI merge becomes the same "merge when ready" wait rather than an error the
	// caller has to come back and retry.
	plan, err := landing.Prepare(gate, id, user, now)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	if len(plan.Conflicts) > 0 {
		fmt.Fprintf(ch, "vole: %s does not merge into %s: %s conflict. Resolve it on the branch and push again\n",
			format.SHA(plan.Head), plan.Base, strings.Join(plan.Conflicts, ", "))
		return 1
	}
	if plan.Blocked != "" {
		fmt.Fprintf(ch, "vole: %s\n", plan.Blocked)
		return 1
	}
	if !plan.Ready {
		if plan.Pending || len(plan.Gaps) == 0 {
			if s.cfg.Runs == nil {
				fmt.Fprint(ch, "vole: this instance has no CI queue, so the combined result cannot be tested\n")
				return 1
			}
			if err := s.cfg.Runs.ArmAutoMerge(name, id, user, now); err != nil {
				fmt.Fprintf(ch, "vole: cannot arm merge: %v\n", err)
				return 1
			}
			fmt.Fprintf(ch, "merging %s into %s when the combined result passes\n", id, plan.Base)
			return 0
		}
		fmt.Fprintf(ch, "vole: the combined result failed:\n    %s\n", strings.Join(plan.Gaps, "\n    "))
		return 1
	}
	res, err := landing.Land(gate, id, user, now)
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

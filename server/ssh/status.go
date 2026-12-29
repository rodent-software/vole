package ssh

// `vole change show` asks the instance whether the landing tree has been tested.
// A clone can see the commits and the refs, but not the approvals or the run
// results that decide whether a landing is allowed, so the answer comes from the
// same plan the merge button and the push hook use.

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/landing"
	"rodent.software/vole/forge/workflows"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

func (s *Server) serveChangeStatus(ch Session, argv []string, user, remote string) int {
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
	req, err := metadata.FindRequest(m.Git(), id)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	// The runs for the head are the ones a reviewer opens first, and they are true
	// whether the change is open or already landed. The run id is the whole point:
	// without it `vole run show` and `vole run logs` have nothing to take.
	writeRunLines(ch, s.cfg.Runs, name, req.Head, "head")
	if !req.Open() {
		fmt.Fprintf(ch, "combined: not needed (%s)\n", req.State)
		return 0
	}
	gate := landing.Gate{
		Repo: m.Git(), Name: m.Name, ACL: a,
		Actor: user, Role: role,
		Images: workflows.Resolver{Repos: s.cfg.Repos},
		Runs:   func() (*runs.Store, error) { return s.cfg.Runs, nil },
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
	for _, rule := range plan.PathRules {
		fmt.Fprintf(ch, "path: %s — %s (%s)\n", rule.Pattern, rule.Requirement(), rule.Status())
	}
	if plan.Blocked != "" {
		fmt.Fprintf(ch, "landing: blocked (%s)\n", plan.Blocked)
	} else if plan.Ready {
		fmt.Fprint(ch, "landing: ready\n")
	} else if len(plan.Gaps) > 0 {
		fmt.Fprint(ch, "landing: waiting for the combined result\n")
	}
	// The combined result is a different commit once the base has moved, so its
	// runs are not the head's. They are the ones that explain a failed combined
	// line, and a fast-forward has no separate commit to ask about.
	if plan.NewTip != "" && plan.NewTip != req.Head {
		writeRunLines(ch, s.cfg.Runs, name, plan.NewTip, "combined")
	}
	return 0
}

// writeRunLines lists the newest run per job for one commit, in the same order the
// change page's Runs tab uses. It is display text, not a wire format: the id is what
// a reader carries to `vole run show`, and the status says whether that is the run to
// open. A missing queue is not an error here; the rest of the status still answers.
func writeRunLines(out io.Writer, store *runs.Store, repo, sha, where string) {
	if store == nil || sha == "" {
		return
	}
	byKey, err := store.ForSHA(repo, sha)
	if err != nil {
		return
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		r := byKey[key]
		exit := ""
		switch r.Status {
		case runs.StatusSuccess, runs.StatusFailed, runs.StatusCanceled, runs.StatusError:
			exit = fmt.Sprintf(" exit %d", r.ExitCode)
		}
		fmt.Fprintf(out, "run: %s %s %s/%s%s (%s)\n",
			r.ID, r.Status, r.Workflow, r.Job, exit, where)
	}
}

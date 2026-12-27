package landing

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/metadata"
)

func (f *fixture) approve(t *testing.T, id, principal string) {
	t.Helper()
	req, err := metadata.GetRequest(f.g, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.ApproveRequest(f.g, id, principal, req.Base, req.Head, time.Now().UTC(), principal); err != nil {
		t.Fatalf("approve as %s: %v", principal, err)
	}
}

func (f *fixture) pathRules(rules ...access.PathRule) {
	f.t.Helper()
	f.rules(func(a *access.ACL) {
		a.PathRules = append([]access.PathRule(nil), rules...)
	})
}

func pathTestCommit(t *testing.T, f *fixture, parent, name, content, msg string) string {
	t.Helper()
	return f.commit(parent, name, content, msg)
}

func TestPathRuleBlocksALandingUntilApprovalsSatisfyIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := pathTestCommit(t, f, "", "workflow.yaml", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := pathTestCommit(t, f, base, "workflow.yaml", "v2\n", "change the workflow")
	f.protectMain(1)
	f.rules(func(a *access.ACL) {
		_ = a.SetEntry("alice", access.Maintain.String())
	})
	f.pathRules(access.PathRule{Pattern: "workflow.yaml", Approvals: 2, Role: "maintainer"})
	id := f.review("keenan", head, "reviewer")

	gate := f.gate("reviewer", access.Maintain)
	// The push path and the merge path ask the same gate. One global approval
	// exists, but the matching path rule asks for two maintainers.
	if _, err := gate.Check("main", head, base); err == nil ||
		!strings.Contains(err.Error(), "path policy") || !strings.Contains(err.Error(), "workflow.yaml") ||
		!strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("Check with one path approval = %v", err)
	}

	plan, err := Prepare(gate, id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.PathRules) != 1 || plan.PathRules[0].Satisfied || plan.Ready {
		t.Fatalf("plan before second approval = %+v", plan)
	}
	if !strings.Contains(plan.Blocked, "path policy") || !strings.Contains(plan.PathRules[0].Requirement(), "2 approvals") {
		t.Fatalf("plan blocked = %q, rules = %+v", plan.Blocked, plan.PathRules)
	}

	f.approve(t, id, "alice")
	merge, err := gate.Check("main", head, base)
	if err != nil || merge == nil {
		t.Fatalf("Check with path approvals = %+v, %v", merge, err)
	}
	if len(merge.PathRules) != 1 || merge.PathRules[0] != "workflow.yaml" {
		t.Fatalf("merge path rules = %v", merge.PathRules)
	}
	plan, err = Prepare(gate, id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Ready || plan.Blocked != "" || len(plan.PathRules) != 1 || !plan.PathRules[0].Satisfied {
		t.Fatalf("ready plan = %+v", plan)
	}
	if res, err := Land(gate, id, "reviewer", time.Now().UTC()); err != nil || res.NewTip != head {
		t.Fatalf("land = %+v, %v", res, err)
	}
}

func TestPathRuleNamedApproversRequireEveryNamedAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := pathTestCommit(t, f, "", "image.yaml", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := pathTestCommit(t, f, base, "image.yaml", "v2\n", "change the image")
	f.protectMain(1)
	f.rules(func(a *access.ACL) {
		_ = a.SetEntry("alice", access.Maintain.String())
		_ = a.SetEntry("bob", access.Maintain.String())
	})
	f.pathRules(access.PathRule{Pattern: "image.yaml", Approvers: []string{"alice", "bob"}})
	id := f.review("keenan", head, "alice")

	gate := f.gate("reviewer", access.Maintain)
	if _, err := gate.Check("main", head, base); err == nil || !strings.Contains(err.Error(), "missing bob") {
		t.Fatalf("Check with alice only = %v", err)
	}
	f.approve(t, id, "bob")
	merge, err := gate.Check("main", head, base)
	if err != nil || merge == nil || len(merge.PathRules) != 1 {
		t.Fatalf("Check with alice and bob = %+v, %v", merge, err)
	}
}

func TestPathRuleHumanRejectsABotApproval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.acls.Bot = func(name string) bool { return name == "bot-reviewer" }
	base := pathTestCommit(t, f, "", "workflow.yaml", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := pathTestCommit(t, f, base, "workflow.yaml", "v2\n", "change the workflow")
	f.protectMain(1)
	f.rules(func(a *access.ACL) {
		_ = a.SetEntry("bot-reviewer", access.Maintain.String())
		_ = a.SetEntry("alice", access.Maintain.String())
	})
	f.pathRules(access.PathRule{Pattern: "workflow.yaml", Approvals: 1, RequireHuman: true})
	id := f.review("keenan", head, "bot-reviewer")
	gate := f.gate("reviewer", access.Maintain)

	// The bot satisfies the repository's global approval count but not the path
	// rule's human requirement.
	if _, err := gate.Check("main", head, base); err == nil ||
		!strings.Contains(err.Error(), "path policy") || !strings.Contains(err.Error(), "human") {
		t.Fatalf("Check with bot approval = %v", err)
	}
	plan, err := Prepare(gate, id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.PathRules) != 1 || plan.PathRules[0].Satisfied || plan.PathRules[0].Approvals != 0 {
		t.Fatalf("bot counted toward human rule: %+v", plan.PathRules)
	}
	f.approve(t, id, "alice")
	if merge, err := gate.Check("main", head, base); err != nil || merge == nil {
		t.Fatalf("Check with human approval = %+v, %v", merge, err)
	}
}

func TestPathRulesAreAdditiveAndOnlyMatchChangedPaths(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := pathTestCommit(t, f, "", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	f.protectMain(1)
	f.rules(func(a *access.ACL) {
		_ = a.SetEntry("alice", access.Maintain.String())
	})
	f.pathRules(
		access.PathRule{Pattern: "*.yaml", Approvals: 1, Role: "maintainer"},
		access.PathRule{Pattern: "workflow.yaml", Approvals: 2, Role: "maintainer"},
	)
	gate := f.gate("reviewer", access.Maintain)

	// A change that does not touch any yaml file escapes both rules.
	readmeHead := pathTestCommit(t, f, base, "readme.md", "v2\n", "only readme")
	id := f.review("keenan", readmeHead, "reviewer")
	if merge, err := gate.Check("main", readmeHead, base); err != nil || merge == nil {
		t.Fatalf("readme Check = %+v, %v", merge, err)
	}
	if plan, err := Prepare(gate, id, "reviewer", time.Now().UTC()); err != nil || len(plan.PathRules) != 0 || !plan.Ready {
		t.Fatalf("readme plan = %+v, %v", plan, err)
	}

	// Touching workflow.yaml matches both rules, and both must be satisfied.
	workflowHead := pathTestCommit(t, f, base, "workflow.yaml", "v1\n", "add workflow")
	if err := f.g.UpdateRef("refs/heads/topic", workflowHead); err != nil {
		t.Fatal(err)
	}
	workflowID := f.review("keenan", workflowHead, "reviewer")
	if _, err := gate.Check("main", workflowHead, base); err == nil || !strings.Contains(err.Error(), "workflow.yaml") {
		t.Fatalf("workflow Check with one approval = %v", err)
	}
	f.approve(t, workflowID, "alice")
	merge, err := gate.Check("main", workflowHead, base)
	if err != nil || merge == nil || len(merge.PathRules) != 2 {
		t.Fatalf("workflow Check with two approvals = %+v, %v", merge, err)
	}
}

func TestPathRuleMatchesDeletedAndRenamedAwayPaths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		head func(*fixture, string) string
	}{
		{
			name: "deleted",
			head: func(f *fixture, base string) string {
				// A tree with only readme.md removes workflow.yaml.
				return f.commit(base, "readme.md", "v2\n", "delete workflow")
			},
		},
		{
			name: "renamed",
			head: func(f *fixture, base string) string {
				return f.commit(base, "workflow-renamed.yaml", "v2\n", "rename workflow")
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			base := f.commit("", "workflow.yaml", "v1\n", "base")
			if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
				t.Fatal(err)
			}
			head := tc.head(f, base)
			f.protectMain(1)
			f.pathRules(access.PathRule{Pattern: "workflow.yaml", Approvals: 2, Role: "maintainer"})
			f.review("keenan", head, "reviewer")
			if _, err := f.gate("reviewer", access.Maintain).Check("main", head, base); err == nil ||
				!strings.Contains(err.Error(), "path policy") || !strings.Contains(err.Error(), "workflow.yaml") {
				t.Fatalf("%s path was not guarded: %v", tc.name, err)
			}
		})
	}
}

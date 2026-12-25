package landing

import (
	"strings"
	"testing"

	"rodent.software/vole/forge/access"
)

func TestGateCheckEarlyRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "readme.md", "v2\n", "change")
	if err := f.g.UpdateRef("refs/heads/topic", head); err != nil {
		t.Fatal(err)
	}
	f.protectMain(1)
	gate := f.gate("reviewer", access.Maintain)
	if got := gate.Ref("main"); got != "refs/heads/main" {
		t.Fatalf("Ref = %q", got)
	}
	if !gate.RequiresApprovals("main") || gate.RequiresApprovals("topic") {
		t.Fatal("RequiresApprovals disagreement")
	}
	if gate.Admin() {
		t.Fatal("maintainer was treated as an admin")
	}
	if _, err := (&Gate{Repo: f.g, Name: "demo"}).Check("main", head, base); err == nil || !strings.Contains(err.Error(), "no access rules") {
		t.Fatalf("nil ACL Check = %v", err)
	}
	unprotected := gate
	unprotected.ACL = &access.ACL{Entries: map[string]string{"reviewer": "maintain"}}
	if merge, err := unprotected.Check("main", head, base); err != nil || merge != nil {
		t.Fatalf("unprotected Check = %+v, %v", merge, err)
	}
	admin := gate
	admin.Role = access.Admin
	if merge, err := admin.Check("main", head, base); err != nil || merge != nil {
		t.Fatalf("admin Check = %+v, %v", merge, err)
	}
	// A protected branch with approvals_required=0 only allows an admin.
	f.rules(func(a *access.ACL) {
		n := 0
		a.ApprovalsRequired = &n
	})
	zeroGate := f.gate("reviewer", access.Maintain)
	if _, err := zeroGate.Check("main", head, base); err == nil || !strings.Contains(err.Error(), "approvals_required=0") {
		t.Fatalf("approvals=0 Check = %v", err)
	}
	// A protected branch with no matching request names the requirement.
	f.protectMain(1)
	if _, err := f.gate("reviewer", access.Maintain).Check("main", head, base); err == nil || !strings.Contains(err.Error(), "needs 1 approval") {
		t.Fatalf("missing-request Check = %v", err)
	}
	// An approved fast-forward request passes the approval half.
	id := f.review("keenan", head, "reviewer")
	merge, err := f.gate("reviewer", access.Maintain).Check("main", head, base)
	if err != nil || merge == nil {
		t.Fatalf("approved Check = %+v, %v (id %s)", merge, err, id)
	}
	if merge.Request.ID != id {
		t.Fatalf("merge request = %s, want %s", merge.Request.ID, id)
	}
	// CheckSummary on a commit with no workflows is empty and not waiting.
	if gaps, wait, err := f.gate("reviewer", access.Maintain).CheckSummary(f.meta, "main"); err != nil || len(gaps) != 0 || wait {
		t.Fatalf("empty CheckSummary = %v %v %v", gaps, wait, err)
	}
	if has, err := HasRequiredChecks(f.g, f.meta, "main"); err != nil || has {
		t.Fatalf("HasRequiredChecks = %v, %v", has, err)
	}
	if got := pluralNoun(1, "approval", "approvals"); got != "approval" {
		t.Fatalf("pluralNoun one = %q", got)
	}
	if got := pluralNoun(2, "approval", "approvals"); got != "approvals" {
		t.Fatalf("pluralNoun many = %q", got)
	}
	summary := RunnerSummary(f.mustACL(t))
	if summary == "" {
		t.Fatal("RunnerSummary empty")
	}
	if got := RunnerSummary(access.Empty("alice")); !strings.Contains(got, "plus maintainers") && !strings.Contains(got, "none") {
		t.Fatalf("empty RunnerSummary = %q", got)
	}
}

func (f *fixture) mustACL(t *testing.T) *access.ACL {
	t.Helper()
	a, err := f.m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	return a
}

package landing

// The landing operation moves a protected branch without the pre-receive hook, so
// these tests are the ones that hold it to the same rule a push meets: no approval,
// no landing; a moved base gets a merge commit rather than a lost approval; a
// conflict is a refusal and not a resolved mess; and the request says "merged" only
// when a commit backs it.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

type fixture struct {
	t    *testing.T
	g    *git.Repo
	m    *repo.Meta
	meta string // the metadata branch's first commit
	// acls is the store, so a test can decide which accounts the roster still
	// considers active.
	acls *access.Store
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	acls, err := access.Open(filepath.Join(root, "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(root, "audit.log")
	t.Cleanup(func() { acls.Close() })
	st := repo.New(filepath.Join(root, "repos"), "/bin/true", acls)
	m, err := st.Create("demo", "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	// Every landing test approves as "reviewer", and an approval only counts from an
	// account that currently maintains the repository, so the fixture grants it the
	// way an operator would.
	if _, err := m.UpdateACL("test", func(a *access.ACL) error {
		return a.SetEntry("reviewer", access.Maintain.String())
	}); err != nil {
		t.Fatal(err)
	}
	g := m.Git()
	// The metadata branch has to exist before a request can be written to it.
	tree, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := g.CommitTree(tree, "", "start the metadata branch")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(metadata.Ref, seed); err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, g: g, m: m, meta: seed, acls: acls}
}

// rules rewrites the repository's ACL, which is where protection and the approval
// count live.
func (f *fixture) rules(mut func(*access.ACL)) {
	f.t.Helper()
	a, err := f.m.ACL()
	if err != nil {
		f.t.Fatal(err)
	}
	mut(a)
	if err := f.m.SetACL(a, "test"); err != nil {
		f.t.Fatal(err)
	}
}

// commit writes one file on top of parent and returns the commit.
func (f *fixture) commit(parent, name, content, msg string) string {
	f.t.Helper()
	blob, err := f.g.HashObject([]byte(content))
	if err != nil {
		f.t.Fatal(err)
	}
	tree, err := f.g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: name}})
	if err != nil {
		f.t.Fatal(err)
	}
	c, err := f.g.CommitTree(tree, parent, msg)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

// review opens a request for head against main and has reviewer approve it.
func (f *fixture) review(author, head, reviewer string) string {
	f.t.Helper()
	return f.reviewWith(author, head, reviewer, nil)
}

func (f *fixture) reviewWith(author, head, reviewer string, closes []string) string {
	f.t.Helper()
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	req, err := metadata.NewRequest("Land it", "why", author, "main", head, now)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Closes = closes
	if err := metadata.CreateRequest(f.g, req, author); err != nil {
		f.t.Fatal(err)
	}
	if reviewer != "" {
		if _, err := metadata.ApproveRequest(f.g, req.ID, reviewer, req.Base, req.Head, now.Add(time.Minute), reviewer); err != nil {
			f.t.Fatal(err)
		}
	}
	return req.ID
}

func (f *fixture) gate(actor string, role access.Role) Gate {
	a, err := f.m.ACL()
	if err != nil {
		f.t.Fatal(err)
	}
	return Gate{Repo: f.g, Name: "demo", ACL: a, Actor: actor, Role: role}
}

// protectMain makes main review-gated with a given number of required approvals and
// no check requirement, because a fixture has no run queue.
func (f *fixture) protectMain(approvals int) {
	f.rules(func(a *access.ACL) {
		a.Protected = []string{"refs/heads/main"}
		n := approvals
		a.ApprovalsRequired = &n
		no := false
		a.ChecksRequired = &no
	})
}

func TestLandFastForwardsAnApprovedRequest(t *testing.T) {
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
	id := f.review("keenan", head, "reviewer")

	res, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatalf("land: %v", err)
	}
	if !res.FastForward || res.NewTip != head {
		t.Fatalf("landed %s fast-forward=%t, want the reviewed head %s", res.NewTip, res.FastForward, head)
	}
	if tip, _ := f.g.RevParse("refs/heads/main"); tip != head {
		t.Fatalf("main = %s, want %s", tip, head)
	}
	got, err := metadata.GetRequest(f.g, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "merged" {
		t.Fatalf("state = %q, want merged", got.State)
	}
	if got.MergedHead != head || got.MergedBy != "reviewer" || got.MergedAt.IsZero() {
		t.Fatalf("merged record = %q by %q at %v, want head %s by reviewer",
			got.MergedHead, got.MergedBy, got.MergedAt, head)
	}
	// The base tip before the landing is the "before" side of what the merge
	// changed: once the head is in main, it is the only record of the starting point.
	if got.MergedBase != base {
		t.Fatalf("merged_base = %s, want the base tip %s", got.MergedBase, base)
	}
}

func TestLandRefusesWithoutAnApproval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "readme.md", "v2\n", "change")
	f.protectMain(1)
	id := f.review("keenan", head, "") // no approval

	_, err := Land(f.gate("writer", access.Maintain), id, "writer", time.Now().UTC())
	if err == nil {
		t.Fatal("landed without an approval")
	}
	if !strings.Contains(err.Error(), "needs 1 approval") {
		t.Fatalf("refusal = %q, want it to name the missing approval", err)
	}
	if tip, _ := f.g.RevParse("refs/heads/main"); tip != base {
		t.Fatalf("main moved to %s despite the refusal", tip)
	}
	if got, _ := metadata.GetRequest(f.g, id); got.State != "open" {
		t.Fatalf("state = %q, want open after a refused landing", got.State)
	}
}

func TestLandWritesAMergeCommitWhenTheBaseMoved(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "topic.md", "topic\n", "change on the branch")
	f.protectMain(1)
	id := f.review("keenan", head, "reviewer")
	// Somebody else lands a different file first, so the approved head is no longer a
	// fast-forward. The approval still names that head, and the merge commit keeps it
	// as a parent.
	moved := f.commit(base, "other.md", "other\n", "landed first")
	if err := f.g.UpdateRef("refs/heads/main", moved); err != nil {
		t.Fatal(err)
	}

	res, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatalf("land: %v", err)
	}
	if !res.MergeCommit || res.NewTip == head {
		t.Fatalf("landed %s merge-commit=%t, want a merge commit", res.NewTip, res.MergeCommit)
	}
	parents, err := f.g.CommitParents(res.NewTip)
	if err != nil {
		t.Fatal(err)
	}
	if len(parents) != 2 || parents[0] != moved || parents[1] != head {
		t.Fatalf("parents = %v, want [%s %s]", parents, moved, head)
	}
	got, _ := metadata.GetRequest(f.g, id)
	if got.MergedHead != res.NewTip {
		t.Fatalf("merged_head = %s, want the merge commit %s", got.MergedHead, res.NewTip)
	}
	if got.MergedBase != moved {
		t.Fatalf("merged_base = %s, want the base tip %s the merge started from", got.MergedBase, moved)
	}
}

func TestLandRefusesAConflict(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "readme.md", "branch\n", "branch edit")
	f.protectMain(1)
	id := f.review("keenan", head, "reviewer")
	moved := f.commit(base, "readme.md", "base edit\n", "base edit")
	if err := f.g.UpdateRef("refs/heads/main", moved); err != nil {
		t.Fatal(err)
	}

	_, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC())
	if err == nil {
		t.Fatal("landed a conflicting change")
	}
	if !strings.Contains(err.Error(), "readme.md") {
		t.Fatalf("refusal = %q, want it to name the conflicting path", err)
	}
	if tip, _ := f.g.RevParse("refs/heads/main"); tip != moved {
		t.Fatalf("main = %s, want the untouched %s", tip, moved)
	}
}

func TestLandTwiceMarksOnceAndKeepsTheHead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "readme.md", "v2\n", "change")
	f.protectMain(1)
	id := f.review("keenan", head, "reviewer")

	if _, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC()); err != nil {
		t.Fatalf("first land: %v", err)
	}
	res, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatalf("second land: %v", err)
	}
	if !res.AlreadyLanded {
		t.Fatal("second landing did not report the head as already landed")
	}
	got, _ := metadata.GetRequest(f.g, id)
	if got.State != "merged" || got.MergedHead != head {
		t.Fatalf("record = %q/%q, want merged at %s", got.State, got.MergedHead, head)
	}
	// A retry has no base tip of its own to name, so it keeps the one the first
	// landing recorded instead of overwriting it with the moved tip.
	if got.MergedBase != base {
		t.Fatalf("merged_base = %s, want the retained %s", got.MergedBase, base)
	}
}

func TestLandRefusesAClosedRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "readme.md", "v2\n", "change")
	f.protectMain(1)
	id := f.review("keenan", head, "reviewer")
	if _, err := metadata.SetRequestState(f.g, id, "closed", "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC()); err == nil {
		t.Fatal("landed a closed request")
	}
}

// Prepare is what the page asks before drawing a merge control, so it has to report a
// conflict rather than only refusing one: the control is drawn from the plan, and the
// paths are what the Review section shows.
func TestPrepareReportsConflictsWithoutMovingAnything(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "readme.md", "branch\n", "branch edit")
	f.protectMain(1)
	id := f.review("keenan", head, "reviewer")
	moved := f.commit(base, "readme.md", "base edit\n", "base edit")
	if err := f.g.UpdateRef("refs/heads/main", moved); err != nil {
		t.Fatal(err)
	}

	plan, err := Prepare(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if len(plan.Conflicts) == 0 || plan.Conflicts[0] != "readme.md" {
		t.Fatalf("conflicts = %v, want [readme.md]", plan.Conflicts)
	}
	if plan.NewTip != "" {
		t.Fatalf("NewTip = %s, want empty when the plan cannot land", plan.NewTip)
	}
	if tip, _ := f.g.RevParse("refs/heads/main"); tip != moved {
		t.Fatalf("main = %s, want the untouched %s", tip, moved)
	}
}

// A clean non-fast-forward lands with a merge commit, and the plan says so before
// anything moves — the same answer the write then carries out.
func TestPrepareDescribesAMergeCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "topic.md", "topic\n", "branch")
	f.protectMain(1)
	id := f.review("keenan", head, "reviewer")
	moved := f.commit(base, "other.md", "other\n", "landed first")
	if err := f.g.UpdateRef("refs/heads/main", moved); err != nil {
		t.Fatal(err)
	}

	plan, err := Prepare(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if !plan.MergeCommit || len(plan.Conflicts) > 0 || plan.NewTip == "" {
		t.Fatalf("plan = merge %t conflicts %v tip %q, want a merge commit", plan.MergeCommit, plan.Conflicts, plan.NewTip)
	}
	parents, err := f.g.CommitParents(plan.NewTip)
	if err != nil {
		t.Fatal(err)
	}
	if len(parents) != 2 || parents[0] != moved || parents[1] != head {
		t.Fatalf("parents = %v, want [%s %s]", parents, moved, head)
	}
	// Preparing wrote an unreferenced commit and moved nothing.
	if tip, _ := f.g.RevParse("refs/heads/main"); tip != moved {
		t.Fatalf("main = %s, want the untouched %s", tip, moved)
	}
	// The plan the write carries out is the same one: same parents and shape. The
	// commit id may differ because a merge commit's timestamp has second resolution,
	// so a Prepare and a Land that straddle a second boundary write different objects
	// for the same merge.
	res, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatalf("land: %v", err)
	}
	if !res.MergeCommit {
		t.Fatalf("landed %s, want a merge commit", res.NewTip)
	}
	landedParents, err := f.g.CommitParents(res.NewTip)
	if err != nil {
		t.Fatal(err)
	}
	if len(landedParents) != 2 || landedParents[0] != moved || landedParents[1] != head {
		t.Fatalf("landed parents = %v, want [%s %s]", landedParents, moved, head)
	}
}

// Landing a request closes the issues it says it closes, in the same commit that
// marks it merged. The point of the link is that nobody has to remember.
func TestLandClosesTheIssuesTheRequestNames(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	closing, err := metadata.NewIssue("Blocked by the workflow", "why", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(f.g, closing, "keenan"); err != nil {
		t.Fatal(err)
	}
	other, err := metadata.NewIssue("Unrelated", "why", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(f.g, other, "keenan"); err != nil {
		t.Fatal(err)
	}

	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	head := f.commit(base, "readme.md", "v2\n", "change")
	f.protectMain(1)
	id := f.reviewWith("keenan", head, "reviewer", []string{closing.ID})

	res, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC())
	if err != nil {
		t.Fatalf("land: %v", err)
	}
	if len(res.ClosedIssues) != 1 || res.ClosedIssues[0] != closing.ID {
		t.Fatalf("closed = %v, want [%s]", res.ClosedIssues, closing.ID)
	}
	issues, err := metadata.LoadIssues(f.g, metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	state := map[string]string{}
	for _, iss := range issues {
		state[iss.ID] = iss.State
	}
	if state[closing.ID] != "closed" {
		t.Fatalf("linked issue = %q, want closed", state[closing.ID])
	}
	if state[other.ID] != "open" {
		t.Fatalf("unrelated issue = %q, want open", state[other.ID])
	}
}

// An approval is a statement by somebody who is answerable for it now. A
// maintainer who has been demoted cannot land yesterday's review, and the page
// stops counting it at the same moment.
func TestLandRefusesAnApprovalFromADemotedMaintainer(t *testing.T) {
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
	id := f.review("keenan", head, "reviewer")

	// The demotion happens after the approval was written, which is the case the
	// file alone cannot see.
	if _, err := f.m.UpdateACL("root", func(a *access.ACL) error {
		return a.SetEntry("reviewer", access.Contribute.String())
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC()); err == nil {
		t.Fatal("a demoted maintainer's approval still landed a change")
	}
}

// Retirement is the other way standing lapses: the account is gone, the approval
// file is still on the branch.
func TestLandRefusesAnApprovalFromARetiredAccount(t *testing.T) {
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
	id := f.review("keenan", head, "reviewer")

	f.acls.Active = func(name string) bool { return name != "reviewer" }
	if _, err := Land(f.gate("reviewer", access.Maintain), id, "reviewer", time.Now().UTC()); err == nil {
		t.Fatal("a retired account's approval still landed a change")
	}
}

// TestLandMovesTheRequestsThatFollowTheBase is the stacked-workflow rule for a
// landing: moving a base branch without post-receive still has to move the open
// requests that follow it, or the next change up the stack keeps reviewing the
// pre-merge tip.
func TestLandMovesTheRequestsThatFollowTheBase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	lower := f.commit(base, "readme.md", "v2\n", "stack")
	if err := f.g.UpdateRef("refs/heads/stack", lower); err != nil {
		t.Fatal(err)
	}
	upper := f.commit(lower, "readme.md", "v3\n", "upper")
	if err := f.g.UpdateRef("refs/heads/topic", upper); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)

	// The lower request targets main and follows the stack branch; the upper one
	// targets the stack branch. Landing the upper moves the branch the lower
	// follows, without any push to tell it.
	lowerReq, err := metadata.NewRequest("Lower", "why", "keenan", "main", lower, now)
	if err != nil {
		t.Fatal(err)
	}
	lowerReq.HeadRef = "stack"
	if err := metadata.CreateRequest(f.g, lowerReq, "keenan"); err != nil {
		t.Fatal(err)
	}
	upperReq, err := metadata.NewRequest("Upper", "why", "keenan", "stack", upper, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(f.g, upperReq, "keenan"); err != nil {
		t.Fatal(err)
	}

	// An admin on an unprotected base needs no approval; the follower is the point.
	if _, err := Land(f.gate("owner", access.Admin), upperReq.ID, "owner", now); err != nil {
		t.Fatalf("land: %v", err)
	}
	if tip, _ := f.g.RevParse("refs/heads/stack"); tip != upper {
		t.Fatalf("stack = %s, want %s", tip, upper)
	}
	got, err := metadata.GetRequest(f.g, lowerReq.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "open" {
		t.Fatalf("lower state = %q, want open", got.State)
	}
	if got.Head != upper {
		t.Fatalf("lower head = %s, want the merged stack tip %s", got.Head, upper)
	}
}

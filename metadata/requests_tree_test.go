package metadata

// A pushed merge commit is accepted only when its tree is the merge of the branch
// tip and the reviewed head. The two parents alone are a shape, not a landing.

import (
	"errors"
	"strings"
	"testing"

	"github.com/rodent-software/vole/core/git"
)

func commitFile(t *testing.T, g *git.Repo, parent, name, content, msg string) string {
	t.Helper()
	blob, err := g.HashObject([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: name}})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(tree, parent, msg)
	if err != nil {
		t.Fatal(err)
	}
	return commit
}

func TestFindApprovedMatchChecksTheMergeTree(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	base := commitFile(t, g, "", "a.md", "one\n", "base")
	head := commitFile(t, g, base, "c.md", "two\n", "the reviewed head")
	moved := commitFile(t, g, base, "b.md", "other\n", "the base moved")
	if err := g.UpdateRef("refs/heads/main", moved); err != nil {
		t.Fatal(err)
	}

	// The merge the branch would make, and a merge with the right parents but an
	// extra file that nobody reviewed.
	tree, conflicts, err := g.MergeTree(moved, head)
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) > 0 {
		t.Fatalf("fixture conflict: %v", conflicts)
	}
	good, err := g.CommitMergeTree(tree, []string{moved, head}, "merge", "")
	if err != nil {
		t.Fatal(err)
	}
	blobC, _ := g.HashObject([]byte("two\n"))
	blobB, _ := g.HashObject([]byte("other\n"))
	blobX, _ := g.HashObject([]byte("smuggled\n"))
	badTree, err := g.MkTree([]git.Entry{
		{Mode: "100644", Type: "blob", SHA: blobC, Name: "c.md"},
		{Mode: "100644", Type: "blob", SHA: blobB, Name: "b.md"},
		{Mode: "100644", Type: "blob", SHA: blobX, Name: "x.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	bad, err := g.CommitMergeTree(badTree, []string{moved, head}, "merge", "")
	if err != nil {
		t.Fatal(err)
	}

	req := &Request{
		ID: reqIDA, Title: "Land it", Author: "keenan", Base: "main",
		Head: head, State: "open",
		Approvals: []Approval{{Principal: "wilbur", Base: "main", Head: head}},
	}
	reqs := []*Request{req}

	m, err := FindApprovedMatch(g, reqs, ApprovalRequirement{
		Branch: "main", NewTip: good, OldTip: moved, Required: 1,
	})
	if err != nil || m == nil {
		t.Fatalf("the exact merge was refused: %+v, %v", m, err)
	}

	m, err = FindApprovedMatch(g, reqs, ApprovalRequirement{
		Branch: "main", NewTip: bad, OldTip: moved, Required: 1,
	})
	if m != nil {
		t.Fatalf("a merge carrying an unapproved file matched: %+v", m)
	}
	var mismatch *TreeMismatchError
	if !errors.As(err, &mismatch) {
		t.Fatalf("refusal = %v, want a TreeMismatchError", err)
	}
	if !strings.Contains(err.Error(), "does not carry the result") || !strings.Contains(err.Error(), reqIDA) {
		t.Fatalf("refusal does not explain the mismatch: %v", err)
	}
}

// A merge that resolved a conflict is not a clean merge of the two sides, so the
// approval cannot cover it.
func TestFindApprovedMatchRefusesAResolvedConflict(t *testing.T) {
	t.Parallel()
	g := newRequestRepo(t)
	base := commitFile(t, g, "", "a.md", "one\n", "base")
	head := commitFile(t, g, base, "a.md", "branch\n", "branch edit")
	moved := commitFile(t, g, base, "a.md", "base edit\n", "base edit")
	if err := g.UpdateRef("refs/heads/main", moved); err != nil {
		t.Fatal(err)
	}
	blob, _ := g.HashObject([]byte("resolved\n"))
	tree, _ := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: "a.md"}})
	resolved, err := g.CommitMergeTree(tree, []string{moved, head}, "merge", "")
	if err != nil {
		t.Fatal(err)
	}
	reqs := []*Request{{
		ID: reqIDA, Title: "Land it", Author: "keenan", Base: "main", Head: head, State: "open",
		Approvals: []Approval{{Principal: "wilbur", Base: "main", Head: head}},
	}}
	_, err = FindApprovedMatch(g, reqs, ApprovalRequirement{
		Branch: "main", NewTip: resolved, OldTip: moved, Required: 1,
	})
	var mismatch *TreeMismatchError
	if !errors.As(err, &mismatch) || len(mismatch.Conflicts) == 0 {
		t.Fatalf("a resolved conflict was accepted or not explained: %v", err)
	}
}

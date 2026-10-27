package web

import (
	"testing"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/metadata"
)

func findTreeNode(nodes []*treeNode, path string) *treeNode {
	for _, n := range nodes {
		if n.Path == path {
			return n
		}
		if n.Type == "tree" {
			if found := findTreeNode(n.Children, path); found != nil {
				return found
			}
		}
	}
	return nil
}

func TestBuildReviewTreeStatusesAndActiveAncestors(t *testing.T) {
	files := []diffFile{
		{NewPath: "docs/new.md"},
		{OldPath: "old.go", NewPath: "new.go"},
		{OldPath: "removed.txt"},
		{OldPath: "keep.go", NewPath: "keep.go"},
	}
	tree := buildReviewTree(files, "docs/new.md")

	for path, want := range map[string]string{
		"docs/new.md": "A",
		"new.go":      "R",
		"removed.txt": "D",
		"keep.go":     "M",
	} {
		node := findTreeNode(tree, path)
		if node == nil {
			t.Fatalf("tree is missing %s", path)
		}
		if node.Status != want {
			t.Fatalf("%s status = %q, want %q", path, node.Status, want)
		}
	}
	if node := findTreeNode(tree, "docs/new.md"); !node.Active {
		t.Fatal("the selected file is not active")
	}
	if docs := findTreeNode(tree, "docs"); docs == nil || !docs.Open {
		t.Fatal("the selected file's directory is not open")
	}
	// Deleted files keep their old path; renamed files take the new one.
	if findTreeNode(tree, "old.go") != nil {
		t.Fatal("the renamed file is still keyed by its old path")
	}
}

// commitWith writes one file over parent and answers the commit id, so these tests
// can build the two landing shapes without the review flow.
func commitWith(t *testing.T, g *git.Repo, parent, name, content, msg string) string {
	t.Helper()
	blob, err := g.HashObject([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: name}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := g.CommitTree(tree, parent, msg)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// A merged request is reviewed against where it landed from, not against the base as
// it is now: after the landing the base contains the head, so a diff of the two is
// empty. The recorded base is what answers that; a record written before it existed
// falls back to the merge commit's first parent, because that is what the base was.
func TestMergedDiffRangeNamesTheBaseTheChangeStartedFrom(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	base := commitWith(t, g, "", "readme.md", "v1\n", "base")
	head := commitWith(t, g, base, "readme.md", "v2\n", "change")
	tree, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	landing, err := g.CommitMergeTree(tree, []string{base, head}, "merge the change", "keenan")
	if err != nil {
		t.Fatal(err)
	}

	recorded := &metadata.Request{Base: "main", Head: head, State: "merged", MergedBase: base, MergedHead: landing}
	if from, to := mergedDiffRange(g, recorded); from != base || to != landing {
		t.Fatalf("recorded range = %s..%s, want %s..%s", from, to, base, landing)
	}

	// No recorded base, but the landing itself was a merge: its first parent is the
	// base tip the merge started from.
	legacy := &metadata.Request{Base: "main", Head: head, State: "merged", MergedHead: landing}
	if from, to := mergedDiffRange(g, legacy); from != base || to != landing {
		t.Fatalf("legacy merge range = %s..%s, want %s..%s", from, to, base, landing)
	}

	// A fast-forward landing's head is not a merge commit, so nothing is claimed: an
	// empty range is better than a diff of the branch's own history.
	fastForward := &metadata.Request{Base: "main", Head: head, State: "merged", MergedHead: head}
	if from, to := mergedDiffRange(g, fastForward); from != "" || to != "" {
		t.Fatalf("fast-forward range = %s..%s, want none", from, to)
	}
}

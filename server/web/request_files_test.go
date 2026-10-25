package web

import "testing"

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

package metadata

import (
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
)

func TestLoadIssueAtReadsOnlyTheTarget(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	tree, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := g.CommitTree(tree, "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(Ref, seed); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	target, err := NewIssue("Target", "target body", "keenan", []string{"bug"}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, target, "keenan"); err != nil {
		t.Fatal(err)
	}
	other, err := NewIssue("Other", "other body", "keenan", nil, nil, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, other, "keenan"); err != nil {
		t.Fatal(err)
	}
	c, err := NewIssueComment("One comment", "wilbur", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := AddIssueComment(g, target.ID, c, "wilbur"); err != nil {
		t.Fatal(err)
	}

	got, found, err := LoadIssueAt(g, Ref, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("target issue was not found")
	}
	if got.ID != target.ID || got.Title != "Target" || got.Description != "target body\n" {
		t.Fatalf("loaded %+v, want the target issue", got)
	}
	if len(got.Comments) != 1 || strings.TrimSpace(got.Comments[0].Body) != "One comment" {
		t.Fatalf("comments = %+v, want the one comment", got.Comments)
	}
	if got.ID == other.ID {
		t.Fatal("LoadIssueAt returned the wrong issue")
	}

	_, found, err = LoadIssueAt(g, Ref, "01M5JR2JK29KKMAA1T9MDNTPB0")
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("a missing issue was reported as found")
	}
	// An id is used as a path segment, so anything that is not a ULID is simply
	// not an issue rather than a chance to read outside issues/.
	_, found, err = LoadIssueAt(g, Ref, "../../etc/passwd")
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatal("a non-ULID was read as an issue")
	}
}

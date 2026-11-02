package metadata

// A metadata write reads the branch once, and decides against the tree it is about
// to replace. These tests hold both halves: the process count that makes the first
// true, and the landed change that makes the second matter.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
)

func writeRepo(t *testing.T) *git.Repo {
	t.Helper()
	root := t.TempDir()
	if err := git.InitBare(root, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(root)
	seed, err := g.CommitTree(mustTree(t, g), "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(Ref, seed); err != nil {
		t.Fatal(err)
	}
	return g
}

// TestCommentReadsTheBranchOnce is the regression test for the second read: a write
// used to load the metadata and then let CommitFiles read it again, so a comment cost
// two tree walks. GIT_TRACE counts the child git processes, and one walk is one
// ls-tree and one cat-file --batch.
func TestCommentReadsTheBranchOnce(t *testing.T) {
	g := writeRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	iss, err := NewIssue("Comments cost one read", "", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, iss, "keenan"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		other, err := NewIssue(fmt.Sprintf("Unrelated %d", i), "", "keenan", nil, nil, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := CreateIssue(g, other, "keenan"); err != nil {
			t.Fatal(err)
		}
	}

	trace := filepath.Join(t.TempDir(), "git.trace")
	traced := *g
	traced.ExtraEnv = append(traced.ExtraEnv, "GIT_TRACE="+trace)

	c, err := NewIssueComment("one comment", "keenan", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := AddIssueComment(&traced, iss.ID, c, "keenan"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	// A branch with 21 issues on it, and the comment still reads it once.
	for _, call := range []string{"ls-tree", "cat-file"} {
		if n := bytes.Count(data, []byte(call)); n != 1 {
			t.Fatalf("one comment ran %s %d times, want 1:\n%s", call, n, data)
		}
	}
}

// TestEditKeepsAChangeThatLandedFirst is what reading inside the commit buys. The
// branch moves between this writer's first decision and its commit — a push, or a
// writer that went around the lock — and the retry makes the decision again against
// the tree it is about to write, so the other change survives instead of being
// replaced by what this writer saw earlier.
func TestEditKeepsAChangeThatLandedFirst(t *testing.T) {
	g := writeRepo(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	iss, err := NewIssue("Two editors", "", "keenan", []string{"bug"}, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateIssue(g, iss, "keenan"); err != nil {
		t.Fatal(err)
	}

	decisions := 0
	got, err := UpdateIssue(g, iss.ID, func(cur *Issue) error {
		decisions++
		if decisions == 1 {
			// Somebody else added a label and their commit landed. The ref move is
			// the event this writer has to notice, and the attempt that made it loses
			// the compare-and-swap.
			if err := handEditIssue(g, iss.ID, "Two editors", []string{"bug", "docs"}); err != nil {
				return fmt.Errorf("hand edit: %w", err)
			}
			cur.Labels = append(cur.Labels, "extra")
			return nil
		}
		if len(cur.Labels) != 2 || cur.Labels[1] != "docs" {
			return fmt.Errorf("the write did not see the tree it is writing: labels %v", cur.Labels)
		}
		cur.Labels = append(cur.Labels, "extra")
		return nil
	}, "keenan")
	if err != nil {
		t.Fatal(err)
	}
	if decisions < 2 {
		t.Fatalf("the write needed %d decision(s), so it never retried", decisions)
	}
	if len(got.Labels) != 3 || got.Labels[2] != "extra" {
		t.Fatalf("labels = %v, want [bug docs extra]", got.Labels)
	}
	// And the branch agrees, rather than keeping the first writer's stale copy.
	stored, found, err := LoadIssueAt(g, Ref, iss.ID)
	if err != nil || !found {
		t.Fatalf("reading the issue back: %v, found %v", err, found)
	}
	if strings.Join(stored.Labels, ",") != "bug,docs,extra" {
		t.Fatalf("stored labels = %v, want [bug docs extra]", stored.Labels)
	}
}

// handEditIssue writes one issue straight onto the branch, the way another writer
// would: a new commit and a ref move, with no lock held and no metadata writer
// involved.
func handEditIssue(g *git.Repo, id, title string, labels []string) error {
	files, err := g.FlatTree(Ref)
	if err != nil {
		return err
	}
	raw, err := renderIssue(&Issue{
		ID:      id,
		Title:   title,
		State:   "open",
		Author:  "wilbur",
		Created: time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC),
		Labels:  labels,
	})
	if err != nil {
		return err
	}
	files[IssuesDir+"/"+id+"/"+issueName] = raw
	tree, err := git.WriteFlatTree(g, files)
	if err != nil {
		return err
	}
	old, err := g.RevParseRaw(Ref)
	if err != nil {
		return err
	}
	commit, err := g.CommitTree(tree, old, "issue: hand edit")
	if err != nil {
		return err
	}
	return g.UpdateRef(Ref, commit)
}

// A write whose decision fails still says why, and names the thing the caller asked
// for rather than the branch it was reading.
func TestWritingAMissingEntityNamesIt(t *testing.T) {
	g := writeRepo(t)
	missing := "01M5JR2JK29KKMAA1T9MDNTRB9"
	if _, err := UpdateIssue(g, missing, func(*Issue) error { return nil }, "keenan"); err == nil ||
		!strings.Contains(err.Error(), "no issue "+missing) {
		t.Fatalf("edit of a missing issue = %v", err)
	}
	c, err := NewIssueComment("hello", "keenan", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := AddIssueComment(g, missing, c, "keenan"); err == nil ||
		!strings.Contains(err.Error(), "no issue "+missing) {
		t.Fatalf("comment on a missing issue = %v", err)
	}
	if _, err := EditIssueComment(g, missing, c.ID, "changed", "keenan"); err == nil ||
		!strings.Contains(err.Error(), "no issue "+missing) {
		t.Fatalf("edit of a comment on a missing issue = %v", err)
	}
}

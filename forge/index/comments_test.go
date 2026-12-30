package index

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openCommentStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func insertIndexedComment(t *testing.T, s *Store, parent, id, author string, at time.Time) {
	t.Helper()
	if _, err := s.db.Exec(
		`INSERT INTO comments(repo_id, kind, parent, id, author, created) VALUES('r1','issue',?,?,?,?)`,
		parent, id, author, at.Unix()); err != nil {
		t.Fatal(err)
	}
}

func TestCommentsReturnsCreationOrder(t *testing.T) {
	t.Parallel()
	s := openCommentStore(t)
	base := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	// Inserted out of order: the ids disagree with the timestamps, and two
	// comments share an instant.
	insertIndexedComment(t, s, "issue-1", "a-late", "late", base.Add(2*time.Hour))
	insertIndexedComment(t, s, "issue-1", "z-tie", "tie-z", base.Add(3*time.Hour))
	insertIndexedComment(t, s, "issue-1", "z-early", "early", base.Add(time.Hour))
	insertIndexedComment(t, s, "issue-1", "a-tie", "tie-a", base.Add(3*time.Hour))

	rows, err := s.Comments("r1", "issue", "issue-1")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range rows {
		got = append(got, row.ID)
	}
	want := []string{"z-early", "a-late", "a-tie", "z-tie"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("Comments order = %v, want %v", got, want)
	}
}

func TestCommentSummariesReturnsCreationOrder(t *testing.T) {
	t.Parallel()
	s := openCommentStore(t)
	base := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	insertIndexedComment(t, s, "issue-2", "b-second", "second", base.Add(2*time.Hour))
	insertIndexedComment(t, s, "issue-1", "a-late", "late", base.Add(2*time.Hour))
	insertIndexedComment(t, s, "issue-2", "a-first", "first", base.Add(time.Hour))
	insertIndexedComment(t, s, "issue-1", "z-early", "early", base.Add(time.Hour))
	insertIndexedComment(t, s, "issue-1", "z-tie", "tie-z", base.Add(3*time.Hour))
	insertIndexedComment(t, s, "issue-1", "a-tie", "tie-a", base.Add(3*time.Hour))

	summaries, err := s.CommentSummaries("r1", "issue")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, summary := range summaries {
		got = append(got, summary.Parent+"/"+summary.ID)
	}
	want := []string{
		"issue-1/z-early",
		"issue-1/a-late",
		"issue-1/a-tie",
		"issue-1/z-tie",
		"issue-2/a-first",
		"issue-2/b-second",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("CommentSummaries order = %v, want %v", got, want)
	}
}

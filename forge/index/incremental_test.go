package index

// An incremental refresh is only correct if it leaves the rows it did not touch
// alone. These tests hold that: a new issue must not delete the repository's
// rows, and a comment or label edit must not consume a number.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

func incrementalRepo(t *testing.T) (*Store, *repo.Meta, *git.Repo) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "r.git")
	if err := git.InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(dir)
	tree, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := g.CommitTree(tree, "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(metadata.Ref, seed); err != nil {
		t.Fatal(err)
	}

	s, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if _, err := s.db.Exec(`INSERT INTO repos(id, name, created) VALUES('r1','demo',0)`); err != nil {
		t.Fatal(err)
	}
	return s, &repo.Meta{ID: "r1", Name: "demo", Dir: dir}, g
}

func createIndexedIssue(t *testing.T, g *git.Repo, title string, at time.Time, labels, assignees []string) *metadata.Issue {
	t.Helper()
	iss, err := metadata.NewIssue(title, "body of "+title, "keenan", labels, assignees, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss, "keenan"); err != nil {
		t.Fatal(err)
	}
	return iss
}

func watchedDeletes(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`CREATE TABLE index_deletes(table_name TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"issues", "issue_labels", "issue_assignees", "entity_numbers"} {
		trigger := `CREATE TRIGGER ` + table + `_deleted AFTER DELETE ON ` + table +
			` BEGIN INSERT INTO index_deletes VALUES('` + table + `'); END;`
		if _, err := s.db.Exec(trigger); err != nil {
			t.Fatal(err)
		}
	}
}

func deleteCount(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM index_deletes`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEnsureAddsOneIssueWithoutDeletingTheIndex(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	first := createIndexedIssue(t, g, "First issue", now, []string{"bug"}, []string{"keenan"})
	second := createIndexedIssue(t, g, "Second issue", now.Add(time.Minute), nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	watchedDeletes(t, s)

	third := createIndexedIssue(t, g, "Third issue", now.Add(2*time.Minute), []string{"cli"}, []string{"wilbur"})
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if n := deleteCount(t, s); n != 0 {
		t.Fatalf("adding one issue deleted %d index rows, want 0", n)
	}

	rows, err := s.Issues(m.ID, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("issues = %d, want 3", len(rows))
	}
	wantNumbers := map[string]int{first.ID: 1, second.ID: 2, third.ID: 3}
	for _, row := range rows {
		if row.Number != wantNumbers[row.ID] {
			t.Fatalf("issue %s number = %d, want %d", row.ID, row.Number, wantNumbers[row.ID])
		}
	}
	for _, row := range rows {
		if row.ID != third.ID {
			continue
		}
		if len(row.Labels) != 1 || row.Labels[0] != "cli" {
			t.Fatalf("labels = %v, want [cli]", row.Labels)
		}
		if len(row.Assignees) != 1 || row.Assignees[0] != "wilbur" {
			t.Fatalf("assignees = %v, want [wilbur]", row.Assignees)
		}
	}
}

func TestEnsureUpdatesOneIssueWithoutAddingANumber(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Working issue", now, []string{"bug"}, nil)
	other := createIndexedIssue(t, g, "Other issue", now.Add(time.Minute), nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	comment, err := metadata.NewIssueComment("A comment", "keenan", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddIssueComment(g, iss.ID, comment, "keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := metadata.UpdateIssue(g, iss.ID, func(iss *metadata.Issue) error {
		iss.Labels = []string{"cli"}
		return nil
	}, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Issues(m.ID, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("issues = %d, want 2", len(rows))
	}
	for _, row := range rows {
		switch row.ID {
		case iss.ID:
			if row.Comments != 1 {
				t.Fatalf("comment count = %d, want 1", row.Comments)
			}
			if len(row.Labels) != 1 || row.Labels[0] != "cli" {
				t.Fatalf("labels = %v, want [cli]", row.Labels)
			}
			if row.Number != 1 {
				t.Fatalf("number = %d, want 1", row.Number)
			}
		case other.ID:
			if row.Number != 2 {
				t.Fatalf("other number = %d, want 2", row.Number)
			}
		}
	}
	var numbered int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM entity_numbers WHERE repo_id=?`, m.ID).Scan(&numbered); err != nil {
		t.Fatal(err)
	}
	if numbered != 2 {
		t.Fatalf("entity numbers = %d, want 2 (an edit must not consume one)", numbered)
	}
}

func TestEnsureRebuildsWhenTheIndexIsMissing(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	iss := createIndexedIssue(t, g, "Keep me", time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC), nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`
DELETE FROM issues;
DELETE FROM issue_labels;
DELETE FROM issue_assignees;
DELETE FROM entity_numbers;
UPDATE repos SET issues_sha='';`); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Issues(m.ID, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != iss.ID || rows[0].Number != 1 {
		t.Fatalf("rebuilt rows = %+v, want the issue at #1", rows)
	}
}

func TestEnsureKeepsANumberSpentInsideTheRange(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	// An entity created and deleted again between two refreshes still consumed a
	// number. The next issue must not take it, or the index would disagree with
	// the full history the branch can always reproduce.
	gone := createIndexedIssue(t, g, "Deleted again", now, nil, nil)
	if _, err := git.CommitFiles(g, metadata.Ref, func(files map[string][]byte) error {
		delete(files, "issues/"+gone.ID+"/issue.md")
		return nil
	}, "delete the issue again", "keenan"); err != nil {
		t.Fatal(err)
	}
	kept := createIndexedIssue(t, g, "Stays", now.Add(time.Minute), nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	rows, err := s.Issues(m.ID, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != kept.ID || rows[0].Number != 2 {
		t.Fatalf("rows = %+v, want %s at #2", rows, kept.ID)
	}
	var numbered int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM entity_numbers WHERE repo_id=?`, m.ID).Scan(&numbered); err != nil {
		t.Fatal(err)
	}
	if numbered != 2 {
		t.Fatalf("entity numbers = %d, want 2 (the deleted creation keeps its number)", numbered)
	}
}

// TestEnsureDerivesNewNumbersFromTheRangeOnly is the regression test for the
// cost a long branch used to add to every refresh: the numbering request names a
// commit range, not the whole tip.
//
// It is not parallel because it sets GIT_TRACE for the git subprocesses the
// fixture starts.
func TestEnsureDerivesNewNumbersFromTheRangeOnly(t *testing.T) {
	s, m, g := incrementalRepo(t)
	// History under a path the numbering does not care about. A full walk still
	// has to traverse these commits; the range does not.
	for i := 0; i < 10; i++ {
		if _, err := git.CommitFiles(g, metadata.Ref, func(files map[string][]byte) error {
			files[fmt.Sprintf("runs/old%d/1/record.md", i)] = []byte("record\n")
			return nil
		}, "old record", "keenan"); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	createIndexedIssue(t, g, "First", now, nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	trace := filepath.Join(t.TempDir(), "git.trace")
	t.Setenv("GIT_TRACE", trace)
	createIndexedIssue(t, g, "Second", now.Add(time.Minute), nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.Contains(line, "--diff-filter=A") {
			continue
		}
		seen++
		if !strings.Contains(line, "..") {
			t.Fatalf("numbering walked the whole tip instead of the new range: %s", line)
		}
	}
	if seen == 0 {
		t.Fatal("no numbering git call was traced; the test did not observe the refresh")
	}
}

// TestEnsureDatesAnIssueFromItsNewestChange pins what the issues list sorts by.
// The metadata branch has no updated field, so the date comes from the commits:
// a comment, an edit, or an edit reverted inside the refreshed range all move it,
// and a full rebuild derives the same value as the incremental refresh.
func TestEnsureDatesAnIssueFromItsNewestChange(t *testing.T) {
	s, m, g := incrementalRepo(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	// The commit dates are the fixture; the branch's own commits would otherwise
	// all land in the same second and the test could not tell them apart.
	at := func(offset time.Duration) {
		t.Helper()
		date := fmt.Sprintf("%d +0000", base.Add(offset).Unix())
		t.Setenv("GIT_AUTHOR_DATE", date)
		t.Setenv("GIT_COMMITTER_DATE", date)
	}
	rowOf := func(t *testing.T, id string) IssueRow {
		t.Helper()
		rows, err := s.Issues(m.ID, Filter{})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.ID == id {
				return row
			}
		}
		t.Fatalf("no indexed row for %s", id)
		return IssueRow{}
	}

	at(time.Hour)
	first := createIndexedIssue(t, g, "First", base.Add(time.Hour), nil, nil)
	at(2 * time.Hour)
	second := createIndexedIssue(t, g, "Second", base.Add(2*time.Hour), nil, nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if got := rowOf(t, first.ID).Updated; !got.Equal(base.Add(time.Hour)) {
		t.Fatalf("a fresh issue updated = %v, want its opening commit %v", got, base.Add(time.Hour))
	}

	// A comment is activity: the issue it is on becomes the most recently updated
	// one, even though the other issue was filed later.
	at(3 * time.Hour)
	comment, err := metadata.NewIssueComment("A comment", "keenan", base.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddIssueComment(g, first.ID, comment, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if got := rowOf(t, first.ID).Updated; !got.Equal(base.Add(3 * time.Hour)) {
		t.Fatalf("updated after a comment = %v, want %v", got, base.Add(3*time.Hour))
	}
	if got := rowOf(t, second.ID).Updated; !got.Equal(base.Add(2 * time.Hour)) {
		t.Fatalf("the untouched issue updated = %v, want %v", got, base.Add(2*time.Hour))
	}
	rows, err := s.Issues(m.ID, Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != first.ID {
		t.Fatalf("default order = %+v, want the commented issue first", rows)
	}

	// Two edits that cancel out leave the tree where it started. The tree diff
	// sees nothing; the commits still happened, and the list has to say so.
	at(4 * time.Hour)
	if _, err := metadata.UpdateIssue(g, first.ID, func(iss *metadata.Issue) error {
		iss.Labels = []string{"cli"}
		return nil
	}, "keenan"); err != nil {
		t.Fatal(err)
	}
	at(5 * time.Hour)
	if _, err := metadata.UpdateIssue(g, first.ID, func(iss *metadata.Issue) error {
		iss.Labels = nil
		return nil
	}, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	incremental := rowOf(t, first.ID).Updated
	if !incremental.Equal(base.Add(5 * time.Hour)) {
		t.Fatalf("updated after an edit and its revert = %v, want %v", incremental, base.Add(5*time.Hour))
	}

	// A rebuild walks the whole branch. It must land on the same date, or the two
	// ways of filling the index would disagree about the same repository.
	if err := s.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	if rebuilt := rowOf(t, first.ID).Updated; !rebuilt.Equal(incremental) {
		t.Fatalf("rebuilt updated = %v, incremental = %v", rebuilt, incremental)
	}
}

// TestEnsureDatesARequestFromItsNewestChange is the request half of the list's
// activity sort. A comment or an approval moves the date; the incremental refresh
// and a full rebuild derive the same one.
func TestEnsureDatesARequestFromItsNewestChange(t *testing.T) {
	s, m, g := incrementalRepo(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := func(offset time.Duration) {
		t.Helper()
		date := fmt.Sprintf("%d +0000", base.Add(offset).Unix())
		t.Setenv("GIT_AUTHOR_DATE", date)
		t.Setenv("GIT_COMMITTER_DATE", date)
	}

	at(time.Hour)
	first := createIndexedRequest(t, g, "First change", base.Add(time.Hour), nil)
	at(2 * time.Hour)
	second := createIndexedRequest(t, g, "Second change", base.Add(2*time.Hour), nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	rowOf := func(t *testing.T, id string) RequestRow {
		t.Helper()
		rows, err := s.Requests(m.ID, RequestFilter{})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.ID == id {
				return row
			}
		}
		t.Fatalf("no indexed row for %s", id)
		return RequestRow{}
	}
	if got := rowOf(t, first.ID).Updated; !got.Equal(base.Add(time.Hour)) {
		t.Fatalf("a fresh request updated = %v, want its opening commit %v", got, base.Add(time.Hour))
	}

	// A comment moves the date, and the commented change takes the first row.
	at(3 * time.Hour)
	comment, err := metadata.NewRequestComment("A review note", "wilbur", base.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddRequestComment(g, first.ID, comment, "wilbur"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if got := rowOf(t, first.ID).Updated; !got.Equal(base.Add(3 * time.Hour)) {
		t.Fatalf("updated after a comment = %v, want %v", got, base.Add(3*time.Hour))
	}
	if got := rowOf(t, second.ID).Updated; !got.Equal(base.Add(2 * time.Hour)) {
		t.Fatalf("the untouched request updated = %v, want %v", got, base.Add(2*time.Hour))
	}
	rows, err := s.Requests(m.ID, RequestFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != first.ID {
		t.Fatalf("default order = %+v, want the commented change first", rows)
	}

	// An approval is activity too: it changes the request's directory.
	at(4 * time.Hour)
	if _, err := metadata.ApproveRequest(g, first.ID, "wilbur", "main", requestHead, base.Add(4*time.Hour), "wilbur"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	incremental := rowOf(t, first.ID).Updated
	if !incremental.Equal(base.Add(4 * time.Hour)) {
		t.Fatalf("updated after an approval = %v, want %v", incremental, base.Add(4*time.Hour))
	}

	if err := s.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	if rebuilt := rowOf(t, first.ID).Updated; !rebuilt.Equal(incremental) {
		t.Fatalf("rebuilt updated = %v, incremental = %v", rebuilt, incremental)
	}
}

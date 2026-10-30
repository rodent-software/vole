package index

// The index is derived, which is what lets a schema change be a rebuild instead
// of a migration chain. These tests hold that promise to its two halves: a file
// written by an older build is emptied rather than misread, and the version it
// reports is the one this build writes.

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestSearchIssuesMatchesTitleNumberAndIDPrefix(t *testing.T) {
	t.Parallel()
	s, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	const (
		first  = "01M5JR2JK29KKMAA1T9MDNTPBP"
		second = "01M5JR2JK29KKMAA1T9MDNTRBZ"
	)
	for _, issue := range []struct {
		id     string
		title  string
		number int
	}{
		{first, "Quick retry on timeout", 42},
		{second, "Slow parser", 43},
	} {
		if _, err := s.db.Exec(
			`INSERT INTO issues(repo_id, id, title, state, author, created) VALUES('r1',?,?,'open','keenan',0)`,
			issue.id, issue.title); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(
			`INSERT INTO entity_numbers(repo_id, number, kind, id) VALUES('r1',?,'issue',?)`,
			issue.number, issue.id); err != nil {
			t.Fatal(err)
		}
	}

	for _, test := range []struct {
		term string
		want []string
	}{
		{"quick", []string{first}},
		{"Quick", []string{first}},
		{"#42", []string{first}},
		{"42", []string{first}},
		{"01M5JR2JK29KKMAA1T9MDNTR", []string{second}},
		{first, []string{first}},
		{"nothing", nil},
		{"", nil},
	} {
		got, err := s.SearchIssues("r1", test.term, 8)
		if err != nil {
			t.Fatalf("SearchIssues(%q): %v", test.term, err)
		}
		ids := make([]string, len(got))
		for i, issue := range got {
			ids[i] = issue.ID
		}
		if !slices.Equal(ids, test.want) {
			t.Fatalf("SearchIssues(%q) = %v, want %v", test.term, ids, test.want)
		}
	}
}

func TestSchemaVersionDropsRowsFromAnOlderShape(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Rows as an older build would have left them, with the file claiming the
	// previous version — the state every existing instance is in on upgrade.
	if _, err := s.db.Exec(`
INSERT INTO repos(id, name, created, issues_sha) VALUES('r1','demo',0,'deadbeef');
INSERT INTO issues(repo_id, id, title, state, author, created) VALUES('r1','i1','stale','open','keenan',0);
INSERT INTO issue_labels(repo_id, issue_id, label) VALUES('r1','i1','old');
INSERT INTO issue_assignees(repo_id, issue_id, assignee) VALUES('r1','i1','wilbur');
PRAGMA user_version = 1;`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Opening with this build clears the derived rows and leaves the repo with no
	// indexed issues, so the next read rebuilds it from git instead of serving
	// rows derived from a shape that no longer exists.
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	for _, q := range []string{
		`SELECT COUNT(*) FROM issues`,
		`SELECT COUNT(*) FROM issue_labels`,
		`SELECT COUNT(*) FROM issue_assignees`,
		`SELECT COUNT(*) FROM entity_numbers`,
	} {
		var n int
		if err := s2.db.QueryRow(q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if n != 0 {
			t.Fatalf("%s = %d, want 0 after a version bump", q, n)
		}
	}
	var sha string
	if err := s2.db.QueryRow(`SELECT issues_sha FROM repos WHERE id='r1'`).Scan(&sha); err != nil {
		t.Fatal(err)
	}
	if sha != "" {
		t.Fatalf("issues_sha = %q, want empty so the repo is re-read from git", sha)
	}
	var v int
	if err := s2.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != schemaVersion {
		t.Fatalf("user_version = %d, want %d", v, schemaVersion)
	}

	// A second open is a no-op: the fix is not re-applied every time.
	if _, err := s2.db.Exec(`INSERT INTO issues(repo_id, id, title, state, author, created) VALUES('r1','i2','fresh','open','keenan',0)`); err != nil {
		t.Fatal(err)
	}
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
	s3, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s3.Close()
	var n int
	if err := s3.db.QueryRow(`SELECT COUNT(*) FROM issues`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("reopening at the current version dropped rows: %d", n)
	}
}

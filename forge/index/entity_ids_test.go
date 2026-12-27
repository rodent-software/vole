package index

import (
	"path/filepath"
	"testing"
)

func TestEntityPrefixResolvesUniqueIDsOnly(t *testing.T) {
	t.Parallel()
	s, err := Open(filepath.Join(t.TempDir(), "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	const (
		issueA = "01M5JR2JK29KKMAA1T9MDNTPE1"
		issueB = "01M5JR2JK29KKMAA1T9MDNTPE2"
		reqA   = "01M6YR2JK29KKMAA1T9MDNTR01"
	)
	for _, row := range []struct {
		id, kind string
		number   int
	}{
		{issueA, "issue", 1},
		{issueB, "issue", 2},
		{reqA, "request", 3},
	} {
		if _, err := s.db.Exec(
			`INSERT INTO entity_numbers(repo_id, number, kind, id) VALUES('r1',?,?,?)`,
			row.number, row.kind, row.id); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		prefix   string
		id, kind string
		ok       bool
	}{
		{"01M5JR2J", "", "", false}, // two entities share this prefix
		{"01M5JR2JK29KKMAA1T9MDNTPE1", issueA, "issue", true},
		{"01m6yr2jk29kkmaa1t9mdntr01", reqA, "request", true},
		{"01m6yr2j", reqA, "request", true},
		{"01M", "", "", false},   // too short
		{"01M5%", "", "", false}, // LIKE wildcard cannot widen a match
		{"01M5_", "", "", false}, // LIKE wildcard cannot widen a match
		{"not-a-ulid-prefix", "", "", false},
		{"01M5ZZZZ", "", "", false},
	}
	for _, tc := range cases {
		id, kind, ok := s.EntityPrefix("r1", tc.prefix)
		if id != tc.id || kind != tc.kind || ok != tc.ok {
			t.Errorf("EntityPrefix(%q) = %q, %q, %v; want %q, %q, %v",
				tc.prefix, id, kind, ok, tc.id, tc.kind, tc.ok)
		}
	}
	// Another repository's rows are not visible through this repo id.
	if _, _, ok := s.EntityPrefix("r2", "01M6YR2J"); ok {
		t.Fatal("EntityPrefix leaked an entity from another repository")
	}
}

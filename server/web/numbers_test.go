package web

import "testing"

// TestNumberedTitle pins the order a document title reads in: the numbered item
// the reader asked for first, then the tab it belongs to, then the repository.
// The chrome appends the instance name, so the least specific part always comes
// last. A repository that did not number the entity keeps the `#?` label rather
// than silently dropping the number.
func TestNumberedTitle(t *testing.T) {
	cases := []struct {
		name           string
		number         int
		title, section string
		repo           string
		want           string
	}{
		{name: "issue", number: 42, title: "Crash on start", repo: "vole", want: "#42 Crash on start · vole"},
		{name: "change tab", number: 7, title: "Tidy the parser", section: "changes", repo: "vole",
			want: "#7 Tidy the parser · changes · vole"},
		{name: "unnumbered", number: 0, title: "No number", repo: "vole", want: "#? No number · vole"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := numberedTitle(c.number, c.title, c.section, c.repo); got != c.want {
				t.Fatalf("numberedTitle(%d, %q, %q, %q) = %q, want %q",
					c.number, c.title, c.section, c.repo, got, c.want)
			}
		})
	}
}

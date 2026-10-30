package web

import (
	"testing"

	"github.com/rodent-software/vole/core/git"
)

func TestTopLanguageCountsFilesNotBytes(t *testing.T) {
	tree := []git.Entry{
		{Type: "blob", Name: "main.go"},
		{Type: "blob", Name: "server/server.go"},
		{Type: "blob", Name: "README.md"},
		{Type: "blob", Name: "big.bin"},
		{Type: "tree", Name: "vendor"},
	}
	name, class := topLanguage(tree)
	if name != "Go" || class != "lang-go" {
		t.Fatalf("top language = %q (%q), want Go (lang-go)", name, class)
	}
}

func TestTopLanguageIgnoresUnknownWhenAnythingIsKnown(t *testing.T) {
	tree := []git.Entry{
		{Type: "blob", Name: "a.bin"},
		{Type: "blob", Name: "b.bin"},
		{Type: "blob", Name: "notes.md"},
	}
	if name, _ := topLanguage(tree); name != "Markdown" {
		t.Fatalf("top language = %q, want Markdown", name)
	}
	if name, class := topLanguage([]git.Entry{{Type: "blob", Name: "a.bin"}}); name != "" || class != "" {
		t.Fatalf("unknown-only tree = %q (%q), want empty", name, class)
	}
}

func TestPaginateClampsToTheFeed(t *testing.T) {
	events := make([]activityEvent, 120)

	page, p := paginate(events, 1, 50, instanceActivityURL(""), "Activity pages")
	if len(page) != 50 || p.Page != 1 || p.Pages != 3 || p.From != 1 || p.To != 50 {
		t.Fatalf("page 1 = len %d, %+v", len(page), p)
	}
	if p.PrevURL != "" || p.NextURL != "/activity?page=2" {
		t.Fatalf("page 1 links = %q, %q", p.PrevURL, p.NextURL)
	}
	page, p = paginate(events, 2, 50, instanceActivityURL(""), "Activity pages")
	if len(page) != 50 || p.PrevURL != "/activity" || p.NextURL != "/activity?page=3" {
		t.Fatalf("page 2 = len %d, %+v", len(page), p)
	}
	page, p = paginate(events, 3, 50, instanceActivityURL(""), "Activity pages")
	if len(page) != 20 || p.PrevURL != "/activity?page=2" || p.NextURL != "" {
		t.Fatalf("page 3 = len %d, %+v", len(page), p)
	}
	if _, p = paginate(events, 99, 50, instanceActivityURL(""), "Activity pages"); p.Page != 3 {
		t.Fatalf("page 99 clamped to %d, want 3", p.Page)
	}
	if _, p = paginate(events, 0, 50, instanceActivityURL(""), "Activity pages"); p.Page != 1 {
		t.Fatalf("page 0 clamped to %d, want 1", p.Page)
	}
	if page, p = paginate(nil, 4, 50, instanceActivityURL(""), "Activity pages"); page != nil || p.Page != 1 || p.Pages != 1 {
		t.Fatalf("empty feed = %v, %+v", page, p)
	}
	// A filtered feed keeps its filter in the page links: paging must not
	// silently widen what the reader asked for.
	if _, p = paginate(events, 1, 50, instanceActivityURL("issue"), "Activity pages"); p.NextURL != "/activity?kind=issue&page=2" {
		t.Fatalf("filtered next URL = %q", p.NextURL)
	}
	// A page size below one is treated as one rather than dividing by zero.
	if page, _ = paginate(events, 1, 0, instanceActivityURL(""), "Activity pages"); len(page) != 1 {
		t.Fatalf("perPage 0 returned %d events, want 1", len(page))
	}
}

func TestPageSection(t *testing.T) {
	cases := map[string]string{
		"/":              "repos",
		"/r/demo":        "repos",
		"/r/demo/issues": "repos",
		"/activity":      "activity",
		"/repos/new":     "repos",
		"/users":         "users",
		"/users/keenan":  "users",
		"/account":       "account",
		"/login":         "",
		"/status":        "",
	}
	for path, want := range cases {
		if got := pageSection(path); got != want {
			t.Errorf("pageSection(%q) = %q, want %q", path, got, want)
		}
	}
}

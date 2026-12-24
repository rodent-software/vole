package web

// Mobile layout regressions: code views scroll horizontally instead of wrapping,
// compact tables become cards, and the file tree folds away on narrow screens.

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func cssBlock(t *testing.T, source, selector string) string {
	t.Helper()
	pattern := regexp.MustCompile(`(?m)(?:^|\n)` + regexp.QuoteMeta(selector) + `\s*\{([^}]*)\}`)
	match := pattern.FindStringSubmatch(source)
	if match == nil {
		t.Fatalf("stylesheet has no %s rule", selector)
	}
	return match[1]
}

func TestCodeViewsScrollHorizontally(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	source := string(css)

	checks := []struct {
		selector string
		want     []string
		reject   []string
	}{
		{".diff", []string{"overflow-x: auto"}, []string{"overflow: clip"}},
		{".diff table", []string{"width: max-content", "min-width: 100%"}, nil},
		{".diff td.code", []string{"white-space: pre"}, []string{"pre-wrap", "word-break"}},
		{".search-lines-scroll", []string{"overflow-x: auto"}, nil},
		{".search-lines", []string{"width: max-content", "min-width: 100%"}, nil},
		{".search-lines td.code", []string{"white-space: pre"}, []string{"pre-wrap", "word-break"}},
	}
	for _, check := range checks {
		body := cssBlock(t, source, check.selector)
		for _, want := range check.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s rule lacks %q: %s", check.selector, want, strings.TrimSpace(body))
			}
		}
		for _, reject := range check.reject {
			if strings.Contains(body, reject) {
				t.Errorf("%s rule still has %q: %s", check.selector, reject, strings.TrimSpace(body))
			}
		}
	}
}

func TestMobileViewportClipsHorizontalOverflow(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	body := cssBlock(t, string(css), "html, body")
	for _, want := range []string{"overflow-x: clip", "text-size-adjust: 100%"} {
		if !strings.Contains(body, want) {
			t.Errorf("html, body rule lacks %q: %s", want, strings.TrimSpace(body))
		}
	}
}

func TestMobileLayoutMarkup(t *testing.T) {
	t.Parallel()
	templates := map[string][]string{
		"templates/components.html":      {`class="commits mobile-cards"`},
		"templates/request_commits.html": {`class="commits mobile-cards"`},
		"templates/compare.html":         {`class="commits mobile-cards"`, "filter-sep"},
		"templates/code_search.html":     {`class="search-lines-scroll"`},
		"templates/code.html":            {"data-tree-toggle", `class="tree-head"`},
		"templates/commit.html":          {"data-tree-toggle", "commit-body"},
		"templates/request_files.html":   {"data-tree-toggle"},
	}
	for name, wants := range templates {
		body, err := fs.ReadFile(templateFS, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(body), want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}

	app, err := fs.ReadFile(staticFS, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[data-tree-toggle]", "is-collapsed"} {
		if !strings.Contains(string(app), want) {
			t.Errorf("app.js lacks file tree toggle behaviour %q", want)
		}
	}
}

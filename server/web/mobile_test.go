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
	pattern := regexp.MustCompile(`(?m)(?:^|\n)[ \t]*` + regexp.QuoteMeta(selector) + `\s*\{([^}]*)\}`)
	match := pattern.FindStringSubmatch(source)
	if match == nil {
		t.Fatalf("stylesheet has no %s rule", selector)
	}
	return match[1]
}

func cssLastBlock(t *testing.T, source, selector string) string {
	t.Helper()
	pattern := regexp.MustCompile(`(?m)(?:^|\n)[ \t]*` + regexp.QuoteMeta(selector) + `\s*\{([^}]*)\}`)
	matches := pattern.FindAllStringSubmatch(source, -1)
	if len(matches) == 0 {
		t.Fatalf("stylesheet has no %s rule", selector)
	}
	return matches[len(matches)-1][1]
}

// A narrow-screen rule must come after the component's base rule, or the
// desktop height, width, or margin overrides it and clips the mobile layout.
func TestMobileCascadeOverridesBaseRules(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	source := string(css)
	checks := []struct {
		selector string
		want     []string
	}{
		{".code-tabbar", []string{"height: auto", "flex-wrap: wrap"}},
		{".blame", []string{"min-width: 0"}},
		{".blame td.blame-meta", []string{"width: 9rem"}},
		{".credential-dialog", []string{"margin-top: 12px", "max-height: calc(100dvh - 24px)"}},
	}
	for _, check := range checks {
		body := cssLastBlock(t, source, check.selector)
		for _, want := range check.want {
			if !strings.Contains(body, want) {
				t.Errorf("last %s rule lacks %q: %s", check.selector, want, strings.TrimSpace(body))
			}
		}
	}
}

// Generic mobile table cards stack fields in one full-width column; only the
// tables with an explicit two-column layout place a value at the right edge.
func TestMobileCardsDefaultToSingleColumn(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	body := cssBlock(t, string(css), ".mobile-cards tr")
	if !strings.Contains(body, "grid-template-columns: minmax(0, 1fr)") {
		t.Errorf(".mobile-cards tr lacks single-column layout: %s", strings.TrimSpace(body))
	}
}

func TestMobileConfigTableWraps(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	source := string(css)
	checks := []struct {
		selector string
		want     []string
	}{
		{".config-table td:first-child", []string{"width: auto"}},
		{".config-table td:first-child code", []string{"white-space: normal", "overflow-wrap: anywhere"}},
		{".config-table td[data-label]", []string{"display: block"}},
	}
	for _, check := range checks {
		body := cssLastBlock(t, source, check.selector)
		for _, want := range check.want {
			if !strings.Contains(body, want) {
				t.Errorf("last %s rule lacks %q: %s", check.selector, want, strings.TrimSpace(body))
			}
		}
	}
}

// The changes list puts branch names in their own full-width rows on phones;
// side by side, an auto-sized branch cell collapses the other one.
func TestMobileChangeListStacksBranches(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	source := string(css)
	for _, selector := range []string{".change-list td:nth-child(3)", ".change-list td:nth-child(4)"} {
		body := cssBlock(t, source, selector)
		if !strings.Contains(body, "grid-column: 1 / -1") {
			t.Errorf("%s does not span the card width: %s", selector, strings.TrimSpace(body))
		}
	}
}

// Comment cards must stay inside the phone viewport and their image
// attachments must not shrink to the filename width.
func TestMobileCommentCards(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	source := string(css)
	checks := []struct {
		selector string
		want     []string
	}{
		{".thread", []string{"grid-template-columns: minmax(0, 1fr)"}},
		{".thread-side", []string{"min-width: 0"}},
		{".target-summary code", []string{"overflow-wrap: anywhere"}},
		{".attachments", []string{"display: grid", "grid-template-columns: minmax(0, 1fr)"}},
		{".attachment", []string{"width: 100%"}},
		{".attachment-image .attachment-link", []string{"width: 100%", "max-width: 100%"}},
		{".attachment-thumb", []string{"max-height: 12rem"}},
	}
	for _, check := range checks {
		body := cssLastBlock(t, source, check.selector)
		for _, want := range check.want {
			if !strings.Contains(body, want) {
				t.Errorf("last %s rule lacks %q: %s", check.selector, want, strings.TrimSpace(body))
			}
		}
	}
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
		"templates/run.html":             {`data-label="Percent"`},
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

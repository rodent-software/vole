package web

// HTMX compiles an hx-trigger filter, hx-on handler, or js: value with
// Function(), which the CSP forbids (script-src 'self'). A template that carries
// one makes the browser log an EvalError and leaves the trigger or value failing
// on the production instance, where tests rooted in the rendered HTML do not see
// a console. The conditions those filters used to express belong in app.js
// beside the request they guard.

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

var (
	htmxTrigger = regexp.MustCompile(`hx-trigger="([^"]*)"`)
	htmxEval    = regexp.MustCompile(`hx-(?:vals|headers)="(?:javascript:|js:)`)
)

func TestTemplatesCarryNoHTMXEval(t *testing.T) {
	t.Parallel()
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		body, err := fs.ReadFile(templateFS, name)
		if err != nil {
			t.Fatal(err)
		}
		source := string(body)
		for _, match := range htmxTrigger.FindAllStringSubmatch(source, -1) {
			if strings.Contains(match[1], "[") {
				t.Errorf("%s has an hx-trigger filter (%q), which HTMX evaluates with Function()", name, match[1])
			}
		}
		if strings.Contains(source, "hx-on:") || strings.Contains(source, "hx-on-") {
			t.Errorf("%s has an hx-on handler, which HTMX evaluates with Function()", name)
		}
		if htmxEval.MatchString(source) {
			t.Errorf("%s has a js: htmx value, which HTMX evaluates with Function()", name)
		}
	}
}

// A td or th that carries a class setting a non-table display stops being a
// table cell. The browser wraps it in an anonymous cell, so the real cell draws
// no border and the element's own border-bottom spans its text instead, which
// breaks the row separator around it (the Releases channels column did this
// with .label-row). A wrapper inside the cell keeps both: a td holding labels
// is written <td><div class="label-row">…</div></td>.

var (
	cssRule      = regexp.MustCompile(`(?s)([^{}]+)\{([^{}]*)\}`)
	cssDisplay   = regexp.MustCompile(`(?:^|[;\s])display:\s*([^;}]+)`)
	cssClass     = regexp.MustCompile(`\.[-\w]+`)
	cellClass    = regexp.MustCompile(`<(?:td|th)\s+class="([^"]*)"`)
	selectorPart = regexp.MustCompile(`[\s>+~]+`)
)

// nonTableCellClasses maps each class the stylesheet gives a display other than
// table-cell to that display. Only the subject of a selector counts, so
// `.label-row .label` does not implicate .label.
func nonTableCellClasses(t *testing.T) map[string]string {
	t.Helper()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	classes := map[string]string{}
	for _, rule := range cssRule.FindAllStringSubmatch(string(css), -1) {
		m := cssDisplay.FindStringSubmatch(rule[2])
		if m == nil {
			continue
		}
		display := strings.TrimSpace(m[1])
		if strings.HasPrefix(display, "table") {
			continue
		}
		for _, selector := range strings.Split(rule[1], ",") {
			parts := selectorPart.Split(strings.TrimSpace(selector), -1)
			subject := parts[len(parts)-1]
			for _, class := range cssClass.FindAllString(subject, -1) {
				classes[strings.TrimPrefix(class, ".")] = display
			}
		}
	}
	return classes
}

func TestTableCellsKeepTheirDisplay(t *testing.T) {
	t.Parallel()
	bad := nonTableCellClasses(t)
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		body, err := fs.ReadFile(templateFS, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, cell := range cellClass.FindAllStringSubmatch(string(body), -1) {
			for _, class := range strings.Fields(cell[1]) {
				if display, ok := bad[class]; ok {
					t.Errorf("%s: a td or th carries class %q (%s), which stops it being a table cell; wrap that element in a div inside the cell", name, class, display)
				}
			}
		}
	}
}

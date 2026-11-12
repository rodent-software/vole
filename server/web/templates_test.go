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

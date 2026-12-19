package web

// The stylesheet's design tokens are the customization surface and the type
// scale keeps the account page's text-size preference effective. These tests
// catch a misspelled var(), a dead token, or a literal font size that would
// bypass --font-scale.

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

var (
	cssTokenDefinition = regexp.MustCompile(`(--[a-z0-9-]+)\s*:`)
	cssTokenReference  = regexp.MustCompile(`var\(\s*(--[a-z0-9-]+)`)
	cssLiteralFontSize = regexp.MustCompile(`font-size:\s*(?:calc\()?\d`)
)

func TestStylesheetDesignTokens(t *testing.T) {
	t.Parallel()
	css, err := fs.ReadFile(staticFS, "static/vole.css")
	if err != nil {
		t.Fatal(err)
	}
	source := string(css)

	defined := map[string]bool{}
	for _, match := range cssTokenDefinition.FindAllStringSubmatch(source, -1) {
		defined[match[1]] = true
	}
	referenced := map[string]bool{}
	for _, match := range cssTokenReference.FindAllStringSubmatch(source, -1) {
		referenced[match[1]] = true
	}

	for name := range referenced {
		if !defined[name] {
			t.Errorf("vole.css uses undefined token %s", name)
		}
	}
	for name := range defined {
		if !referenced[name] {
			t.Errorf("vole.css defines unused token %s", name)
		}
	}

	for _, line := range strings.Split(source, "\n") {
		if cssLiteralFontSize.MatchString(line) {
			t.Errorf("vole.css has a literal font size; use a --text-* token so --font-scale applies: %s", strings.TrimSpace(line))
		}
	}
}

package web

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

func TestIconRendersInlineSVG(t *testing.T) {
	got := string(icon("plus"))
	if !strings.Contains(got, "<svg") || !strings.Contains(got, `aria-hidden="true"`) {
		t.Fatalf("icon(plus) = %q", got)
	}
	if icon("no-such-icon") != "" {
		t.Fatal("an unknown icon should render nothing")
	}
}

// TestTemplatesOnlyUseKnownIcons catches a typo at test time instead of
// discovering an empty glyph on a page.
func TestTemplatesOnlyUseKnownIcons(t *testing.T) {
	re := regexp.MustCompile(`\{\{icon "([^"]+)"\}\}`)
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		body, err := fs.ReadFile(templateFS, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(body), -1) {
			if _, ok := iconPaths[m[1]]; !ok {
				t.Fatalf("%s uses unknown icon %q", name, m[1])
			}
		}
	}
}

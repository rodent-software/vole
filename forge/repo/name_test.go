package repo

import (
	"strings"
	"testing"
)

// A repository owns the root of the URL space, so only the four names the forge
// must serve at the root are unavailable. A name the forge would otherwise use
// for a page ("admin", "u", "activity") is an ordinary repository.
func TestValidateNameReservesOnlyTheForgeRoot(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"demo", "admin", "u", "r", "activity", "login", "users", "vole-instance", "git"} {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v, want it accepted", name, err)
		}
	}
	for name, want := range map[string]string{
		"static":            "/static/",
		"robots.txt":        "/robots.txt",
		"sitemap.xml":       "/sitemap.xml",
		"sitemap-pages.xml": "/sitemap-pages.xml",
		"demo.git":          ".git",
		"Demo":              "lowercase",
		"-demo":             "lowercase letters",
		"a..b":              "invalid repo name",
	} {
		err := ValidateName(name)
		if err == nil {
			t.Errorf("ValidateName(%q) was accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateName(%q) = %q, want it to mention %q", name, err, want)
		}
	}
}

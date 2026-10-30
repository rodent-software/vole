package ci

import (
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzValidateArtifactPath drives the check on the glob a workflow uses to declare
// its artifacts. The pattern is matched against slash-separated paths relative to
// the job's checkout, so what has to hold is that an accepted pattern describes a
// place inside that checkout rather than above it.
func FuzzValidateArtifactPath(f *testing.F) {
	for _, seed := range []string{
		"dist/vole-linux-*",
		"dist/*.deb",
		"*",
		"**",
		"../outside",
		"a/../../b",
		"/absolute/*",
		"dist/",
		"",
		"[.][.]/x",
		"a\x00b",
		"dist/{a,b}",
		"a/..",
		"..",
		".",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, pattern string) {
		if err := ValidateArtifactPath(pattern); err != nil {
			return
		}
		if strings.HasPrefix(pattern, "/") || filepath.IsAbs(pattern) {
			t.Fatalf("ValidateArtifactPath(%q) accepted an absolute pattern", pattern)
		}
		for _, segment := range strings.Split(pattern, "/") {
			if segment == ".." {
				t.Fatalf("ValidateArtifactPath(%q) accepted a pattern that climbs", pattern)
			}
		}
		// The collector matches this against a path it derived from the walk, so an
		// accepted pattern has to be one path.Match can compile at all.
		if _, err := path.Match(pattern, "probe"); err != nil {
			t.Fatalf("ValidateArtifactPath(%q) accepted a pattern path.Match refuses: %v", pattern, err)
		}
	})
}

// FuzzValidatePagesPath is the same for a site directory, which is joined to the
// checkout to find the tree a site is published from. That one does reach a
// filesystem, so the climb is the whole point.
func FuzzValidatePagesPath(f *testing.F) {
	for _, seed := range []string{
		"site",
		"site/",
		"dist/site",
		".",
		"",
		"..",
		"../site",
		"site/../../etc",
		"/absolute",
		"site/*",
		"site?",
		"[a]",
		"si:te",
		"si\nte",
		"a\x00b",
		"....//x",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, dir string) {
		if err := ValidatePagesPath(dir); err != nil {
			return
		}
		if strings.HasPrefix(dir, "/") || filepath.IsAbs(dir) {
			t.Fatalf("ValidatePagesPath(%q) accepted an absolute directory", dir)
		}
		for _, segment := range strings.Split(dir, "/") {
			if segment == ".." {
				t.Fatalf("ValidatePagesPath(%q) accepted a directory that climbs", dir)
			}
		}
		if strings.ContainsAny(dir, "*?[\x00\r\n:") {
			t.Fatalf("ValidatePagesPath(%q) accepted a character it is supposed to refuse", dir)
		}
		// Stated the way the caller uses it: joined to the checkout, the result is
		// still inside the checkout.
		joined := filepath.Join("/checkout", dir)
		if joined != "/checkout" && !strings.HasPrefix(joined+string(filepath.Separator), "/checkout"+string(filepath.Separator)) {
			t.Fatalf("ValidatePagesPath(%q) accepted %q, which resolves to %q", dir, dir, joined)
		}
	})
}

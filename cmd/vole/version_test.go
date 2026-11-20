package main

import (
	"regexp"
	"testing"
)

// A release build stamps the version with -ldflags, and `vole version` must
// print it unchanged.
func TestBuildVersionStamped(t *testing.T) {
	previous := version
	version = "1.2.3"
	t.Cleanup(func() { version = previous })

	if got := buildVersion(); got != "1.2.3" {
		t.Fatalf("buildVersion() = %q, want %q", got, "1.2.3")
	}
}

// A build from the source tree has no stamped version and identifies itself
// instead, so an installed binary can be told from a released one.
func TestBuildVersionSourceBuild(t *testing.T) {
	previous := version
	version = ""
	t.Cleanup(func() { version = previous })

	// The revision and .dirty marker come from the build's VCS stamping, which
	// a checkout has and an exported tarball does not.
	pattern := regexp.MustCompile(`^` + regexp.QuoteMeta(sourceVersion) + `-devel(\+[0-9a-f]{1,12}(\.dirty)?)?$`)
	if got := buildVersion(); !pattern.MatchString(got) {
		t.Fatalf("buildVersion() = %q, want match for %s", got, pattern)
	}
}

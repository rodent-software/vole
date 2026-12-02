package main

import (
	"runtime/debug"
	"strings"
	"testing"
)

// A release build stamps the version with -ldflags, and `vole version` must
// print it. The v is stripped because the release workflow stamps the tag
// without it.
func TestBuildVersionStamped(t *testing.T) {
	previous := version
	t.Cleanup(func() { version = previous })

	for in, want := range map[string]string{
		"1.2.3":     "1.2.3",
		"v1.2.3":    "1.2.3",
		"0.1.0-rc5": "0.1.0-rc5",
	} {
		version = in
		if got := buildVersion(); got != want {
			t.Fatalf("buildVersion() with stamp %q = %q, want %q", in, got, want)
		}
	}
}

// An installation from a module proxy carries the module version in build info.
// It is the release tag, and it prints in the same form as a stamped build.
func TestVersionFromModule(t *testing.T) {
	got := versionFromBuildInfo(&debug.BuildInfo{Main: debug.Module{Version: "v0.1.0-rc5"}})
	if got != "0.1.0-rc5" {
		t.Fatalf("version = %q, want 0.1.0-rc5", got)
	}
}

// A source checkout reports the commit Go recorded, shortened and marked dirty
// when the tree is not clean. The pseudo-version Go also stamps into Main.Version
// must not win: it is neither the tag nor the commit.
func TestVersionFromCommit(t *testing.T) {
	revision := strings.Repeat("a", 40)
	got := versionFromBuildInfo(&debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.0-rc4.0.20261202222536-" + revision[:12] + "+dirty"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: revision},
			{Key: "vcs.modified", Value: "true"},
		},
	})
	if got != strings.Repeat("a", 12)+".dirty" {
		t.Fatalf("version = %q, want the short revision with .dirty", got)
	}
}

// Without a stamp, a module version, or VCS metadata (an exported tree built by
// hand), there is no release to claim.
func TestVersionWithoutMetadata(t *testing.T) {
	got := versionFromBuildInfo(&debug.BuildInfo{Main: debug.Module{Version: "(devel)"}})
	if got != "devel" {
		t.Fatalf("version = %q, want devel", got)
	}
}

// buildVersion itself must never print the old hardcoded source version. It
// either has a stamp, a module version, or a commit from the test binary.
func TestBuildVersionSourceBuildIsNotAVersionClaim(t *testing.T) {
	previous := version
	version = ""
	t.Cleanup(func() { version = previous })

	got := buildVersion()
	if got == "" || strings.Contains(got, "-devel+") || strings.Contains(got, ".0.20") {
		t.Fatalf("buildVersion() = %q, want a commit or devel", got)
	}
}

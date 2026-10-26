package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDefaultPathFindsThePerUserInstance is the flow `vole admin init --dir
// ~/.vole` promises: later commands find that config without --config.
func TestDefaultPathFindsThePerUserInstance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VOLE_CONFIG", "")
	t.Chdir(t.TempDir())

	if got := DefaultPath(); got != "vole.toml" {
		t.Fatalf("default path with no instance = %q, want vole.toml", got)
	}

	homeConfig := filepath.Join(home, ".vole", "vole.toml")
	if err := os.MkdirAll(filepath.Dir(homeConfig), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(homeConfig, []byte("data_dir = \"/tmp/vole-data\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DefaultPath(); got != homeConfig {
		t.Fatalf("default path = %q, want %q", got, homeConfig)
	}

	// A config in the working directory belongs to the checkout or instance the
	// operator is standing in, so it wins over the home instance.
	if err := os.WriteFile("vole.toml", []byte("data_dir = \"./data\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DefaultPath(); got != "vole.toml" {
		t.Fatalf("local config did not win: %q", got)
	}

	// An explicit environment choice wins over both.
	t.Setenv("VOLE_CONFIG", "/srv/vole/vole.toml")
	if got := DefaultPath(); got != "/srv/vole/vole.toml" {
		t.Fatalf("VOLE_CONFIG did not win: %q", got)
	}
}

// TestResolvePathKeepsExplicitChoice: an empty path means discover, but a named
// path must never be silently replaced.
func TestResolvePathKeepsExplicitChoice(t *testing.T) {
	t.Setenv("VOLE_CONFIG", "/from/env.toml")
	if got := ResolvePath("/explicit/vole.toml"); got != "/explicit/vole.toml" {
		t.Fatalf("ResolvePath explicit = %q", got)
	}
	if got := ResolvePath(""); got != "/from/env.toml" {
		t.Fatalf("ResolvePath empty = %q", got)
	}
}

// A mistyped TOML tag does not fail anything: the key is simply ignored and the
// default applies, which is invisible until somebody's cap does nothing. So the one
// setting whose absence is a *silent* policy change is pinned here.
func TestMaxJobsPerRepoLoads(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "vole.toml")
	if err := os.WriteFile(path, []byte("max_jobs_per_repo = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxJobsPerRepo != 3 {
		t.Fatalf("MaxJobsPerRepo = %d, want 3", c.MaxJobsPerRepo)
	}

	// Absent means no bound, which is the behaviour before the key existed.
	unset, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if unset.MaxJobsPerRepo != 0 {
		t.Fatalf("default = %d, want 0 (no cap)", unset.MaxJobsPerRepo)
	}
}

// Automatic HTTPS is opted into by naming an address; the rest of the settings
// only matter once that switch is on, so pin their TOML names as a group.
func TestACMESettingsLoad(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "vole.toml")
	body := `https_addr = ":443"
acme_email = "admin@example.com"
acme_domains = ["forge.example.com", "git.example.com"]
acme_cache_dir = "/var/lib/vole/acme"
acme_directory_url = "https://acme-staging-v02.api.letsencrypt.org/directory"
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPSAddr != ":443" {
		t.Fatalf("HTTPSAddr = %q", c.HTTPSAddr)
	}
	if c.ACMEEmail != "admin@example.com" {
		t.Fatalf("ACMEEmail = %q", c.ACMEEmail)
	}
	if got := len(c.ACMEDomains); got != 2 || c.ACMEDomains[0] != "forge.example.com" {
		t.Fatalf("ACMEDomains = %v", c.ACMEDomains)
	}
	if got := c.ACMECachePath(); got != "/var/lib/vole/acme" {
		t.Fatalf("ACMECachePath = %q", got)
	}
	if c.ACMEDirectoryURL != "https://acme-staging-v02.api.letsencrypt.org/directory" {
		t.Fatalf("ACMEDirectoryURL = %q", c.ACMEDirectoryURL)
	}
}

// Load records whether it actually read a file, so the status page can tell an
// operator whether the effective values came from disk or the built-in defaults.
func TestLoadRecordsTheSource(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "vole.toml")
	if err := os.WriteFile(path, []byte("data_dir = \"/srv/vole\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Loaded || c.Path != path {
		t.Fatalf("loaded config = %+v, want Loaded with path %q", c, path)
	}

	missing, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if missing.Loaded {
		t.Fatal("a missing config file was reported as loaded")
	}
}

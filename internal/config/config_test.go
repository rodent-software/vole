package config

import (
	"os"
	"path/filepath"
	"testing"
)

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

package gitx

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestEnvironmentIsNotInherited guards the bug that made a hook read the wrong
// repository: pre-receive runs with GIT_OBJECT_DIRECTORY and friends pointing at
// the pushed repository's quarantine, and a hook that shells out to git for a
// different repository must not inherit them.
func TestEnvironmentIsNotInherited(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("init: %v: %s", err, out)
	}
	g := Open(dir)
	if _, err := CommitFiles(g, "refs/heads/main", func(files map[string][]byte) error {
		files["a.txt"] = []byte("hi\n")
		return nil
	}, "init", "test"); err != nil {
		t.Fatal(err)
	}

	// Point the inherited variables somewhere useless, as receive-pack would.
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(t.TempDir(), "no-objects-here"))
	t.Setenv("GIT_QUARANTINE_PATH", filepath.Join(t.TempDir(), "no-quarantine-here"))
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "some-other.git"))

	sha, err := g.RevParse("refs/heads/main")
	if err != nil || sha == "" {
		t.Fatalf("RevParse = %q, %v", sha, err)
	}
	files, err := g.FlatTree(sha)
	if err != nil {
		t.Fatalf("FlatTree: %v", err)
	}
	if got := string(files["a.txt"]); got != "hi\n" {
		t.Fatalf("a.txt = %q; the inherited environment redirected git elsewhere", got)
	}
}

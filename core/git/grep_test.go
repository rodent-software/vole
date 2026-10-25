package git

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrepFindsFixedStrings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("init: %v: %s", err, out)
	}
	g := Open(dir)
	if _, err := CommitFiles(g, "refs/heads/main", func(files map[string][]byte) error {
		files["main.go"] = []byte("package main\n// HelloNeedle lives here\n")
		files["README.md"] = []byte("nothing\n")
		return nil
	}, "init", "test"); err != nil {
		t.Fatal(err)
	}
	sha, err := g.RevParse("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	out, cut, err := g.Grep(sha, "needle", 4096)
	if err != nil {
		t.Fatal(err)
	}
	if cut {
		t.Fatal("small result was truncated")
	}
	if !strings.Contains(string(out), "main.go:2:") || !strings.Contains(string(out), "HelloNeedle") {
		t.Fatalf("grep output = %q", out)
	}
}

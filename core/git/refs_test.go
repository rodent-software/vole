package git

// RefCommit exists to make the index's once-per-page check cheap, so its two
// answers matter equally: a loose ref must not start a process, and a ref the
// fast path cannot read must still get git's answer.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefCommitReadsALooseRefWithoutRunningGit(t *testing.T) {
	dir := tagRepo(t)
	r := open(t, dir)
	trace := filepath.Join(t.TempDir(), "git.trace")
	t.Setenv("GIT_TRACE", trace)

	sha, err := r.RefCommit("refs/heads/main")
	if err != nil || sha == "" {
		t.Fatalf("RefCommit(loose) = %q, %v", sha, err)
	}
	if data, err := os.ReadFile(trace); err == nil && strings.Contains(string(data), "rev-parse") {
		t.Fatalf("a loose ref started git:\n%s", data)
	}

	// After packing, the loose file is gone; the fallback must still answer the
	// same commit, and this time it does run git.
	cmd := exec.Command("git", "-C", dir, "pack-refs", "--all")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pack-refs: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git", "refs", "heads", "main")); !os.IsNotExist(err) {
		t.Fatalf("pack-refs left the loose ref behind: %v", err)
	}
	packed, err := r.RefCommit("refs/heads/main")
	if err != nil || packed != sha {
		t.Fatalf("RefCommit(packed) = %q, %v; want %q", packed, err, sha)
	}
	data, err := os.ReadFile(trace)
	if err != nil || !strings.Contains(string(data), "rev-parse") {
		t.Fatalf("a packed ref did not fall back to git: %v\n%s", err, data)
	}
}

func TestRefCommitFallsBackForARevisionItDoesNotRead(t *testing.T) {
	r := open(t, tagRepo(t))
	head, err := r.RefCommit("refs/heads/main")
	if err != nil || head == "" {
		t.Fatal(err)
	}
	// A branch that does not exist resolves to "", exactly like RevParse.
	if sha, err := r.RefCommit("refs/heads/nope"); err != nil || sha != "" {
		t.Fatalf("missing ref = %q, %v", sha, err)
	}
	// A revision that is not a branch name is git's business, not the file's.
	if sha, err := r.RefCommit("main"); err != nil || sha != head {
		t.Fatalf("RefCommit(main) = %q, %v; want %q", sha, err, head)
	}
}

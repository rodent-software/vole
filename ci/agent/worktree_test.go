package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// prepareWorktree has two jobs that must not be confused: keep a trusted cache for
// the runner's release push, and give the workflow a disposable tree with its own
// .git. The test plays the SSH transport with a script so the whole path runs
// without a server, including a commit that is not reachable from any branch.
func TestPrepareWorktreeSeparatesTrustedCacheFromJobTree(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	remote := filepath.Join(tmp, "demo.git")
	cache := filepath.Join(tmp, "cache")

	mustGit(t, "", "init", "-q", src)
	mustGit(t, src, "config", "user.email", "a@example.com")
	mustGit(t, src, "config", "user.name", "a")
	if err := os.WriteFile(filepath.Join(src, "file"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, src, "add", "file")
	mustGit(t, src, "commit", "-qm", "one")
	mustGit(t, "", "clone", "-q", "--bare", src, remote)

	// A second commit reaches the remote's object store but no ref. Fetching it by
	// id is what the fallback in prepareWorktree has to handle.
	if err := os.WriteFile(filepath.Join(src, "file"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, src, "commit", "-qam", "two")
	mustGit(t, src, "push", "-q", remote, "HEAD:refs/heads/tmp")
	sha := strings.TrimSpace(mustGit(t, src, "rev-parse", "HEAD"))
	mustGit(t, remote, "update-ref", "-d", "refs/heads/tmp")
	mustGit(t, remote, "config", "uploadpack.allowAnySHA1InWant", "true")

	// Git talks to our script instead of ssh. The script serves the bare repository
	// for the upload-pack request and fails the protocol probe so Git falls back to
	// the ordinary transport.
	ssh := filepath.Join(tmp, "ssh")
	calls := filepath.Join(tmp, "ssh-calls")
	script := "#!/bin/sh\n" +
		"echo \"$*\" >> \"$VOLE_TEST_SSH_LOG\"\n" +
		"for a in \"$@\"; do\n" +
		"  case \"$a\" in\n" +
		"    *git-upload-pack*) exec git-upload-pack \"$VOLE_TEST_REPO\" ;;\n" +
		"  esac\n" +
		"done\n" +
		"exit 1\n"
	if err := os.WriteFile(ssh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", ssh)
	t.Setenv("GIT_SSH_VARIANT", "ssh")
	t.Setenv("VOLE_TEST_REPO", remote)
	t.Setenv("VOLE_TEST_SSH_LOG", calls)

	co, err := prepareWorktree("ssh://git@example.invalid", cache, "demo", sha, "run1", 1)
	if err != nil {
		t.Fatalf("prepareWorktree: %v", err)
	}
	defer co.cleanup()

	got := strings.TrimSpace(mustGit(t, co.Work, "rev-parse", "HEAD"))
	if got != sha {
		t.Fatalf("job tree is at %s, want %s", got, sha)
	}
	if _, err := os.Stat(filepath.Join(co.Work, ".git")); err != nil {
		t.Fatalf("the job tree has no .git: %v", err)
	}

	// The job may edit its own Git directory. That must not reach the cache the
	// runner later uses to push the record.
	hook := filepath.Join(co.Work, ".git", "hooks", "pre-push")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cacheHook := filepath.Join(cache, "demo", ".git", "hooks", "pre-push")
	if _, err := os.Stat(cacheHook); !os.IsNotExist(err) {
		t.Fatalf("a job hook reached the trusted cache: %v", err)
	}

	// The temporary ref used to carry an unreachable commit must be gone too.
	out := mustGit(t, filepath.Join(cache, "demo"), "for-each-ref", "--format=%(refname)",
		"refs/vole/jobs")
	if strings.TrimSpace(out) != "" {
		t.Fatalf("temporary job refs were left in the cache:\n%s", out)
	}

	// Nothing reads the cache's working tree, so the first clone does not write one:
	// that disk is spent on the job tree instead.
	if _, err := os.Stat(filepath.Join(cache, "demo", "file")); !os.IsNotExist(err) {
		t.Fatalf("the trusted cache has a working tree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cache, "demo", lastUsedStamp)); err != nil {
		t.Fatalf("the cache does not record that a job used it: %v", err)
	}

	// A revision the cache already holds costs one fetch for the branches, and no
	// download of history: that is what keeping the clone is for, and the branch
	// fetch is what keeps the job's origin/* refs honest.
	sentinel := filepath.Join(cache, "demo", ".vole-test-sentinel")
	if err := os.WriteFile(sentinel, []byte("kept\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := sshCalls(t, calls)
	again, err := prepareWorktree("ssh://git@example.invalid", cache, "demo", sha, "run2", 1)
	if err != nil {
		t.Fatalf("prepareWorktree for a cached revision: %v", err)
	}
	defer again.cleanup()
	if got := sshCalls(t, calls); got != before+1 {
		t.Fatalf("a cached revision made %d SSH call(s), want one branch fetch", got-before)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("the cache was rebuilt instead of reused: %v", err)
	}
	if got := strings.TrimSpace(mustGit(t, again.Work, "rev-parse", "HEAD")); got != sha {
		t.Fatalf("the second job tree is at %s, want %s", got, sha)
	}

	// The cache outlives --remote. A runner told to use a different instance must
	// follow it, or the checkout keeps fetching from an address that may not exist
	// any more — which is what happened when the forge moved behind sshd.
	moved, err := prepareWorktree("ssh://git@elsewhere.invalid", cache, "demo", sha, "run3", 1)
	if err != nil {
		t.Fatalf("prepareWorktree after changing the remote: %v", err)
	}
	defer moved.cleanup()
	if got, want := strings.TrimSpace(mustGit(t, filepath.Join(cache, "demo"), "remote", "get-url", "origin")),
		"ssh://git@elsewhere.invalid/demo.git"; got != want {
		t.Fatalf("the cache still points at %s, want %s", got, want)
	}
}

func sshCalls(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

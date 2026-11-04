package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The saved checkout exists to save a download, so its budget must not throw one
// away while another job could still be using it, and must throw one away when the
// disk is the thing at risk.
func writeSavedCheckout(t *testing.T, cache, repo string, size int, used time.Time) string {
	t.Helper()
	dir := filepath.Join(cache, repo)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "pack"), make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{cacheMarker, lastUsedStamp, repackStamp} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stamp := filepath.Join(dir, lastUsedStamp)
	if err := os.Chtimes(stamp, used, used); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMaintainTrustedCachesDeletesTheLeastRecentlyUsedCheckout(t *testing.T) {
	cache := t.TempDir()
	now := time.Now()
	old := writeSavedCheckout(t, cache, "old", 1000, now.Add(-30*24*time.Hour))
	fresh := writeSavedCheckout(t, cache, "fresh", 1000, now)

	maintainTrustedCaches(cache, 1500, "")

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the least recently used checkout survived: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("the checkout a job just used was deleted: %v", err)
	}
}

// The repository the next job will build from is never the one deleted, even when
// it is the oldest: deleting it would turn a cache hit into a download for the very
// job that asked.
func TestMaintainTrustedCachesKeepsTheActiveCheckout(t *testing.T) {
	cache := t.TempDir()
	now := time.Now()
	active := writeSavedCheckout(t, cache, "active", 1000, now.Add(-30*24*time.Hour))
	other := writeSavedCheckout(t, cache, "other", 1000, now)

	maintainTrustedCaches(cache, 1500, "active")

	if _, err := os.Stat(active); err != nil {
		t.Fatalf("the active repository's checkout was deleted: %v", err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("the cache is over its cap and nothing else was deleted: %v", err)
	}
}

// A checkout another process holds the lock on is in use, so its deletion is not
// this process's to make.
func TestDeleteSavedCheckoutDeclinesWhileAnotherProcessHoldsIt(t *testing.T) {
	cache := t.TempDir()
	dir := writeSavedCheckout(t, cache, "shared", 100, time.Now())

	unlock, err := lockCache(cache, "shared")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := deleteSavedCheckout(cache, "shared"); ok {
		t.Fatal("a checkout held by another process was deleted")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the checkout is gone although the lock was held: %v", err)
	}
	unlock()

	if freed, ok := deleteSavedCheckout(cache, "shared"); !ok || freed == 0 {
		t.Fatalf("delete after the lock was released = %d, %v; want freed bytes", freed, ok)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the checkout survived a delete: %v", err)
	}
}

// A repack is what keeps a long-lived runner from deleting a checkout it could
// have kept: history no branch or tag reaches any more, and the temporary refs a
// killed runner left behind, must go, while the tips stay so the next job is a
// delta fetch.
func TestRepackSavedCheckoutDropsUnreachableHistory(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	remote := filepath.Join(tmp, "demo.git")
	cache := filepath.Join(tmp, "cache")
	cacheDir := filepath.Join(cache, "demo")

	mustGit(t, "", "init", "-q", src)
	mustGit(t, src, "config", "user.email", "a@example.com")
	mustGit(t, src, "config", "user.name", "a")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("file", "one\n")
	mustGit(t, src, "add", "file")
	mustGit(t, src, "commit", "-qm", "one")
	mustGit(t, "", "clone", "-q", "--bare", src, remote)
	tip := strings.TrimSpace(mustGit(t, src, "rev-parse", "HEAD"))

	// A commit that only a branch carried, then lost: its only remaining claim is
	// the remote-tracking reflog, which is what a force-push leaves behind.
	write("file", "two\n")
	mustGit(t, src, "commit", "-qam", "two")
	gone := strings.TrimSpace(mustGit(t, src, "rev-parse", "HEAD"))
	mustGit(t, src, "push", "-q", remote, "HEAD:refs/heads/lost")
	mustGit(t, "", "clone", "-q", remote, cacheDir)
	mustGit(t, src, "push", "-q", remote, ":refs/heads/lost")
	mustGit(t, cacheDir, "fetch", "-q", "--prune", "origin")

	// A commit that only a temporary job ref carries, as a killed runner leaves it.
	write("file", "three\n")
	mustGit(t, src, "commit", "-qam", "three")
	stale := strings.TrimSpace(mustGit(t, src, "rev-parse", "HEAD"))
	mustGit(t, src, "push", "-q", remote, "HEAD:refs/heads/stale")
	mustGit(t, cacheDir, "fetch", "-q", "origin", "refs/heads/stale:refs/remotes/origin/stale")
	mustGit(t, src, "push", "-q", remote, ":refs/heads/stale")
	mustGit(t, cacheDir, "update-ref", "-d", "refs/remotes/origin/stale")
	mustGit(t, cacheDir, "update-ref", "refs/vole/jobs/stale-1", stale)
	if err := os.WriteFile(filepath.Join(cacheDir, cacheMarker), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, sha := range []string{tip, gone, stale} {
		if !hasCommit(cacheDir, sha) {
			t.Fatalf("setup: the cache does not hold %s", sha)
		}
	}

	if _, err := repackSavedCheckout(cache, "demo"); err != nil {
		t.Fatalf("repackSavedCheckout: %v", err)
	}

	if !hasCommit(cacheDir, tip) {
		t.Fatal("the repack dropped a commit a branch still reaches")
	}
	for name, sha := range map[string]string{"a branch that was deleted": gone, "a leftover job ref": stale} {
		if hasCommit(cacheDir, sha) {
			t.Fatalf("the repack kept a commit only %s carried", name)
		}
	}
	if refs := strings.TrimSpace(mustGit(t, cacheDir, "for-each-ref", "--format=%(refname)", "refs/vole/jobs")); refs != "" {
		t.Fatalf("leftover job refs survived the repack:\n%s", refs)
	}
}

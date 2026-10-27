package agent

import (
	"path/filepath"
	"strings"
	"testing"
)

// A cache is shared mutable state, so which namespace a job gets is a policy
// decision: one repository never sees another's, and an untrusted contributor
// branch never sees what a protected branch builds into.
func TestCacheNamespacesByRepoAndTrust(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := &runnerSession{cacheRoot: root}

	mounts := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/main", Image: "alpine:3.22"})
	if len(mounts) != 1 || mounts[0].Path != "/cache" {
		t.Fatalf("mounts = %+v, want one at /cache", mounts)
	}
	if !strings.HasPrefix(mounts[0].Host, root+string(filepath.Separator)) {
		t.Fatalf("cache %q is not under the runner's cache root", mounts[0].Host)
	}
	if !strings.Contains(mounts[0].Host, "demo") {
		t.Fatalf("cache %q is not namespaced by repository", mounts[0].Host)
	}

	contribMounts := s.cacheFor(&runnerJob{
		Repo: "demo", Ref: "refs/heads/contrib/alice/patch", Image: "alpine:3.22",
	})
	if contribMounts[0].Host == mounts[0].Host {
		t.Fatalf("a contributor branch shares the protected branch's cache: %s", mounts[0].Host)
	}

	otherMounts := s.cacheFor(&runnerJob{Repo: "other", Ref: "refs/heads/main", Image: "alpine:3.22"})
	if otherMounts[0].Host == mounts[0].Host {
		t.Fatal("two repositories share a cache namespace")
	}
}

func TestCacheCanBeTurnedOff(t *testing.T) {
	t.Parallel()
	s := &runnerSession{}
	if mounts := s.cacheFor(&runnerJob{Repo: "demo"}); mounts != nil {
		t.Fatalf("a disabled cache produced %v", mounts)
	}
}

// Two contributors get two caches. One contributor's untrusted branch must not be
// able to seed the cache another contributor's branch builds from, or the second
// branch inherits whatever the first one wrote.
func TestContributorCachesAreSeparatedByAccount(t *testing.T) {
	t.Parallel()
	s := &runnerSession{cacheRoot: t.TempDir()}
	alice := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/contrib/alice/one", Image: "alpine:3.22"})
	bob := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/contrib/bob/one", Image: "alpine:3.22"})
	if alice[0].Host == bob[0].Host {
		t.Fatalf("two contributors share a cache: %s", alice[0].Host)
	}
	// The same contributor's second branch reuses their cache, which is the point of
	// namespacing by account rather than by branch.
	again := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/contrib/alice/two", Image: "alpine:3.22"})
	if again[0].Host != alice[0].Host {
		t.Fatalf("one contributor's branches got different caches: %s vs %s", alice[0].Host, again[0].Host)
	}
}

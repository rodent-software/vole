package agent

import (
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	jobcache "rodent.software/vole/ci/cache"
)

// A cache is shared mutable state, so which namespace a job gets is a policy
// decision: one repository never sees another's, and an untrusted contributor
// branch never sees what a protected branch builds into.
func TestCacheNamespacesByRepoAndTrust(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := &runnerSession{cacheRoot: root, cacheReuse: true}

	mounts, release := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/main", Image: "alpine:3.22"})
	defer release()
	if len(mounts) != 1 || mounts[0].Path != "/cache" {
		t.Fatalf("mounts = %+v, want one at /cache", mounts)
	}
	if !strings.HasPrefix(mounts[0].Host, root+string(filepath.Separator)) {
		t.Fatalf("cache %q is not under the runner's cache root", mounts[0].Host)
	}
	if !strings.Contains(mounts[0].Host, "demo") {
		t.Fatalf("cache %q is not namespaced by repository", mounts[0].Host)
	}

	contribMounts, releaseContrib := s.cacheFor(&runnerJob{
		Repo: "demo", Ref: "refs/heads/contrib/alice/patch", Image: "alpine:3.22",
	})
	defer releaseContrib()
	if contribMounts[0].Host == mounts[0].Host {
		t.Fatalf("a contributor branch shares the protected branch's cache: %s", mounts[0].Host)
	}

	otherMounts, releaseOther := s.cacheFor(&runnerJob{Repo: "other", Ref: "refs/heads/main", Image: "alpine:3.22"})
	defer releaseOther()
	if otherMounts[0].Host == mounts[0].Host {
		t.Fatal("two repositories share a cache namespace")
	}
}

func TestCacheCanBeTurnedOff(t *testing.T) {
	t.Parallel()
	s := &runnerSession{}
	mounts, release := s.cacheFor(&runnerJob{Repo: "demo"})
	defer release()
	if mounts != nil {
		t.Fatalf("a disabled cache produced %v", mounts)
	}
}

// Two contributors get two caches. One contributor's untrusted branch must not be
// able to seed the cache another contributor's branch builds from, or the second
// branch inherits whatever the first one wrote.
func TestContributorCachesAreSeparatedByAccount(t *testing.T) {
	t.Parallel()
	s := &runnerSession{cacheRoot: t.TempDir(), cacheReuse: true}
	alice, releaseAlice := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/contrib/alice/one", Image: "alpine:3.22"})
	defer releaseAlice()
	bob, releaseBob := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/contrib/bob/one", Image: "alpine:3.22"})
	defer releaseBob()
	if alice[0].Host == bob[0].Host {
		t.Fatalf("two contributors share a cache: %s", alice[0].Host)
	}
	// The same contributor's second branch reuses their cache, which is the point of
	// namespacing by account rather than by branch.
	again, releaseAgain := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/contrib/alice/two", Image: "alpine:3.22"})
	defer releaseAgain()
	if again[0].Host != alice[0].Host {
		t.Fatalf("one contributor's branches got different caches: %s vs %s", alice[0].Host, again[0].Host)
	}
}

// A job holds its namespace, so eviction has to skip it: the trimmer runs on the
// runner's own beat and may pass a mounted namespace in the middle of a build.
func TestAReusedCacheIsHeldAgainstEviction(t *testing.T) {
	t.Parallel()
	s := &runnerSession{cacheRoot: t.TempDir(), cacheReuse: true}
	mounts, release := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/main", Image: "alpine:3.22"})
	defer release()
	if _, held := jobcache.TryLockExclusive(s.cacheRoot, mounts[0].Host); held {
		t.Fatal("eviction could take a namespace a job has mounted")
	}
}

// Two jobs of the same repository share their namespace: they are meant to run at
// once, and the tools inside them provide their own locking. Taking the second
// shared lock returning at all is the assertion.
func TestTwoJobsMayShareOneNamespace(t *testing.T) {
	t.Parallel()
	s := &runnerSession{cacheRoot: t.TempDir(), cacheReuse: true}
	job := &runnerJob{Repo: "demo", Ref: "refs/heads/main", Image: "alpine:3.22"}
	first, releaseFirst := s.cacheFor(job)
	defer releaseFirst()
	second, releaseSecond := s.cacheFor(job)
	defer releaseSecond()
	if first[0].Host != second[0].Host {
		t.Fatalf("one repository got two caches: %s vs %s", first[0].Host, second[0].Host)
	}
}

// --no-cache empties the namespace when the job ends, so it must not run while
// anybody else is inside it.
func TestNoCacheHoldsTheNamespaceExclusively(t *testing.T) {
	t.Parallel()
	s := &runnerSession{cacheRoot: t.TempDir(), cacheReuse: false}
	mounts, release := s.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/main", Image: "alpine:3.22"})
	defer release()
	other, held := jobcache.TryLockExclusive(s.cacheRoot, mounts[0].Host)
	if held {
		other()
		t.Fatal("a --no-cache job did not hold its namespace exclusively")
	}
}

func TestCacheMountPathFollowsGuest(t *testing.T) {
	t.Parallel()
	s := &runnerSession{cacheRoot: t.TempDir(), cacheReuse: true}
	mounts, release := s.cacheFor(&runnerJob{
		Repo: "demo", Ref: "refs/heads/main", Image: "win",
		Platform: ci.PlatformWindows, Architecture: ci.ArchAMD64,
	})
	defer release()
	if len(mounts) != 1 || mounts[0].Path != `C:\cache` {
		t.Fatalf("mounts = %+v, want one at C:\\cache", mounts)
	}
}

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

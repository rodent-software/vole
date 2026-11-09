package web

import (
	"fmt"
	"html/template"
	"strings"
	"testing"
)

// TestCommitCacheRemembersAndEvicts covers the bound that keeps a repository
// page's history summaries from growing without limit as people browse older
// commits.
func TestCommitCacheRemembersAndEvicts(t *testing.T) {
	var c commitCache[int]
	if _, ok := c.get("missing"); ok {
		t.Fatal("empty cache returned a value")
	}
	c.put("a", 1)
	if v, ok := c.get("a"); !ok || v != 1 {
		t.Fatalf("get(a) = %d, %t; want 1, true", v, ok)
	}
	// A repeated put is not a new entry, so it cannot evict a real one.
	c.put("a", 2)
	if v, _ := c.get("a"); v != 1 {
		t.Fatalf("re-put changed the value to %d", v)
	}

	for i := 0; i < commitCacheEntries; i++ {
		c.put(fmt.Sprintf("k%d", i), i)
	}
	if _, ok := c.get("a"); ok {
		t.Fatal("the oldest entry survived a full cache")
	}
	if got := len(c.order); got != commitCacheEntries {
		t.Fatalf("order holds %d keys, want %d", got, commitCacheEntries)
	}
	if v, ok := c.get(fmt.Sprintf("k%d", commitCacheEntries-1)); !ok || v != commitCacheEntries-1 {
		t.Fatalf("newest entry missing: %d, %t", v, ok)
	}
}

// TestCommitKeySeparatesRepositories pins the key: two repositories can hold
// the same commit id, and one's summary must not answer for the other's.
func TestCommitKeySeparatesRepositories(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	if commitKey("/-/repos/a.git", sha) == commitKey("/-/repos/b.git", sha) {
		t.Fatal("the same commit id in two repositories shares a key")
	}
}

func TestReadmeCacheEvictsOldEntries(t *testing.T) {
	t.Parallel()
	var c readmeCache
	// One large entry first, then enough small ones to exceed the byte budget.
	big := readmeAnswer{html: template.HTML(strings.Repeat("x", readmeCacheBytes/2)), name: "README.md"}
	c.put("big", big)
	for i := 0; i < 8 && c.bytes <= readmeCacheBytes; i++ {
		c.put(fmt.Sprintf("small-%d", i), readmeAnswer{html: template.HTML(strings.Repeat("y", 1<<20)), name: "README.md"})
	}
	if _, ok := c.get("big"); ok {
		t.Fatal("the oldest entry survived a byte-budget eviction")
	}
	if c.bytes > readmeCacheBytes {
		t.Fatalf("cache holds %d bytes, budget is %d", c.bytes, readmeCacheBytes)
	}
	if _, ok := c.get("small-7"); !ok && len(c.order) < readmeCacheEntries {
		// The last inserted entry must survive unless the entry-count limit evicted it.
		t.Fatal("the newest entry was evicted")
	}
}

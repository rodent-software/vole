package pages

// The blob cache is required, not a nicety: cold git reads are ~1.2 ms p50,
// and the same reads served from memory are 0.075 ms — the difference between a
// docs site that feels like a file server and one that feels like a database.

import (
	"container/list"
	"strings"
	"sync"
)

type cacheEntry struct {
	key     string
	commit  string
	sha     string
	ctype   string
	body    []byte
	modUnix int64
}

type lruCache struct {
	mu    sync.Mutex
	max   int64
	used  int64
	ll    *list.List // front = most recently used
	items map[string]*list.Element
	// maxEntry keeps one large file from evicting the whole site. Bodies bigger
	// than this are served from git every time.
	maxEntry int64
	// lookups caches path resolution: (commit, path) → tree entry. Without it a
	// warm request still walks the commit and its trees on every hit, which is
	// most of the cold cost the cache exists to remove.
	lookups map[string]treeEntry
}

func newLRU(max int64) *lruCache {
	if max <= 0 {
		max = 32 << 20
	}
	return &lruCache{
		max:      max,
		maxEntry: min(max/8, 1<<20),
		ll:       list.New(),
		items:    map[string]*list.Element{},
		lookups:  map[string]treeEntry{},
	}
}

// lookupGet returns a cached resolution.
func (c *lruCache) lookup(key string) (treeEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.lookups[key]
	return e, ok
}

func (c *lruCache) setLookup(key string, e treeEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Path resolutions are tiny; a plain cap keeps the map from growing with
	// history. Clearing is cheap and only costs a walk on the next request.
	if len(c.lookups) > 8192 {
		c.lookups = map[string]treeEntry{}
	}
	c.lookups[key] = e
}

func (c *lruCache) get(key string) (*cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.ll.MoveToFront(el)
	entry, ok := el.Value.(*cacheEntry)
	if !ok {
		c.ll.Remove(el)
		delete(c.items, key)
		return nil, false
	}
	return entry, true
}

func (c *lruCache) put(e *cacheEntry) {
	size := int64(len(e.body))
	if size > c.maxEntry || size > c.max {
		return // not cacheable; served straight from git
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.items[e.key]; ok {
		if oldEntry, ok := old.Value.(*cacheEntry); ok {
			c.used -= int64(len(oldEntry.body))
		}
		c.ll.Remove(old)
		delete(c.items, e.key)
	}
	el := c.ll.PushFront(e)
	c.items[e.key] = el
	c.used += size
	for c.used > c.max {
		back := c.ll.Back()
		if back == nil {
			break
		}
		victim, ok := back.Value.(*cacheEntry)
		c.ll.Remove(back)
		if !ok {
			continue
		}
		delete(c.items, victim.key)
		c.used -= int64(len(victim.body))
	}
}

// dropCommit forgets every path of one commit. A push moves the ref, so the old
// commit's pages are unreachable and their memory may as well be freed now
// rather than when the LRU happens to reach them.
func (c *lruCache) dropCommit(commit string) {
	if commit == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, el := range c.items {
		e, ok := el.Value.(*cacheEntry)
		if !ok || e.commit != commit {
			continue
		}
		c.ll.Remove(el)
		delete(c.items, key)
		c.used -= int64(len(e.body))
	}
	for key := range c.lookups {
		if strings.HasPrefix(key, commit+"\x00") {
			delete(c.lookups, key)
		}
	}
}

func (c *lruCache) stats() (entries int, bytes int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items), c.used
}

func min(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

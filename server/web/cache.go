package web

// Answers that cannot change while a commit id stays the same.
//
// The overview summarises a repository by walking its history: how many commits
// it has, who wrote them, and what it is made of. Those are properties of the
// commit graph, and a commit is content-addressed — its ancestors are part of
// its identity — so remembering them by commit id is not a stale-data risk. It
// is a cheaper second read of the same bytes, which matters because a
// repository page is read far more often than its history is written.
//
// The cache belongs to the process, not to an account or a request: the values
// depend on nothing about the viewer. It is bounded and evicts oldest-first, so
// a thousand branches cannot turn it into a leak.

import (
	"html/template"
	"sync"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/internal/lang"
)

// commitCacheEntries is how many commits one cache remembers. A repository page
// is usually read at its tip, so a few hundred covers an instance's active
// repositories; past that the oldest entry is evicted, which only costs the
// next reader one git call.
const commitCacheEntries = 256

type commitCache[T any] struct {
	mu      sync.Mutex
	entries map[string]T
	order   []string
}

func (c *commitCache[T]) get(key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.entries[key]
	return v, ok
}

func (c *commitCache[T]) put(key string, v T) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]T, commitCacheEntries)
	}
	if _, ok := c.entries[key]; ok {
		return
	}
	c.entries[key] = v
	c.order = append(c.order, key)
	if len(c.order) > commitCacheEntries {
		delete(c.entries, c.order[0])
		c.order = c.order[1:]
	}
}

// commitKey names a value by repository and commit. The directory separates two
// repositories' identical commits, which is cheap and enough: an id is unique
// per repository, and the same content in two repositories should not share a
// slot by accident.
func commitKey(gitDir, commit string) string { return gitDir + "\x00" + commit }

// countCommits returns how many commits rev is made of. On a large repository
// this walks the whole history, which is the expensive part of the code page
// header, so it is worth remembering by commit.
func (w *Web) countCommits(g *git.Repo, rev string) (int, error) {
	if rev == "" {
		return 0, nil
	}
	key := commitKey(g.Dir, rev)
	if n, ok := w.commitCounts.get(key); ok {
		return n, nil
	}
	n, err := g.CountCommits(rev)
	if err != nil {
		return 0, err
	}
	w.commitCounts.put(key, n)
	return n, nil
}

// contributors returns the authors of rev's history. `shortlog` walks every
// commit, which is the single most expensive read on the overview page and one
// whose answer never changes for a given commit.
func (w *Web) contributors(g *git.Repo, rev string) []contributorView {
	if rev == "" {
		return nil
	}
	key := commitKey(g.Dir, rev)
	if list, ok := w.commitAuthors.get(key); ok {
		return list
	}
	authors, err := g.Contributors(rev)
	if err != nil {
		return nil
	}
	list := make([]contributorView, 0, len(authors))
	for _, c := range authors {
		list = append(list, contributorView{
			Name: c.Name, Commits: c.Commits, Initial: initial(c.Name), Tone: tone(c.Name),
		})
	}
	w.commitAuthors.put(key, list)
	return list
}

// The README is the overview's largest read that is not a count: a cat-file
// spawn for the blob and a markdown render, for a file that changes only when
// its commit does. Relative links resolve against the branch the reader is on,
// so the ref is part of the key; the render is byte-bounded rather than counted,
// because one 1 MiB README is not the same as one 1 KiB one.

const (
	readmeCacheBytes   = 8 << 20
	readmeCacheEntries = 512
)

type readmeAnswer struct {
	html template.HTML
	name string
}

type readmeCache struct {
	mu      sync.Mutex
	entries map[string]readmeAnswer
	order   []string
	bytes   int
}

func (c *readmeCache) get(key string) (readmeAnswer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.entries[key]
	return v, ok
}

func (c *readmeCache) put(key string, v readmeAnswer) {
	size := len(v.html) + len(v.name) + 2
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; ok {
		return
	}
	if c.entries == nil {
		c.entries = make(map[string]readmeAnswer, readmeCacheEntries)
	}
	c.entries[key] = v
	c.order = append(c.order, key)
	c.bytes += size
	for len(c.order) > 1 && (c.bytes > readmeCacheBytes || len(c.order) > readmeCacheEntries) {
		old := c.order[0]
		c.order = c.order[1:]
		if gone, ok := c.entries[old]; ok {
			c.bytes -= len(gone.html) + len(gone.name) + 2
			delete(c.entries, old)
		}
	}
}

// languages describes what rev is made of, by extension. It reads the tree and
// every blob size once, so the overview remembers the grouping rather than the
// file list: the answer is small and the tree is not.
func (w *Web) languages(g *git.Repo, rev string) []languageShare {
	if rev == "" {
		return nil
	}
	key := commitKey(g.Dir, rev)
	if list, ok := w.commitLanguages.get(key); ok {
		return list
	}
	sizes, err := g.LsTreeSizes(rev)
	if err != nil {
		return nil
	}
	list := languageShares(lang.Breakdown(sizes))
	w.commitLanguages.put(key, list)
	return list
}

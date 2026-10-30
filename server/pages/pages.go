// Package pages serves a repository's site straight out of its git tree.
//
// There is no export step and no build to drift: the site is a branch, a push
// moves the tip, and the next request reads the new tree. Two measurements shape
// the design:
//
//   - Blobs come through a pool of `git cat-file --batch` processes, because one
//     process serialises every read (12.1k req/s vs 24.8k with four).
//   - Results are cached by (commit, path), because a warm read is 16× faster
//     than a cold one — the cache is what makes this feel like a file server.
//
// Nothing here builds a filesystem path out of a URL: a request is looked up in
// the tree it names, so a path shaped like a traversal simply does not resolve.
package pages

import (
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/internal/format"
)

const (
	// tipTTL is how long a resolved branch tip is trusted. A push is live within
	// this window, well under five seconds, and in exchange git sees one ref read
	// per second per site instead of one per request.
	tipTTL = time.Second
	// poolIdle is how long an unused cat-file pool lives. A forge with a hundred
	// repositories should not keep four hundred processes because somebody once
	// looked at a site.
	poolIdle = 2 * time.Minute
	// maxPageBytes is the largest file a site will serve. A site is a website:
	// a blob past this size is repository content being used as a file host, and
	// answering 413 costs one file's worth of nothing.
	maxPageBytes = 25 << 20
	// maxStructureBytes bounds the commit and tree objects read to resolve a
	// path. A tree big enough to hit this names more files than a site can have.
	maxStructureBytes = 64 << 20
)

// errObjectTooLarge is returned instead of an allocation when an object the site
// asked for is past its cap.
var errObjectTooLarge = errors.New("pages: object too large")

type Config struct {
	// Domain is the suffix a site is served under: <repo>.<domain>.
	Domain string
	// Ref is the branch the site is read from.
	Ref string
	// Procs is the number of cat-file processes per active repository.
	Procs int
	// CacheBytes caps the in-memory blob cache.
	CacheBytes int64
	// TipTTL overrides how long a resolved branch tip is trusted. Zero means the
	// one-second default; tests shorten it rather than sleeping.
	TipTTL time.Duration
	Log    *slog.Logger
}

type Server struct {
	cfg   Config
	repos *repo.Store

	mu    sync.Mutex
	pools map[string]*poolRef
	sites map[string]siteState
	cache *lruCache
	stop  chan struct{}
	once  sync.Once
}

type poolRef struct {
	pool     *objectPool
	lastUsed time.Time
}

// siteState is everything a request needs to route and authorize, resolved in one
// place and reused for the memo window. Resolving it means git subprocesses —
// `Open` reads the default branch, `ACL` reads a ref — and benchmarking showed
// three spawns per request costing ~3.8 ms, forty times the cost of serving the
// blob itself.
type siteState struct {
	m      *repo.Meta
	public bool
	sha    string // "" means the repository has no site branch
	mod    int64
	at     time.Time
}

func New(cfg Config, repos *repo.Store) *Server {
	if cfg.Ref == "" {
		cfg.Ref = "pages"
	}
	if cfg.Procs <= 0 {
		cfg.Procs = 4
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.TipTTL <= 0 {
		cfg.TipTTL = tipTTL
	}
	s := &Server{
		cfg:   cfg,
		repos: repos,
		pools: map[string]*poolRef{},
		sites: map[string]siteState{},
		cache: newLRU(cfg.CacheBytes),
		stop:  make(chan struct{}),
	}
	go s.janitor()
	return s
}

// Domain is the suffix sites are served under, for links and for tests.
func (s *Server) Domain() string { return s.cfg.Domain }

// Host reports the repository a request host names. The suffix decides: every
// other host belongs to the forge UI, not to a site.
func (s *Server) Host(hostport string) (name string, ok bool) {
	if s.cfg.Domain == "" {
		return "", false
	}
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	suffix := "." + strings.ToLower(s.cfg.Domain)
	if !strings.HasSuffix(host, suffix) {
		return "", false
	}
	name = strings.TrimSuffix(host, suffix)
	// Repository names may contain dots, so the whole prefix is the name; it is
	// validated rather than parsed.
	if name == "" {
		return "", false
	}
	if err := repo.ValidateName(name); err != nil {
		return "", false
	}
	return name, true
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, ok := s.Host(r.Host)
	if !ok {
		http.NotFound(w, r)
		return
	}
	st, err := s.state(name)
	if err != nil || !st.public || st.sha == "" {
		// A site is as public as its clone URL: there is no session with which to
		// authenticate an anonymous reader, so a private repository has no site,
		// and a repository without the branch has nothing to serve.
		http.NotFound(w, r)
		return
	}
	m, commit, mod := st.m, st.sha, st.mod

	rel, ok := cleanPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ent, err := s.lookup(m, commit, rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// A directory is a file called index.html, and a directory URL without its
	// trailing slash would break every relative link inside it.
	if ent.typ == "tree" {
		if !strings.HasSuffix(r.URL.Path, "/") {
			target := r.URL.Path + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		rel = path.Join(rel, "index.html")
		ent, err = s.lookup(m, commit, rel)
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	if ent.typ != "blob" {
		http.NotFound(w, r)
		return
	}

	page, err := s.file(m, commit, rel, ent.sha, mod)
	if err != nil {
		if errors.Is(err, errObjectTooLarge) {
			// Say why: a site reader whose asset is bigger than the limit needs to
			// know it was the size and not a broken link.
			http.Error(w, fmt.Sprintf("vole: this file is larger than the %s a site serves", format.Bytes(maxPageBytes)), http.StatusRequestEntityTooLarge)
			return
		}
		s.cfg.Log.Error("pages: read blob", "repo", m.Name, "path", rel, "err", err)
		http.Error(w, "vole: cannot read that file", http.StatusInternalServerError)
		return
	}

	h := w.Header()
	etag := `"` + page.sha + `"`
	h.Set("ETag", etag)
	h.Set("Last-Modified", time.Unix(page.modUnix, 0).UTC().Format(http.TimeFormat))
	h.Set("X-Content-Type-Options", "nosniff")
	// A site changes by pushing, so a cached copy must be revalidated; the
	// revalidation is a 304 off the blob sha and costs one cached tree walk.
	h.Set("Cache-Control", "public, max-age=0, must-revalidate")

	if fresh(r, etag, page.modUnix) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", page.ctype)
	h.Set("Content-Length", strconv.Itoa(len(page.body)))
	if r.Method == http.MethodHead {
		return
	}
	if _, err := w.Write(page.body); err != nil {
		s.cfg.Log.Debug("pages: write interrupted", "repo", m.Name, "path", rel, "err", err)
	}
}

// fresh implements the conditional request rules a static server is expected to
// follow: ETag wins when present, Last-Modified otherwise.
func fresh(r *http.Request, etag string, modUnix int64) bool {
	if inm := r.Header.Get("If-None-Match"); inm != "" {
		for _, candidate := range strings.Split(inm, ",") {
			if strings.TrimSpace(candidate) == etag {
				return true
			}
		}
		return false
	}
	if ims := r.Header.Get("If-Modified-Since"); ims != "" {
		if t, err := http.ParseTime(ims); err == nil {
			// HTTP dates have one-second resolution, and a commit made in the same
			// second is not newer than the client's copy.
			return modUnix <= t.Unix()
		}
	}
	return false
}

// page is one servable file: everything needed to answer, cached or not.
type page struct {
	sha     string
	ctype   string
	body    []byte
	modUnix int64
}

func (s *Server) file(m *repo.Meta, commit, rel, sha string, mod int64) (*page, error) {
	key := commit + "\x00" + rel
	if e, ok := s.cache.get(key); ok {
		return &page{sha: e.sha, ctype: e.ctype, body: e.body, modUnix: e.modUnix}, nil
	}
	pool, err := s.pool(m)
	if err != nil {
		return nil, err
	}
	obj, err := pool.read(sha, maxPageBytes)
	if err != nil {
		return nil, err
	}
	if obj.Type != "blob" {
		return nil, fmt.Errorf("pages: %s is a %s, not a file", rel, obj.Type)
	}
	p := &page{sha: obj.SHA, body: obj.Data, modUnix: mod, ctype: contentType(rel, obj.Data)}
	s.cache.put(&cacheEntry{
		key: key, commit: commit, sha: p.sha, ctype: p.ctype, body: p.body, modUnix: mod,
	})
	return p, nil
}

func contentType(name string, body []byte) string {
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		return ct
	}
	return http.DetectContentType(body)
}

// cleanPath turns a URL path into a tree path, or refuses it. Dot segments are
// resolved before the check (`../../etc/passwd` becomes `etc/passwd`), and what
// remains is refused unless every segment is a name. The tree lookup cannot escape
// anywhere either way, but a caller that builds a link, a cache key, or a log line
// from the result must not be handed a value with `..` in it.
func cleanPath(p string) (string, bool) {
	if strings.ContainsRune(p, 0) || strings.Contains(p, "\\") {
		return "", false
	}
	trimmed := strings.Trim(path.Clean("/"+p), "/")
	if trimmed == "" {
		return "", true // site root: index.html
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	return trimmed, true
}

// treeEntry is one record of a git tree object.
type treeEntry struct {
	name string
	sha  string
	typ  string
	mode string
}

// parseTree reads a tree object in git's own binary format: "<mode> <name>\0"
// followed by the raw object id. `git cat-file --batch` hands back the object,
// not `ls-tree` text, so the id is bytes and its width depends on the repository's
// hash algorithm — 20 for sha1, 32 for sha256. Guessing wrong would silently
// mis-parse the next entry, so the width is detected rather than assumed.
func parseTree(data []byte) []treeEntry {
	for _, width := range []int{20, 32} {
		if entries, ok := parseTreeWidth(data, width); ok {
			return entries
		}
	}
	return nil
}

func parseTreeWidth(data []byte, width int) ([]treeEntry, bool) {
	var out []treeEntry
	for len(data) > 0 {
		sp := indexByte(data, ' ')
		if sp <= 0 {
			return nil, false
		}
		mode := string(data[:sp])
		rest := data[sp+1:]
		nul := indexByte(rest, 0)
		if nul <= 0 || len(rest) < nul+1+width {
			return nil, false
		}
		name := string(rest[:nul])
		sha := hex.EncodeToString(rest[nul+1 : nul+1+width])
		out = append(out, treeEntry{name: name, mode: mode, typ: modeType(mode), sha: sha})
		data = rest[nul+1+width:]
	}
	return out, true
}

func indexByte(b []byte, c byte) int {
	for i := range b {
		if b[i] == c {
			return i
		}
	}
	return -1
}

// modeType is how a tree entry's type is written down: the object itself carries
// only a mode.
func modeType(mode string) string {
	switch mode {
	case "40000", "040000":
		return "tree"
	case "160000":
		return "commit"
	}
	return "blob"
}

// lookup resolves a path inside a commit. Each level is one tree read, and the
// result is cached, so the second request for a page reads no trees at all.
func (s *Server) lookup(m *repo.Meta, commit, rel string) (treeEntry, error) {
	key := commit + "\x00" + rel
	if e, ok := s.cache.lookup(key); ok {
		return e, nil
	}
	pool, err := s.pool(m)
	if err != nil {
		return treeEntry{}, err
	}
	obj, err := pool.read(commit, maxStructureBytes)
	if err != nil {
		return treeEntry{}, err
	}
	if obj.Type != "commit" {
		return treeEntry{}, fmt.Errorf("pages: %s does not point at a commit", s.cfg.Ref)
	}
	root, err := treeOf(obj.Data)
	if err != nil {
		return treeEntry{}, err
	}
	cur := treeEntry{sha: root, typ: "tree"}
	if rel == "" {
		s.cache.setLookup(key, cur)
		return cur, nil
	}
	for _, seg := range strings.Split(rel, "/") {
		if cur.typ != "tree" {
			return treeEntry{}, errMissing
		}
		obj, err := pool.read(cur.sha, maxStructureBytes)
		if err != nil {
			return treeEntry{}, err
		}
		var found bool
		for _, e := range parseTree(obj.Data) {
			if e.name == seg {
				cur, found = e, true
				break
			}
		}
		if !found {
			return treeEntry{}, errMissing
		}
	}
	s.cache.setLookup(key, cur)
	return cur, nil
}

// treeOf extracts the root tree id from a commit object.
func treeOf(commit []byte) (string, error) {
	for _, line := range strings.Split(string(commit), "\n") {
		if line == "" {
			break
		}
		if rest, ok := strings.CutPrefix(line, "tree "); ok {
			return strings.TrimSpace(rest), nil
		}
	}
	return "", errors.New("pages: commit has no tree")
}

// commitTime extracts the committer timestamp, which is what Last-Modified means
// for a static site.
func commitTime(commit []byte) int64 {
	for _, line := range strings.Split(string(commit), "\n") {
		if line == "" {
			break
		}
		rest, ok := strings.CutPrefix(line, "committer ")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 2 {
			return 0
		}
		n, err := strconv.ParseInt(f[len(f)-2], 10, 64)
		if err != nil {
			return 0
		}
		return n
	}
	return 0
}

// state resolves a repository for serving, and remembers the answer for the memo
// window. It is the only place that pays for git subprocesses on the read path.
func (s *Server) state(name string) (siteState, error) {
	s.mu.Lock()
	cached, ok := s.sites[name]
	s.mu.Unlock()
	if ok && time.Since(cached.at) < s.cfg.TipTTL {
		return cached, nil
	}

	m, err := s.repos.Open(name)
	if err != nil {
		return siteState{}, err
	}
	st := siteState{m: m, at: time.Now()}
	if a, err := m.ACL(); err == nil {
		st.public = a.Can("", access.Read)
	}
	if st.public {
		if sha, mod, err := s.tip(m); err == nil {
			st.sha, st.mod = sha, mod
		}
	}

	s.mu.Lock()
	prev := s.sites[name]
	s.sites[name] = st
	s.mu.Unlock()
	if prev.sha != "" && prev.sha != st.sha {
		s.cache.dropCommit(prev.sha)
	}
	return st, nil
}

// tip answers which commit the site branch is on. It is called from state(), so
// it runs once per memo window, not once per request.
func (s *Server) tip(m *repo.Meta) (string, int64, error) {
	pool, err := s.pool(m)
	if err != nil {
		return "", 0, err
	}
	obj, err := pool.read("refs/heads/"+s.cfg.Ref, maxStructureBytes)
	if err != nil {
		return "", 0, err
	}
	if obj.Type != "commit" {
		return "", 0, fmt.Errorf("pages: %s does not point at a commit", s.cfg.Ref)
	}
	return obj.SHA, commitTime(obj.Data), nil
}

func (s *Server) pool(m *repo.Meta) (*objectPool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pr, ok := s.pools[m.Name]; ok {
		pr.lastUsed = time.Now()
		return pr.pool, nil
	}
	pool := newObjectPool(m.Dir, s.cfg.Procs)
	s.pools[m.Name] = &poolRef{pool: pool, lastUsed: time.Now()}
	return pool, nil
}

// janitor closes pools nobody has touched, so process count tracks sites being
// read rather than repositories that exist.
func (s *Server) janitor() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case now := <-t.C:
			s.mu.Lock()
			for name, pr := range s.pools {
				if now.Sub(pr.lastUsed) > poolIdle {
					pr.pool.Close()
					delete(s.pools, name)
					delete(s.sites, name)
				}
			}
			s.mu.Unlock()
		}
	}
}

func (s *Server) Close() error {
	s.once.Do(func() { close(s.stop) })
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, pr := range s.pools {
		pr.pool.Close()
	}
	s.pools = map[string]*poolRef{}
	return nil
}

// Stats is for the health endpoint and for tests that want to prove the cache did
// something.
func (s *Server) Stats() map[string]int64 {
	entries, bytes := s.cache.stats()
	s.mu.Lock()
	pools := int64(len(s.pools))
	s.mu.Unlock()
	return map[string]int64{
		"cache_entries": int64(entries),
		"cache_bytes":   bytes,
		"pools":         pools,
	}
}

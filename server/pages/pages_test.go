package pages

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
)

const domain = "pages.test"

type fixture struct {
	t     testing.TB
	root  string
	repos *repo.Store
	srv   *Server
}

func newFixture(t testing.TB) *fixture {
	t.Helper()
	root := t.TempDir()
	// Access rules live in the instance database; a site's visibility is one of them.
	acls, err := access.Open(filepath.Join(root, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(root, "audit.log")
	t.Cleanup(func() { acls.Close() })
	repos := repo.New(filepath.Join(root, "repos"), "/bin/true", acls)
	m, err := repos.Create("site", repo.CreateOptions{Owner: "owner", Description: "a site"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.Default = "read"
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	srv := New(Config{
		Domain:     domain,
		Ref:        "pages",
		Procs:      2,
		CacheBytes: 1 << 20,
		TipTTL:     20 * time.Millisecond,
	}, repos)
	t.Cleanup(func() { srv.Close() })
	return &fixture{t: t, root: root, repos: repos, srv: srv}
}

// publish commits files to the pages branch and returns the tip.
func (f *fixture) publish(files map[string][]byte) string {
	f.t.Helper()
	m, err := f.repos.Open("site")
	if err != nil {
		f.t.Fatal(err)
	}
	g := git.Open(m.Dir)
	tree, err := git.WriteFlatTree(g, files)
	if err != nil {
		f.t.Fatal(err)
	}
	old, _ := g.RevParse("refs/heads/pages")
	commit, err := g.CommitTree(tree, old, "site update")
	if err != nil {
		f.t.Fatal(err)
	}
	if err := g.UpdateRef("refs/heads/pages", commit); err != nil {
		f.t.Fatal(err)
	}
	return commit
}

func (f *fixture) get(host, path string, headers ...[2]string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = host
	for _, h := range headers {
		req.Header.Set(h[0], h[1])
	}
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	return rec
}

func TestHostNamesTheRepository(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	cases := []struct {
		host string
		name string
		ok   bool
	}{
		{"site." + domain, "site", true},
		{"site." + domain + ":8080", "site", true},
		{"SITE." + domain, "site", true},
		{domain, "", false},
		{"other.example.com", "", false},
		{"site.other.test", "", false},
		{"not a name." + domain, "", false},
		{"", "", false},
	}
	for _, c := range cases {
		name, ok := f.srv.Host(c.host)
		if ok != c.ok || name != c.name {
			t.Errorf("Host(%q) = %q, %v; want %q, %v", c.host, name, ok, c.name, c.ok)
		}
	}
}

func TestServesTheBranchAsASite(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	commit := f.publish(map[string][]byte{
		"index.html":          []byte("<!doctype html><title>home</title>\n"),
		"about.html":          []byte("<p>about</p>\n"),
		"style.css":           []byte("body{color:red}\n"),
		"docs/index.html":     []byte("<p>docs</p>\n"),
		"docs/guide/intro.md": []byte("# intro\n"),
	})

	rec := f.get("site."+domain, "/")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "home") {
		t.Fatalf("GET / = %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("index Content-Type = %q", ct)
	}
	// The ETag is the blob sha, which is what makes invalidation exact.
	g := git.Open(mustDir(t, f))
	entries, err := g.LsTreeR(commit)
	if err != nil {
		t.Fatal(err)
	}
	var indexSHA string
	for _, e := range entries {
		if e.Name == "index.html" {
			indexSHA = e.SHA
		}
	}
	if indexSHA == "" {
		t.Fatalf("index.html is not in commit %s", commit)
	}
	if got := rec.Header().Get("ETag"); got != `"`+indexSHA+`"` {
		t.Fatalf("ETag = %q, want the blob sha %s", got, indexSHA)
	}
	if rec.Header().Get("Last-Modified") == "" {
		t.Fatal("no Last-Modified header")
	}
	if n := rec.Header().Get("Content-Length"); n != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("Content-Length = %q, body is %d bytes", n, rec.Body.Len())
	}

	if rec := f.get("site."+domain, "/style.css"); rec.Code != 200 ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("css = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	// A directory serves its index, and a directory URL without a slash redirects
	// so that relative links inside it still resolve.
	if rec := f.get("site."+domain, "/docs/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "docs") {
		t.Fatalf("GET /docs/ = %d %q", rec.Code, rec.Body.String())
	}
	rec = f.get("site."+domain, "/docs")
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/docs/" {
		t.Fatalf("GET /docs = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// A path with no extension still gets a type, sniffed from the bytes.
	if rec := f.get("site."+domain, "/docs/guide/intro.md"); rec.Code != 200 {
		t.Fatalf("markdown = %d", rec.Code)
	} else if rec.Header().Get("Content-Type") == "" {
		t.Fatal("no Content-Type for an extension-less type")
	}
}

func TestConditionalRequestsDoNotResendTheBody(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(map[string][]byte{"index.html": []byte("<h1>hello</h1>\n")})

	first := f.get("site."+domain, "/")
	if first.Code != 200 {
		t.Fatalf("first GET = %d", first.Code)
	}
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	second := f.get("site."+domain, "/", [2]string{"If-None-Match", etag})
	if second.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match = %d, want 304", second.Code)
	}
	if second.Body.Len() != 0 {
		t.Fatalf("304 carried %d bytes", second.Body.Len())
	}
	// A weak or different tag gets the file, not a 304.
	if rec := f.get("site."+domain, "/", [2]string{"If-None-Match", `"nope"`}); rec.Code != 200 {
		t.Fatalf("stale If-None-Match = %d, want 200", rec.Code)
	}
	// Last-Modified is the fallback for clients that do not send an ETag.
	if rec := f.get("site."+domain, "/", [2]string{"If-Modified-Since", first.Header().Get("Last-Modified")}); rec.Code != http.StatusNotModified {
		t.Fatalf("If-Modified-Since = %d, want 304", rec.Code)
	}
	if rec := f.get("site."+domain, "/", [2]string{"If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)}); rec.Code != http.StatusNotModified {
		t.Fatalf("If-Modified-Since in the future = %d, want 304", rec.Code)
	}
}

func TestPathTraversalIsJustAMissingPage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(map[string][]byte{
		"index.html":    []byte("home\n"),
		"odd..name.txt": []byte("dots in a name are fine\n"),
	})
	bad := []string{
		"/../../etc/passwd",
		"/..%2f..%2fetc/passwd",
		"/docs/../../etc/passwd",
		"/%2e%2e/%2e%2e/etc/passwd",
		"/index.html%00.png",
		"/sub\\..\\..\\index.html",
	}
	for _, path := range bad {
		if rec := f.get("site."+domain, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %q = %d, want 404", path, rec.Code)
		}
	}
	// A name containing dots is not a traversal and must still be served.
	if rec := f.get("site."+domain, "/odd..name.txt"); rec.Code != 200 {
		t.Fatalf("GET /odd..name.txt = %d, want 200", rec.Code)
	}
	// A traversal that stays inside the site resolves to a real page rather than
	// escaping: path cleaning happens before the tree lookup.
	if rec := f.get("site."+domain, "/docs/../index.html"); rec.Code != 200 {
		t.Fatalf("GET /docs/../index.html = %d, want 200 (cleaned to /index.html)", rec.Code)
	}
}

func TestNoSiteNoPages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// No pages branch at all.
	if rec := f.get("site."+domain, "/"); rec.Code != http.StatusNotFound {
		t.Fatalf("repo without a pages branch = %d, want 404", rec.Code)
	}
	// Unknown repository.
	f.publish(map[string][]byte{"index.html": []byte("x\n")})
	if rec := f.get("nosuch."+domain, "/"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown repo = %d, want 404", rec.Code)
	}
	// A private repository has no site: there is no reader to authenticate.
	m, err := f.repos.Open("site")
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.Default = "none"
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	// Authorization is resolved once per memo window, so a visibility change
	// lands within that window rather than on the next request. Waiting here is
	// the test being honest about the documented behaviour.
	time.Sleep(40 * time.Millisecond)
	if rec := f.get("site."+domain, "/"); rec.Code != http.StatusNotFound {
		t.Fatalf("private repo = %d, want 404", rec.Code)
	}
	// A default that grants more than read still lets an anonymous reader read:
	// the ACL is a role, and write implies read. Nobody can write over HTTP
	// anyway, and SSH has no use for this default.
	a.Default = "maintain"
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	if rec := f.get("site."+domain, "/"); rec.Code != http.StatusOK {
		t.Fatalf("write-default repo = %d, want 200", rec.Code)
	}
	// ... and the forge UI is untouched by any of this.
	req := httptest.NewRequest(http.MethodGet, "/-/healthz", nil)
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	f.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		// The pages handler owns only its own host; anything else is not its
		// business, and the mux answers. 404 here is the pages server saying so.
		t.Fatalf("non-pages host = %d", rec.Code)
	}
	if _, ok := f.srv.Host("127.0.0.1:8080"); ok {
		t.Fatal("the pages server claimed a host it does not own")
	}
}

func TestNewCommitIsLiveAfterTheTipTTL(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(map[string][]byte{"index.html": []byte("version one\n")})
	if body := f.get("site."+domain, "/").Body.String(); !strings.Contains(body, "version one") {
		t.Fatalf("v1 body = %q", body)
	}
	f.publish(map[string][]byte{"index.html": []byte("version two\n")})
	// Inside the TTL the old answer is still served: that is the price of not
	// asking git on every request, and it is one second in production.
	time.Sleep(40 * time.Millisecond)
	if body := f.get("site."+domain, "/").Body.String(); !strings.Contains(body, "version two") {
		t.Fatalf("after the TTL the site still says %q", body)
	}
}

func mustDir(t testing.TB, f *fixture) string {
	t.Helper()
	m, err := f.repos.Open("site")
	if err != nil {
		t.Fatal(err)
	}
	return m.Dir
}

func TestCacheEvictsAndDropsCommits(t *testing.T) {
	t.Parallel()
	c := newLRU(1024) // maxEntry is an eighth of that: 128 bytes
	for i := 0; i < 12; i++ {
		c.put(&cacheEntry{key: "k" + strconv.Itoa(i), commit: "c1", body: make([]byte, 100)})
	}
	if _, ok := c.get("k0"); ok {
		t.Fatal("the oldest entry survived an eviction")
	}
	if _, ok := c.get("k11"); !ok {
		t.Fatal("the newest entry was evicted")
	}
	if entries, used := c.stats(); used > 1024 {
		t.Fatalf("cache holds %d bytes, over its %d budget (%d entries)", used, 1024, entries)
	}
	c.put(&cacheEntry{key: "big", commit: "c1", body: make([]byte, 4096)})
	if _, ok := c.get("big"); ok {
		t.Fatal("an entry larger than maxEntry was cached")
	}
	c.setLookup("c1\x00index.html", treeEntry{sha: "x", typ: "blob"})
	c.setLookup("c2\x00index.html", treeEntry{sha: "y", typ: "blob"})
	c.dropCommit("c1")
	if _, ok := c.lookup("c1\x00index.html"); ok {
		t.Fatal("dropCommit left a lookup behind")
	}
	if _, ok := c.lookup("c2\x00index.html"); !ok {
		t.Fatal("dropCommit removed another commit's lookup")
	}
}

// Benchmarks for the read path. They are not part of the gate; run them when
// changing the cache or the pool:
//
//	go test ./pages/ -bench . -benchtime=1s -run XXX
func benchFixture(b *testing.B) *fixture {
	b.Helper()
	f := newFixture(b)
	f.publish(map[string][]byte{
		"index.html":      []byte(strings.Repeat("<p>page body</p>\n", 256)),
		"docs/index.html": []byte(strings.Repeat("<p>docs</p>\n", 256)),
	})
	return f
}

// BenchmarkPageWarm measures a hit in the blob and lookup caches.
func BenchmarkPageWarm(b *testing.B) {
	f := benchFixture(b)
	if rec := f.get("site."+domain, "/"); rec.Code != http.StatusOK {
		b.Fatalf("warm-up request = %d", rec.Code)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if rec := f.get("site."+domain, "/"); rec.Code != http.StatusOK {
			b.Fatalf("request %d = %d", i, rec.Code)
		}
	}
}

// BenchmarkPageCold measures the same request with the cache emptied, so every
// op walks the trees through the cat-file pool and reads the blob.
func BenchmarkPageCold(b *testing.B) {
	f := benchFixture(b)
	if rec := f.get("site."+domain, "/"); rec.Code != http.StatusOK {
		b.Fatalf("warm-up request = %d", rec.Code)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.srv.cache = newLRU(1 << 20)
		if rec := f.get("site."+domain, "/"); rec.Code != http.StatusOK {
			b.Fatalf("request %d = %d", i, rec.Code)
		}
	}
}

// TestOversizedPageIsRefused covers the size cap on a site blob. A site is
// served to anyone who can reach the hostname, so one pushed file must not be
// able to make every request for it allocate: the answer is a 413 that names the
// limit, and the pool keeps working afterwards.
func TestOversizedPageIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(map[string][]byte{
		"index.html": []byte("<!doctype html><title>home</title>\n"),
		"huge.bin":   make([]byte, maxPageBytes+1),
	})

	rec := f.get("site."+domain, "/huge.bin")
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized page = %d, want 413", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "larger than") {
		t.Fatalf("413 did not explain itself: %q", rec.Body.String())
	}

	// The refused object left a cat-file process killed mid-stream; the next read
	// must start a fresh one rather than see a half-consumed stream.
	if rec := f.get("site."+domain, "/"); rec.Code != http.StatusOK {
		t.Fatalf("page after a refused one = %d", rec.Code)
	}
}

package githttp

// Every resource the anonymous read path can spend, and the test that it is
// bounded. These are all white-box: the point is the bound, not the wire format,
// and a proxy that accepts a body without limit fails these before it can fail a
// production instance.

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
)

// newProxyWith builds the same fixture newProxy does, with a hook to adjust the
// bounds, and returns the repository directory so a test can name a real commit.
func newProxyWith(t *testing.T, tweak func(*Config)) (*Proxy, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "repos")
	acls, err := access.Open(filepath.Join(filepath.Dir(root), "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(filepath.Dir(root), "audit.log")
	t.Cleanup(func() { acls.Close() })
	makeRepo(t, root, true, acls)
	st := repo.New(root, "/bin/true", acls)
	cfg := Config{
		Root: root,
		Open: st.Open,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if tweak != nil {
		tweak(&cfg)
	}
	return New(cfg), filepath.Join(root, "demo.git")
}

func TestOversizedBodyRefused(t *testing.T) {
	t.Parallel()
	p := newProxy(t, true)
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-upload-pack",
		strings.NewReader(strings.Repeat("x", maxUploadPackBody+1)))
	req.ContentLength = maxUploadPackBody + 1
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

func TestEmptyPostRefused(t *testing.T) {
	t.Parallel()
	p := newProxy(t, true)
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-upload-pack", strings.NewReader(""))
	req.ContentLength = 0
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413 for a zero-length fetch", rec.Code)
	}
}

// TestOnlyTheTwoEndpointsExist covers the path validation. The old check accepted
// anything that started with git-upload-pack, and passed the rest of the path to
// the CGI as PATH_INFO.
func TestOnlyTheTwoEndpointsExist(t *testing.T) {
	t.Parallel()
	p := newProxy(t, true)
	cases := []struct {
		method, target string
		code           int
	}{
		{http.MethodGet, "/git/demo.git/info/refs?service=git-upload-pack", http.StatusOK},
		{http.MethodGet, "/git/demo.git/info/refs", http.StatusNotFound},
		{http.MethodGet, "/git/demo.git/info/refs?service=git-upload-pack&service=evil", http.StatusNotFound},
		{http.MethodGet, "/git/demo.git/git-upload-pack", http.StatusNotFound},
		{http.MethodPost, "/git/demo.git/info/refs?service=git-upload-pack", http.StatusNotFound},
		{http.MethodGet, "/git/demo.git/git-upload-pack/../../git-receive-pack", http.StatusNotFound},
		{http.MethodGet, "/git/demo.git/../demo.git/info/refs", http.StatusNotFound},
		{http.MethodGet, "/git/demo.git/git-upload-pack/objects/info/packs", http.StatusNotFound},
		{http.MethodGet, "/git/demo.git/objects/info/packs", http.StatusNotFound},
		{http.MethodGet, "/git/demo.git/HEAD", http.StatusNotFound},
		{http.MethodPost, "/git/demo.git/git-receive-pack", http.StatusForbidden},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.target, nil)
		if c.method == http.MethodPost {
			req.ContentLength = 4
			req.Body = io.NopCloser(strings.NewReader("want"))
		}
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != c.code {
			t.Errorf("%s %s = %d, want %d", c.method, c.target, rec.Code, c.code)
		}
	}
}

// TestConcurrentClonesAreBounded fills the transport and asks for one more. A
// refused clone is a 503 with Retry-After, not a queued goroutine.
func TestConcurrentClonesAreBounded(t *testing.T) {
	t.Parallel()
	p, _ := newProxyWith(t, func(c *Config) { c.MaxConcurrent = 1; c.MaxPerClient = 1 })
	p.sem <- struct{}{}
	t.Cleanup(func() { <-p.sem })

	req := httptest.NewRequest(http.MethodGet, "/git/demo.git/info/refs?service=git-upload-pack", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("a refused clone did not say when to come back")
	}
	if p.Stats()["refused_busy"] != 1 {
		t.Fatalf("refused_busy = %d", p.Stats()["refused_busy"])
	}
}

// TestPerClientClonesAreBounded: one address cannot take every transport slot.
func TestPerClientClonesAreBounded(t *testing.T) {
	t.Parallel()
	p, _ := newProxyWith(t, func(c *Config) { c.MaxConcurrent = 4; c.MaxPerClient = 1 })
	ip := clientIP(httptest.NewRequest(http.MethodGet, "/", nil), "")
	p.mu.Lock()
	p.perClient[ip] = 1
	p.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "/git/demo.git/info/refs?service=git-upload-pack", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 for the second clone from one address", rec.Code)
	}
	// The transport slot must be handed back, not leaked by the refusal.
	if len(p.sem) != 0 {
		t.Fatalf("semaphore holds %d slots after a refused clone", len(p.sem))
	}
}

// TestProxyHeaderNamesTheClient covers the operator-facing knob: behind a proxy
// every request shares one connection address, so the limits need the address the
// proxy saw — and only from the header the operator named.
func TestProxyHeaderNamesTheClient(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("X-Forwarded-For", "203.0.113.9, 198.51.100.7")
	if got := clientIP(req, ""); got != "127.0.0.1" {
		t.Fatalf("untrusted header changed the client: %q", got)
	}
	if got := clientIP(req, "X-Forwarded-For"); got != "198.51.100.7" {
		t.Fatalf("client from header = %q, want the last entry (the nearest proxy's)", got)
	}
}

// stalledFetch is a fetch that cannot finish: a valid want line and no flush-pkt,
// so upload-pack waits for input that never comes.
func stalledFetch(t *testing.T, dir string) (*http.Request, func()) {
	t.Helper()
	g := git.Open(dir)
	sha, err := g.RevParse("refs/heads/main")
	if err != nil || sha == "" {
		t.Fatalf("rev-parse: %q %v", sha, err)
	}
	pr, pw := io.Pipe()
	body := io.MultiReader(
		strings.NewReader("want "+sha+" side-band-64k ofs-delta agent=git/2.0\n"),
		pr,
	)
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-upload-pack", pipeBody{r: body, c: pr})
	req.ContentLength = 4096
	req.Header.Set("Content-Type", "application/x-git-upload-pack-request")
	return req, func() { pw.Close() }
}

// pipeBody keeps the pipe's Close, which io.MultiReader drops: the backend closes
// the request body to unblock its own copy when the request is over.
type pipeBody struct {
	r io.Reader
	c io.Closer
}

func (b pipeBody) Read(p []byte) (int, error) { return b.r.Read(p) }
func (b pipeBody) Close() error               { return b.c.Close() }

// TestClientDisconnectStopsTheBackend: a client that walks away must not leave a
// git process holding a pack open. Without the request context this blocks until
// the process times out on its own, which is forever.
func TestClientDisconnectStopsTheBackend(t *testing.T) {
	t.Parallel()
	p, dir := newProxyWith(t, nil)
	req, cleanup := stalledFetch(t, dir)
	t.Cleanup(cleanup)
	ctx, cancel := context.WithCancel(req.Context())
	t.Cleanup(cancel)
	req = req.WithContext(ctx)

	done := make(chan struct{})
	go func() {
		defer close(done)
		p.ServeHTTP(httptest.NewRecorder(), req)
	}()
	time.Sleep(100 * time.Millisecond) // let the backend start and block
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a disconnected clone kept the backend running")
	}
}

// TestRequestTimeoutEndsAStalledClone: a fetch that never finishes is stopped
// with an answer rather than holding a slot for hours.
func TestRequestTimeoutEndsAStalledClone(t *testing.T) {
	t.Parallel()
	p, dir := newProxyWith(t, func(c *Config) { c.RequestTimeout = 300 * time.Millisecond })
	req, cleanup := stalledFetch(t, dir)
	t.Cleanup(cleanup)

	rec := httptest.NewRecorder()
	start := time.Now()
	p.ServeHTTP(rec, req)
	elapsed := time.Since(start)
	if elapsed > 5*time.Second {
		t.Fatalf("a stalled fetch took %s to be stopped", elapsed)
	}
	// The backend had already written its headers before it stalled, so the status
	// cannot become 504: the client sees a 200 and a truncated body, which is what
	// a real clone sees when the server walks away mid-pack.
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	// Past the handshake there is nothing to receive, and the process is gone.
	if body := rec.Body.Bytes(); len(body) > 1<<10 {
		t.Fatalf("a stopped fetch still delivered %d bytes", len(body))
	}
	if p.Stats()["timed_out"] != 1 {
		t.Fatalf("timed_out = %d", p.Stats()["timed_out"])
	}
}

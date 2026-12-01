package server_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// gzipGet fetches a URL as a browser that accepts gzip would. The header is set
// by hand so Go's transport does not transparently decode the body: the test
// wants to see what went over the wire.
func (f *fixture) gzipGet(t *testing.T, path string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.http.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func gunzip(t *testing.T, body io.Reader) string {
	t.Helper()
	zr, err := gzip.NewReader(body)
	if err != nil {
		t.Fatalf("body is not gzip: %v", err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	return string(raw)
}

// TestPagesAreCompressedWhenTheClientAsks: a rendered page is mostly markup, and
// the code browser ships a blob table, so the whole surface is worth gzipping.
func TestPagesAreCompressedWhenTheClientAsks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	resp := f.gzipGet(t, "/"+f.repo+"/source", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("code page = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	if !strings.Contains(strings.Join(resp.Header.Values("Vary"), ","), "Accept-Encoding") {
		t.Fatalf("Vary does not name Accept-Encoding: %v", resp.Header.Values("Vary"))
	}
	compressed, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	// net/http may add a length for a small buffered response; if it does, it is
	// the length of the gzipped bytes, never of the page the handler wrote.
	if got := resp.Header.Get("Content-Length"); got != "" && got != strconv.Itoa(len(compressed)) {
		t.Fatalf("Content-Length = %q on a %d-byte compressed body", got, len(compressed))
	}
	if page := gunzip(t, bytes.NewReader(compressed)); !strings.Contains(page, `id="file-tree"`) {
		t.Fatalf("decompressed page is not the code browser:\n%s", page[:min(len(page), 300)])
	}
}

// TestCompressionIsOptional: a client that does not ask for gzip (curl without
// --compressed, a Git client, a script reading a header) gets plain bytes.
func TestCompressionIsOptional(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	resp := f.gzipGet(t, "/"+f.repo+"/source", map[string]string{"Accept-Encoding": "identity"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("code page = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("Content-Encoding = %q on an identity response", got)
	}
	page, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), `id="file-tree"`) {
		t.Fatal("identity page is not the code browser")
	}
}

// TestStaticAssetsRevalidate: the Prism bundles are half a megabyte, so a
// browser must be able to ask "still current?" and be told 304 rather than
// download them again on every code page.
func TestStaticAssetsRevalidate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	resp := f.gzipGet(t, "/-/static/vole.css", map[string]string{"Accept-Encoding": "identity"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stylesheet = %d", resp.StatusCode)
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("stylesheet has no ETag")
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q", got)
	}
	first, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 {
		t.Fatal("stylesheet is empty")
	}

	notModified := f.gzipGet(t, "/-/static/vole.css", map[string]string{
		"Accept-Encoding": "identity",
		"If-None-Match":   etag,
	})
	if notModified.StatusCode != http.StatusNotModified {
		t.Fatalf("revalidation = %d, want 304", notModified.StatusCode)
	}
	if body, _ := io.ReadAll(notModified.Body); len(body) != 0 {
		t.Fatalf("304 carried %d bytes", len(body))
	}

	// The compressed representation keeps the same validator, so a cache keys the
	// two variants by Vary rather than by ETag.
	compressed := f.gzipGet(t, "/-/static/vole.css", nil)
	if compressed.Header.Get("ETag") != etag {
		t.Fatalf("compressed ETag = %q, want %q", compressed.Header.Get("ETag"), etag)
	}
	if got := compressed.Header.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("compressed stylesheet Content-Encoding = %q", got)
	}
	if body := gunzip(t, compressed.Body); body != string(first) {
		t.Fatal("compressed stylesheet decompresses to something else")
	}
}

// TestStaticServesOnlyTheEmbeddedSet: there is no directory to list and no path
// to walk, so anything not compiled in is a 404.
func TestStaticServesOnlyTheEmbeddedSet(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, path := range []string{"/-/static/", "/-/static/nope.js", "/-/static/../go.mod"} {
		resp := f.gzipGet(t, path, map[string]string{"Accept-Encoding": "identity"})
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", path, resp.StatusCode)
		}
	}
}

// TestSiteResponsesAreCompressed: a hosted site is a static file server, the best
// case gzip has, and it reaches HTTP by a different path than the forge UI (a Host
// match in server.Handler rather than Web.Middleware). Compressing only the forge
// would have left every site sending raw HTML and CSS.
func TestSiteResponsesAreCompressed(t *testing.T) {
	t.Parallel()
	f := pagesFixture(t)
	f.publish(f.repo)
	f.pushPages(t, map[string]string{
		"index.html":       "<!doctype html><h1>hello site</h1>\n" + strings.Repeat("<p>a paragraph</p>\n", 60),
		"assets/style.css": "body { color: #123 }\n",
	})
	host := f.repo + "." + pagesDomain

	code, body, hdr := f.siteGet(host, "/", [2]string{"Accept-Encoding", "gzip"})
	if code != http.StatusOK {
		t.Fatalf("site page = %d", code)
	}
	if got := hdr.Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	// A length here is the gzipped length, not the site file's.
	if got := hdr.Get("Content-Length"); got != "" && got != strconv.Itoa(len(body)) {
		t.Fatalf("Content-Length = %q on a %d-byte compressed body", got, len(body))
	}
	if !strings.Contains(strings.Join(hdr.Values("Vary"), ","), "Accept-Encoding") {
		t.Fatalf("Vary does not name Accept-Encoding: %v", hdr.Values("Vary"))
	}
	// The site's own validators survive: a push still invalidates an exact blob sha.
	if hdr.Get("ETag") == "" || hdr.Get("Last-Modified") == "" {
		t.Fatalf("missing validators: ETag=%q Last-Modified=%q", hdr.Get("ETag"), hdr.Get("Last-Modified"))
	}
	if page := gunzip(t, strings.NewReader(body)); !strings.Contains(page, "hello site") {
		t.Fatalf("decompressed site page is not the page:\n%s", page[:min(len(page), 200)])
	}

	// A client that does not ask keeps the byte-for-byte body and its length.
	code, plain, hdr := f.siteGet(host, "/", [2]string{"Accept-Encoding", "identity"})
	if code != http.StatusOK || hdr.Get("Content-Encoding") != "" {
		t.Fatalf("identity site page = %d %q", code, hdr.Get("Content-Encoding"))
	}
	if got, want := hdr.Get("Content-Length"), strconv.Itoa(len(plain)); got != want {
		t.Fatalf("identity Content-Length = %q, want %q", got, want)
	}
	etag := hdr.Get("ETag")

	// Revalidation is unaffected by the encoding: the 304 has no body to compress.
	code, _, hdr = f.siteGet(host, "/", [2]string{"Accept-Encoding", "gzip"}, [2]string{"If-None-Match", etag})
	if code != http.StatusNotModified || hdr.Get("Content-Encoding") != "" {
		t.Fatalf("site revalidation = %d %q", code, hdr.Get("Content-Encoding"))
	}
}

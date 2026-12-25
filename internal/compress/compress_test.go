package compress

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// serveWithCompression runs one handler through the compressor the middleware
// installs and returns the recorder it wrote to.
func serveWithCompression(t *testing.T, r *http.Request, handler http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c := New(rec, r)
	handler(c, r)
	c.Close()
	return rec
}

func TestCompressionNegotiation(t *testing.T) {
	t.Parallel()
	body := strings.Repeat("vole compresses text responses. ", 100)

	cases := []struct {
		name    string
		method  string
		accept  string
		rangeHd string
		status  int
		ctype   string
		length  string
		cache   string
		encoded string
		want    bool
	}{
		{name: "gzip asked for", accept: "gzip", status: 200, ctype: "text/html; charset=utf-8", want: true},
		{name: "gzip with q", accept: "gzip;q=0.5, identity", status: 200, ctype: "text/html", want: true},
		{name: "no accept-encoding", accept: "", status: 200, ctype: "text/html", want: false},
		{name: "gzip refused", accept: "gzip;q=0", status: 200, ctype: "text/html", want: false},
		{name: "identity preferred", accept: "identity, gzip;q=0", status: 200, ctype: "text/html", want: false},
		{name: "other encoding only", accept: "br, zstd", status: 200, ctype: "text/html", want: false},
		{name: "head", method: http.MethodHead, accept: "gzip", status: 200, ctype: "text/html", want: false},
		{name: "range request", accept: "gzip", rangeHd: "bytes=0-99", status: 200, ctype: "text/plain", want: false},
		{name: "png", accept: "gzip", status: 200, ctype: "image/png", want: false},
		{name: "svg", accept: "gzip", status: 200, ctype: "image/svg+xml", want: true},
		{name: "json", accept: "gzip", status: 200, ctype: "application/json; charset=utf-8", want: true},
		{name: "javascript", accept: "gzip", status: 200, ctype: "text/javascript; charset=utf-8", want: true},
		{name: "octet stream", accept: "gzip", status: 200, ctype: "application/octet-stream", want: false},
		{name: "event stream", accept: "gzip", status: 200, ctype: "text/event-stream", want: false},
		{name: "already encoded", accept: "gzip", status: 200, ctype: "text/html", encoded: "br", want: false},
		{name: "not modified", accept: "gzip", status: http.StatusNotModified, ctype: "text/html", want: false},
		{name: "partial content", accept: "gzip", status: http.StatusPartialContent, ctype: "text/plain", want: false},
		{name: "redirect", accept: "gzip", status: http.StatusFound, ctype: "text/html", want: false},
		{name: "not found page", accept: "gzip", status: http.StatusNotFound, ctype: "text/html; charset=utf-8", want: true},
		{name: "server error page", accept: "gzip", status: http.StatusInternalServerError, ctype: "text/html", want: true},
		{name: "no content", accept: "gzip", status: http.StatusNoContent, ctype: "text/html", want: false},
		{name: "created", accept: "gzip", status: http.StatusCreated, ctype: "text/html", want: true},
		{name: "small body", accept: "gzip", status: 200, ctype: "text/html", length: "100", want: false},
		{name: "large body", accept: "gzip", status: 200, ctype: "text/html", length: "5000", want: true},
		{name: "no-transform", accept: "gzip", status: 200, ctype: "text/plain", cache: "no-transform", want: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			method := c.method
			if method == "" {
				method = http.MethodGet
			}
			r := httptest.NewRequest(method, "/", nil)
			if c.accept != "" {
				r.Header.Set("Accept-Encoding", c.accept)
			}
			if c.rangeHd != "" {
				r.Header.Set("Range", c.rangeHd)
			}
			h := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
				if c.ctype != "" {
					rw.Header().Set("Content-Type", c.ctype)
				}
				if c.length != "" {
					rw.Header().Set("Content-Length", c.length)
				}
				if c.cache != "" {
					rw.Header().Set("Cache-Control", c.cache)
				}
				if c.encoded != "" {
					rw.Header().Set("Content-Encoding", c.encoded)
				}
				rw.WriteHeader(c.status)
				if method != http.MethodHead && c.status != http.StatusNoContent && c.status != http.StatusNotModified && c.status != http.StatusFound {
					_, _ = io.WriteString(rw, body)
				}
			})
			rec := serveWithCompression(t, r, h)

			gotEncoding := rec.Header().Get("Content-Encoding")
			if c.want && gotEncoding != "gzip" {
				t.Fatalf("Content-Encoding = %q, want gzip", gotEncoding)
			}
			if !c.want && gotEncoding == "gzip" {
				t.Fatalf("response was compressed but should not be")
			}
			if c.want {
				if !strings.Contains(strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding") {
					t.Fatalf("Vary does not name Accept-Encoding: %v", rec.Header().Values("Vary"))
				}
				if got := rec.Header().Get("Content-Length"); got != "" {
					t.Fatalf("Content-Length = %q on a compressed body", got)
				}
				zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
				if err != nil {
					t.Fatalf("body is not gzip: %v", err)
				}
				decoded, err := io.ReadAll(zr)
				if err != nil {
					t.Fatalf("read gzip body: %v", err)
				}
				if string(decoded) != body {
					t.Fatal("decompressed body differs from what the handler wrote")
				}
				return
			}
			bodiless := method == http.MethodHead || c.status == http.StatusNoContent || c.status == http.StatusNotModified || c.status == http.StatusFound
			if bodiless && rec.Body.Len() != 0 {
				t.Fatalf("response carries a %d-byte body it must not have", rec.Body.Len())
			}
			if !bodiless && rec.Body.String() != body {
				t.Fatalf("body was altered: %d bytes", rec.Body.Len())
			}
			if got := rec.Header().Get("Vary"); strings.Contains(got, "Accept-Encoding") {
				t.Fatalf("Vary names Accept-Encoding on an identity response: %q", got)
			}
		})
	}
}

// TestCompressionFlushes: a handler that streams (a log, a git side-band
// response) must reach the client as it writes, not when it finishes.
func TestCompressionFlushes(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	c := New(rec, r)
	handler := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(rw, "first\n")
		flusher, ok := rw.(http.Flusher)
		if !ok {
			t.Fatal("compressor does not implement http.Flusher")
		}
		flusher.Flush()
		if !rec.Flushed {
			t.Error("compressor did not flush the underlying writer")
		}
		_, _ = io.WriteString(rw, "second\n")
	})
	handler(c, r)
	c.Close()
	zr, err := gzip.NewReader(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatalf("body is not gzip: %v", err)
	}
	decoded, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read gzip body: %v", err)
	}
	if string(decoded) != "first\nsecond\n" {
		t.Fatalf("streamed body = %q", decoded)
	}
}

// TestWriterUnwraps: http.ResponseController reaches the real writer
// through Unwrap, so nothing in the chain needs its own accessor.
func TestWriterUnwraps(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	// One transparent wrapper, as the forge UI puts a status recorder between the
	// handler and the compressor.
	inner := wrapped{rec}
	c := New(inner, r)
	if got := c.Unwrap(); got != http.ResponseWriter(inner) {
		t.Fatalf("Unwrap = %T, want the wrapped writer", got)
	}
	// The controller finds the recorder's Flush only if Unwrap is honoured.
	if err := http.NewResponseController(c).Flush(); err != nil {
		t.Fatalf("ResponseController.Flush through the compressor: %v", err)
	}
}

// wrapped is the shape of every writer between a handler and the compressor:
// a ResponseWriter that forwards Header, Write and WriteHeader.
type wrapped struct{ http.ResponseWriter }

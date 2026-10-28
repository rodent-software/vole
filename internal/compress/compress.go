package compress

// Package compress gzips text responses.
//
// It is shared by the two HTTP surfaces that serve bytes: the forge UI (wrapped
// into its middleware, because it needs the writer inside its own panic and
// page-view bookkeeping) and hosted sites (wrapped once around the site
// dispatcher). One implementation so both answer the same negotiation and the
// same header rules.
//
// The web surface sends HTML, CSS, JavaScript and source blobs, all of which
// compress to a fraction of their size: the vendored Prism bundle alone is
// 545 KB and lands near 200 KB gzipped, and a rendered page about a fifth of its
// size. There is no brotli here on purpose — it would add a dependency for a few
// points of ratio, and Go's gzip needs none.
//
// The rules are narrow, because the same handler chain also streams git
// responses, release archives and LFS objects:
//
//   - only when the client sent `Accept-Encoding: gzip` with q > 0;
//   - only text-like content types, never a body that is already encoded;
//   - never a Range request (the compressed body has no meaningful ranges);
//   - never a body the handler has already sized below compressMinBytes;
//   - never a 1xx, 204, 206, 304 or redirect (nothing to gain, and 304 must
//     stay bodiless).
//
// The writer is transparent otherwise: it passes Header through, keeps Flush
// working for the streaming handlers, and exposes Unwrap so a handler can reach
// the underlying ResponseWriter.

import (
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
)

// compressMinBytes is the smallest declared body worth a gzip header and
// trailer. Below it the compressed form is usually larger than the source.
const compressMinBytes = 256

// Writer decides per response whether to gzip, and lazily starts the stream on
// the first write so a header-only response never opens one.
type Writer struct {
	rw          http.ResponseWriter
	r           *http.Request
	gz          *gzip.Writer
	status      int
	wroteHeader bool
	gzipping    bool
}

// New wraps rw for one request. The caller must Close it when the handler has
// returned; Handler does that for a whole handler tree.
func New(rw http.ResponseWriter, r *http.Request) *Writer {
	return &Writer{rw: rw, r: r}
}

// Handler wraps next so every response it writes is compressed by the rules in
// New. It is the whole of the site surface's compression support.
func Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w := New(rw, r)
		next.ServeHTTP(w, r)
		w.Close()
	})
}

func (c *Writer) Header() http.Header { return c.rw.Header() }

func (c *Writer) WriteHeader(status int) {
	if c.wroteHeader {
		return
	}
	c.wroteHeader = true
	c.status = status
	h := c.rw.Header()
	if c.acceptsGzip() && compressibleStatus(status) && compressibleHeader(h, c.r) {
		c.gzipping = true
		h.Set("Content-Encoding", "gzip")
		h.Del("Content-Length")
		h.Add("Vary", "Accept-Encoding")
	}
	c.rw.WriteHeader(status)
}

func (c *Writer) Write(b []byte) (int, error) {
	if !c.wroteHeader {
		c.WriteHeader(http.StatusOK)
	}
	if !c.gzipping {
		return c.rw.Write(b)
	}
	if c.gz == nil {
		c.gz = gzip.NewWriter(c.rw)
	}
	return c.gz.Write(b)
}

// Flush keeps streaming handlers working: the header is settled, the gzip
// buffer is emptied, and the underlying writer is flushed if it can be.
func (c *Writer) Flush() {
	if !c.wroteHeader {
		c.WriteHeader(http.StatusOK)
	}
	if c.gz != nil {
		_ = c.gz.Flush()
	}
	if f, ok := c.rw.(http.Flusher); ok {
		f.Flush()
	}
}

// Close finishes the gzip stream. It is called once by the middleware after the
// handler returns, never by a handler, but it is idempotent enough for the
// panic path that may have written nothing at all.
func (c *Writer) Close() {
	if c.gz != nil {
		_ = c.gz.Close()
		c.gz = nil
	}
}

func (c *Writer) Unwrap() http.ResponseWriter { return c.rw }

// acceptsGzip reports whether the client asked for gzip and would accept it:
// `gzip` with a q-value of zero is a refusal, not a request.
func (c *Writer) acceptsGzip() bool {
	if c.r.Method == http.MethodHead {
		return false
	}
	for _, part := range strings.Split(c.r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(params), "q="))
		if q == "" {
			return true
		}
		if v, err := strconv.ParseFloat(q, 64); err == nil {
			return v > 0
		}
		return true
	}
	return false
}

// compressibleStatus covers the bodies worth compressing: a rendered page, a
// fragment, and the styled error page. Redirects are a sentence, a 304 must stay
// bodiless, and a 206 is already a byte range.
func compressibleStatus(status int) bool {
	switch status {
	case http.StatusNoContent, http.StatusNotModified, http.StatusPartialContent:
		return false
	}
	return (status >= 200 && status < 300) || status >= 400
}

// compressibleHeader applies the remaining rules: a body that is already
// encoded stays as it is, a Range request is answered with bytes, and a body
// the handler already sized as tiny is not worth compressing.
func compressibleHeader(h http.Header, r *http.Request) bool {
	if h.Get("Content-Encoding") != "" || h.Get("Content-Range") != "" {
		return false
	}
	// A handler that promised exact bytes (a raw download with its Content-Length)
	// opts out with the standard directive rather than a private header.
	if strings.Contains(strings.ToLower(h.Get("Cache-Control")), "no-transform") {
		return false
	}
	if r.Header.Get("Range") != "" {
		return false
	}
	if n, err := strconv.Atoi(h.Get("Content-Length")); err == nil && n < compressMinBytes {
		return false
	}
	return compressibleType(h.Get("Content-Type"))
}

// compressibleType is the allow-list of types worth gzipping. Anything else —
// images, archives, packs, LFS objects, git protocol output — is already
// compressed or is a byte range where compression cannot help.
func compressibleType(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	switch ct {
	case "text/event-stream":
		return false
	case "image/svg+xml",
		"application/json",
		"application/javascript",
		"application/x-javascript",
		"application/xml",
		"application/xhtml+xml",
		"application/manifest+json",
		"application/rss+xml",
		"application/atom+xml":
		return true
	}
	return strings.HasPrefix(ct, "text/") ||
		strings.HasSuffix(ct, "+json") ||
		strings.HasSuffix(ct, "+xml")
}

package web

// The instance repository's static files. A theme's CSS, favicon and assets are
// served from /-/static/custom/ before the embedded set is consulted, so the URL
// namespace is one: a theme file never has to shadow a built-in path, and a miss
// is still the embedded 404.
//
// The response is keyed by the commit it came from: the URL carries ?v=<commit>,
// and the ETag is that commit. A push moves the commit and every custom URL with
// it, so a browser never has to revalidate a file that cannot have changed.

import (
	"bytes"
	"net/http"
	"path"
	"strings"
	"time"
)

const instanceAssetPrefix = "/-/static/custom/"

// Static serves the instance repository's files first, then the embedded assets.
func (w *Web) Static() http.Handler {
	embedded := Static()
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if w.serveInstanceAsset(rw, r) {
			return
		}
		embedded.ServeHTTP(rw, r)
	})
}

// serveInstanceAsset answers a request under /-/static/custom/ and reports whether
// it did. It never builds a filesystem path: the snapshot map is the whole
// lookup, so a traversal is simply a miss.
func (w *Web) serveInstanceAsset(rw http.ResponseWriter, r *http.Request) bool {
	if w.InstanceRepo == nil || !strings.HasPrefix(r.URL.Path, instanceAssetPrefix) {
		return false
	}
	snap := w.InstanceRepo.Current()
	if snap == nil {
		return false
	}
	rel := strings.TrimPrefix(r.URL.Path, instanceAssetPrefix)
	var body []byte
	switch {
	case rel == "profile/custom.css":
		body = snap.CSS
	case rel == "profile/favicon.svg":
		body = snap.Favicon
	case strings.HasPrefix(rel, "themes/") && strings.HasSuffix(rel, ".css"):
		id := strings.TrimSuffix(strings.TrimPrefix(rel, "themes/"), ".css")
		for _, t := range snap.Themes {
			if t.ID == id {
				body = t.CSS
				break
			}
		}
	case strings.HasPrefix(rel, "assets/"):
		if a, ok := snap.Assets[strings.TrimPrefix(rel, "assets/")]; ok {
			body = a.Body
		}
	}
	if len(body) == 0 {
		return false
	}
	v := snap.Commit
	if len(v) > 12 {
		v = v[:12]
	}
	rw.Header().Set("ETag", `"`+v+`"`)
	rw.Header().Set("Cache-Control", "no-cache")
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	if strings.HasSuffix(rel, ".svg") {
		// An SVG opened directly is a document, and a document can carry script.
		// The CSP makes it inert; as an <img> it renders normally.
		rw.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	}
	// ServeContent answers If-None-Match from the ETag and picks the content type
	// from the name; an unlisted file never gets this far.
	http.ServeContent(rw, r, path.Base(rel), time.Time{}, bytes.NewReader(body))
	return true
}

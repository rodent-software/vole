package server

// The two paths the forge serves that are not pages: a repository's Git
// transport at <name>.git/…, and the go command's module discovery probe on a
// module path. Both decide from the first path segment alone, so they run before
// the mux instead of as routes; a wildcard in a route fills a whole segment, and
// neither "<name>.git" nor a module path with a package suffix can be written as
// one.

import (
	"net/http"
	"path"
	"strings"

	"rodent.software/vole/server/githttp"
)

// forgeHandler is the mux with the non-page paths in front of it. It sits inside
// the web middleware, so the session, the security headers, the compressor and
// the page-view recorder behave exactly as they do for a page.
func (s *Server) forgeHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if s.gitTransport(rw, r) {
			return
		}
		if s.Web.GoModuleMeta(rw, r) {
			return
		}
		next.ServeHTTP(rw, r)
	})
}

// gitTransport serves a clone or fetch from <name>.git/…, the URL the clone
// menu and the go-import tag advertise. githttp.Route parses that shape; this
// only decides whether the request belongs to the transport or to the mux.
//
// LFS requests are left to the mux: a client asks <name>.git/info/lfs/…, and
// those handlers own the batch and object endpoints.
func (s *Server) gitTransport(rw http.ResponseWriter, r *http.Request) bool {
	if s.Proxy == nil || s.Cfg == nil || !s.Cfg.GitHTTP {
		return false
	}
	// An unclean path is the mux's business: it redirects to the cleaned one, and
	// the transport must not be the one place that skips that check.
	if path.Clean(r.URL.Path) != r.URL.Path {
		return false
	}
	_, rest, ok := githttp.Route(r.URL.Path)
	if !ok || rest == "" || strings.HasPrefix(rest, "info/lfs") {
		return false
	}
	s.Proxy.ServeHTTP(rw, r)
	return true
}

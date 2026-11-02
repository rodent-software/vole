package web

// Templates and static assets are embedded so an instance is still one file.
//
// Page templates are split by surface under templates/, one file per destination
// (issues.html, requests.html, code.html). A page that HTMX can replace in part
// keeps its fragments in the same file, so a fragment and the element it swaps
// are read together. Four files hold what more than one surface uses:
//
//   - chrome.html:     the document shell, global bar, repository header, error page
//   - components.html: the label/assignee token input, the commit list, the
//                      file tree, and the pager
//   - diff.html:       the diff table, including its inline review comments
//   - role-picker.html: the per-account role control the settings surfaces use
//
// All page templates are parsed into one namespace at startup (web.New), so a
// template name must be unique across the whole set: prefix a fragment with the
// surface it belongs to (issue_, request_, code_, review_) rather than naming it
// after the element it renders. A fragment that both surfaces render keeps the
// shared name instead (comment_thread, comment_card, tree_nodes, pager).
//
// Static assets are served from /static/ and never inlined into a template. The
// passkey script is a static asset too; it runs under the same CSP as the rest.
// theme.js is loaded before the stylesheet on purpose: it applies the saved
// Everforest variant, or the system light/dark medium default, to <html> before
// the first paint. The account page owns the picker.
//
// Scripts vendored beside the assets that load them: htmx.min.js is loaded by the
// Shell on every page; prism.min.js, prism-manifest.js and the grammars under
// prism-languages/ are loaded by prism-worker.js, which app.js starts only on a
// page with a blob to colour, and which imports a grammar only when a blob names
// that language; confetti.browser.js (canvas-confetti 1.9.3, ISC, see
// static/canvas-confetti.LICENSE) is fetched by app.js only on a page a landing
// redirected to, so the rest of the instance never pays for it;
// dicebear-avatars.min.js (DiceBear core 9.3.1, MIT, carrying Vole's own Landscape
// style, built from scripts/avatars-entry.js) is loaded on every page because a
// name can be anywhere, and app.js draws each avatar from the name in its data
// attribute.

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

// Static serves the embedded stylesheet, favicon, fonts, and scripts. Assets are
// compiled into the binary, so there is no directory to deploy beside it.
// Lexend and JetBrains Mono live under static/fonts with their OFL licenses.
//
// Each file carries a strong ETag derived from its bytes. An embedded file has
// no modification time, so without a validator a browser re-downloads the
// stylesheet and the Prism bundle on every code page; with one it revalidates
// for a 304. Cache-Control is no-cache rather than immutable because a URL does
// not change when the binary is upgraded.
func Static() http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	files := map[string]staticFile{}
	err = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(sub, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		files[p] = staticFile{body: body, etag: `"` + hex.EncodeToString(sum[:12]) + `"`}
		return nil
	})
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		f, ok := files[strings.TrimPrefix(r.URL.Path, "/static/")]
		if !ok {
			// No directory listing and no path traversal: the embedded set is the
			// whole surface, and a miss is a 404.
			http.NotFound(rw, r)
			return
		}
		rw.Header().Set("ETag", f.etag)
		rw.Header().Set("Cache-Control", "no-cache")
		// ServeContent answers If-None-Match from the ETag above and picks the
		// content type from the name.
		http.ServeContent(rw, r, path.Base(r.URL.Path), time.Time{}, bytes.NewReader(f.body))
	})
}

// staticFile is one embedded asset and the validator that names its bytes.
type staticFile struct {
	body []byte
	etag string
}

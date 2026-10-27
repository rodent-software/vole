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
//
// Two scripts are vendored beside the assets that load them. htmx.min.js is loaded
// by the shell on every page. confetti.browser.js (canvas-confetti 1.9.3, ISC, see
// static/canvas-confetti.LICENSE) is not: app.js fetches it only on a page that a
// landing redirected to, so the rest of the instance never pays for it.

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

// Static serves the embedded stylesheet, favicon, and small scripts. Assets are
// compiled into the binary, so there is no directory to deploy beside it.
func Static() http.Handler {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	return http.StripPrefix("/static/", http.FileServerFS(sub))
}

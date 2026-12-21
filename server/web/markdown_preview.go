package web

// Markdown preview for the browser editors. Preview is not a write: it renders
// the same untrusted text through the same goldmark/bluemonday boundary as the
// published page, and returns only that sanitised fragment. The form CSRF token
// and same-origin check are still required because the browser posts the text.

import (
	"net/http"
	"path"
	"strings"
)

// PreviewMarkdown answers POST /<name>/markdown/preview with the rendered,
// sanitised HTML for a form's markdown text. The optional base names an existing
// issue, change, or comment attachment directory so relative attachments/ links
// resolve in the preview just as they will once saved.
func (w *Web) PreviewMarkdown(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireHTMLUser(rw, r); !ok {
		return
	}
	if !w.readForm(rw, r, maxFormBody) {
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	base := strings.TrimSpace(r.PostFormValue("base"))
	if base != "" {
		// Only the repository's own attachment route can be a base; a clean
		// absolute path under this repository cannot turn a link off-origin.
		prefix := "/" + m.Name + "/"
		if !strings.HasPrefix(base, prefix) || path.Clean(base) != base ||
			strings.ContainsAny(base, "?#\r\n\t") || strings.Contains(base, "//") {
			base = ""
		}
	}
	body := w.renderMarkdownWithAttachments(m.Name, r.PostFormValue("body"), base)
	writeMarkdownPreview(rw, string(body))
}

// PreviewAccountBio answers POST /-/account/bio/preview with the same rendered,
// sanitized HTML a profile shows for the bio. It has no repository or
// attachments, but the CSRF and same-origin checks match the repository preview.
func (w *Web) PreviewAccountBio(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireHTMLUser(rw, r); !ok {
		return
	}
	if !w.readForm(rw, r, maxFormBody) {
		return
	}
	body := w.renderAccountBio(r.FormValue("body"))
	writeMarkdownPreview(rw, string(body))
}

func writeMarkdownPreview(rw http.ResponseWriter, body string) {
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-store")
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = rw.Write([]byte(body))
}

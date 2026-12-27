package web

import (
	"net/http"
	"strings"

	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/metadata"
)

// entityIDPath wraps a route whose path carries an issue or change-request id.
// A canonical full ULID goes straight to the handler. A unique ULID prefix is
// resolved through the index: a read redirects to the canonical full-ID URL,
// while a write continues with the canonical id in the path value so it mutates
// the entity the prefix names rather than a literal prefix path.
//
// A malformed, unknown or ambiguous prefix is a 404, and a prefix that resolves
// to the other kind is also a 404: `/changes/<issue-prefix>` never redirects to
// an issue page.
func (w *Web) entityIDPath(section, kind string, redirect bool, next http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		raw := r.PathValue("id")
		if voleid.Valid(raw) {
			next(rw, r)
			return
		}
		m, ok := w.open(rw, r)
		if !ok {
			return
		}
		if w.Index == nil {
			w.notFound(rw, r)
			return
		}
		if err := w.ensureIndex(memoOf(r), m); err != nil {
			w.serverError(rw, r, "index unavailable: "+err.Error())
			return
		}
		id, gotKind, ok := w.Index.EntityPrefix(m.ID, raw)
		if !ok || gotKind != kind {
			w.notFound(rw, r)
			return
		}
		if redirect {
			http.Redirect(rw, r, canonicalEntityTarget(r, section, id), http.StatusSeeOther)
			return
		}
		r.SetPathValue("id", id)
		next(rw, r)
	}
}

// canonicalEntityTarget replaces the id segment of the escaped request path
// with the full id while preserving any suffix (tab, attachment path) and the
// query string.
func canonicalEntityTarget(r *http.Request, section, id string) string {
	escaped := r.URL.EscapedPath()
	parts := strings.SplitN(strings.TrimPrefix(escaped, "/"), "/", 4)
	target := ""
	if len(parts) >= 3 && parts[1] == section {
		target = "/" + parts[0] + "/" + parts[1] + "/" + id
		if len(parts) == 4 {
			target += "/" + parts[3]
		}
	} else {
		target = "/" + section + "/" + id
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	return target
}

// The kind names match metadata.KindIssue and metadata.KindRequest; keeping
// these wrappers in the web package avoids spelling the constants at every
// route registration.
func (w *Web) IssueIDPath(redirect bool, next http.HandlerFunc) http.HandlerFunc {
	return w.entityIDPath("issues", metadata.KindIssue, redirect, next)
}

func (w *Web) ChangeIDPath(redirect bool, next http.HandlerFunc) http.HandlerFunc {
	return w.entityIDPath("changes", metadata.KindRequest, redirect, next)
}

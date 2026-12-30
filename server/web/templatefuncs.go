package web

// The functions a template may call. They are one list, registered as a set, so
// a template's vocabulary is finite and reviewable: nothing in a page reaches
// past these into the package.
//
// Two rules keep them honest. Nothing here authorizes anything — a template only
// renders what a handler already decided. And nothing here is allowed to fail:
// a template function has no error path, so a helper that cannot answer returns
// an empty string or a zero value.

import (
	"html/template"
	"net/url"
	"strings"

	"rodent.software/vole/forge/identity"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/internal/lang"
)

// templateFuncs is a method rather than a plain map because two helpers need the
// roster the Web holds. It is called once, in New, before the templates are
// parsed.
func (w *Web) templateFuncs() template.FuncMap {
	return template.FuncMap{
		// Formatting. `since` takes a Unix second so a template does not have to
		// convert; `short` and `bytes` are the same renderings the CLI uses.
		"since":    humanSince,
		"short":    format.SHA,
		"num":      numberLabel,
		"bytes":    format.Bytes,
		"duration": format.Duration,
		// runstatus is the stored status as a reader should see it. The value itself is
		// the key the gate and the list filters use.
		"runstatus": runStatusLabel,
		"credid":    identity.CredentialIDString,
		"shorten":   shortenMiddle,
		"inc":       func(i int) int { return i + 1 },
		"plural": func(n int, one, many string) string {
			if n == 1 {
				return one
			}
			return many
		},
		"join": strings.Join,
		// excerpt gives a reply composer one compact line of the comment it
		// answers without flattening the markdown source in the data itself.
		"excerpt": commentExcerpt,

		// Escaping. They are not interchangeable: `esc` escapes a whole value
		// (a ref or a query value, where a "/" becomes a segment separator),
		// while `pathurl` escapes a slash-separated path segment by segment and
		// keeps the separators. Using one where the other belongs produces a
		// link that looks right and resolves to the wrong object.
		"esc":      url.PathEscape,
		"pathurl":  pathURL,
		"urlquery": url.QueryEscape,

		// Chrome. `who` renders an account name and `user` the same name with the
		// profile it belongs to; `nav` is the repository header's data,
		// `icon`/`fileicon`/`fileclass` choose inline SVG and its colour.
		"who":       w.who,
		"user":      w.userRef,
		"nav":       w.repoNav,
		"icon":      icon,
		"fileicon":  fileIcon,
		"fileclass": lang.Class,

		// People. The two pickers are the only widgets a page builds from data
		// rather than a fragment.
		"tokenPicker": tokenPicker,
		"rolePicker":  newRolePicker,

		// Long-form writing. The editor's template data is built here so the
		// templates only pass the field's own facts.
		"mdEditor":      markdownEditor,
		"mdEditorLimit": markdownEditorLimit,

		// The file tree is recursive, so its context is built by a function:
		// a template cannot construct the struct it passes back into itself.
		"treeContext":       treeContext,
		"commitTreeContext": commitTreeContext,
		"pathjoin":          joinPath,
	}
}

// shortenMiddle is the compact form of a long identifier for a table cell. It
// keeps enough of both ends to recognise a key, while the full value remains in
// the title and the copy control.
func shortenMiddle(s string, head, tail int) string {
	if head < 0 {
		head = 0
	}
	if tail < 0 {
		tail = 0
	}
	if head == 0 && tail == 0 {
		return s
	}
	if len(s) <= head+tail+1 {
		return s
	}
	if head == 0 {
		return "…" + s[len(s)-tail:]
	}
	if tail == 0 {
		return s[:head] + "…"
	}
	return s[:head] + "…" + s[len(s)-tail:]
}

// commentExcerpt collapses whitespace and cuts prose to a short rune-bounded
// preview for the reply-context line.
func commentExcerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if n <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

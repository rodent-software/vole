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

	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/internal/lang"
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
		"credid":   identity.CredentialIDString,
		"inc":      func(i int) int { return i + 1 },
		"join":     strings.Join,

		// Escaping. They are not interchangeable: `esc` escapes a whole value
		// (a ref or a query value, where a "/" becomes a segment separator),
		// while `pathurl` escapes a slash-separated path segment by segment and
		// keeps the separators. Using one where the other belongs produces a
		// link that looks right and resolves to the wrong object.
		"esc":      url.PathEscape,
		"pathurl":  pathURL,
		"urlquery": url.QueryEscape,

		// Chrome. `who` renders an account name and `user` the same name with the
		// profile it belongs to. `avatar` is the face a name gets and `useravatar`
		// that face linked to the profile; `nav` is the repository header's data,
		// `icon`/`fileicon`/`fileclass` choose inline SVG and its colour.
		"who":        w.who,
		"user":       w.userRef,
		"avatar":     w.avatar,
		"useravatar": w.avatarUser,
		"avataronly": w.avatarOnly,
		"nav":        w.repoNav,
		"icon":       icon,
		"fileicon":   fileIcon,
		"fileclass":  lang.Class,

		// People. The two pickers are the only widgets a page builds from data
		// rather than a fragment.
		"tokenPicker": tokenPicker,
		"rolePicker":  newRolePicker,

		// The file tree is recursive, so its context is built by a function:
		// a template cannot construct the struct it passes back into itself.
		"treeContext":       treeContext,
		"commitTreeContext": commitTreeContext,
		"pathjoin":          joinPath,
	}
}

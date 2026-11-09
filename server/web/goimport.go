package web

// Go module metadata. The go command resolves an import path it does not already
// know by fetching https://<import-path>?go-get=1 and reading a
// <meta name="go-import"> tag, which names the version control system and the URL
// to clone (https://go.dev/ref/mod#vcs-find). Vole publishes a public repository
// as <host>/<name>, so `go get rodent.software/vole` finds the repository with
// nothing in front of the forge to serve the tag.

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"rodent.software/vole/forge/access"
)

// GoModuleMeta answers the go command's discovery probe. It is tried before the
// router (server/forgepaths.go), because a module path is not a page the forge
// serves: the first segment names a repository and any segments after it name
// packages inside it.
//
// Only a repository an anonymous reader can read answers. The tag itself is
// fetched without credentials — that is the protocol — so a tag for a private
// repository would confirm its existence to anyone who guessed the name. Those
// return 404 like every other private page, and a private module is fetched by
// its Git URL instead. See docs/go-modules.md.
//
// It reports whether it wrote a response; false falls through to the 404 the
// catch-all would have rendered anyway.
func (w *Web) GoModuleMeta(rw http.ResponseWriter, r *http.Request) bool {
	if r.URL.Query().Get("go-get") != "1" {
		return false
	}
	name, ok := moduleRepoName(r.URL.Path)
	if !ok {
		return false
	}
	m, err := w.repo(memoOf(r), name)
	if err != nil {
		return false
	}
	acl, err := m.ACL()
	if err != nil || !acl.Can("", access.Read) {
		return false
	}
	// The host comes from the canonical origin, never the request's Host header:
	// the import prefix decides which module path this instance claims, and a
	// header an attacker chose must not be able to claim it. The port is not part
	// of a module path, so only the host name is used.
	base, err := url.Parse(w.canonicalBase(r))
	if err != nil || base.Hostname() == "" {
		return false
	}
	prefix := base.Hostname() + "/" + name
	repoURL := w.cloneURL(r, name)

	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	fmt.Fprintf(rw, `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="go-import" content="%s git %s">
<title>%s</title>
</head>
<body>
<p>%s is a Go module served from <a href="%s">%s</a>.</p>
</body>
</html>
`,
		template.HTMLEscapeString(prefix),
		template.HTMLEscapeString(repoURL),
		template.HTMLEscapeString(prefix),
		template.HTMLEscapeString(prefix),
		template.HTMLEscapeString("/"+name),
		template.HTMLEscapeString(prefix),
	)
	return true
}

// moduleRepoName takes the repository from a discovery path. The first segment is
// the repository; anything after it is a package inside it, and the same tag
// answers for the whole prefix. A path with no segment names nothing.
func moduleRepoName(path string) (string, bool) {
	rest := strings.TrimPrefix(path, "/")
	if rest == "" {
		return "", false
	}
	name, _, _ := strings.Cut(rest, "/")
	if name == "" {
		return "", false
	}
	return name, true
}

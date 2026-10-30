package pages

import (
	"path"
	"strings"
	"testing"
)

// FuzzCleanPath drives the function that turns a request path into a path inside a
// published tree.
//
// What it must never do is hand back a path that climbs. The tree lookup itself
// cannot escape — a tree is a map of names, not a filesystem — but the result is
// also used to build links, cache keys, and the path in a log line, and a value
// with `..` in it is wrong in all three.
//
// dot segments are resolved rather than refused (`../../etc/passwd` becomes
// `etc/passwd`), which is why the properties are about the result and not about
// rejecting the input.
func FuzzCleanPath(f *testing.F) {
	for _, seed := range []string{
		"index.html",
		"docs/getting-started.md",
		"a/b/c/d.txt",
		"../../etc/passwd",
		"a/../../b",
		"./a/./b",
		"a//b",
		"/leading/slash",
		"trailing/slash/",
		"%2e%2e%2fetc%2fpasswd",
		"a\x00b",
		`a\b`,
		"..",
		".",
		"/",
		"",
		"a/b/../../../c",
		"....//....//x",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, requestPath string) {
		treePath, ok := cleanPath(requestPath)
		if !ok {
			return
		}
		if strings.HasPrefix(treePath, "/") || strings.HasSuffix(treePath, "/") {
			t.Fatalf("cleanPath(%q) = %q, which is not a relative tree path", requestPath, treePath)
		}
		if strings.ContainsAny(treePath, "\\\x00") {
			t.Fatalf("cleanPath(%q) = %q, which holds a separator the tree lookup cannot take", requestPath, treePath)
		}
		for _, segment := range strings.Split(treePath, "/") {
			if treePath == "" {
				break
			}
			if segment == "" || segment == "." || segment == ".." {
				t.Fatalf("cleanPath(%q) = %q, which holds the dot segment %q", requestPath, treePath, segment)
			}
		}
		// The result joined to a root stays under that root. This is the property
		// the segment check exists to guarantee, stated the way the caller uses it.
		joined := path.Join("/siteroot", treePath)
		if joined != "/siteroot" && !strings.HasPrefix(joined, "/siteroot/") {
			t.Fatalf("cleanPath(%q) = %q, which resolves to %q", requestPath, treePath, joined)
		}
		// Cleaning a cleaned path must not move it, or two requests for the same
		// page would produce two cache keys.
		again, ok := cleanPath(treePath)
		if !ok || again != treePath {
			t.Fatalf("cleanPath(%q) = %q, but cleaning that gives %q, %v", requestPath, treePath, again, ok)
		}
	})
}

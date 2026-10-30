package githttp

import (
	"strings"
	"testing"
)

// FuzzRoute drives the router that turns an anonymous request path into a
// repository name and the rest of the Git service path.
//
// The properties matter because the name is used as a name, not as a path: it is
// handed to the repository store, which must not be asked for a path that names
// two repositories or escapes upward. Route stops at the first slash, so the
// guarantee is structural, and the fuzzer's job is to show that it holds for
// every input rather than for the ones in the table.
func FuzzRoute(f *testing.F) {
	for _, seed := range []string{
		"/git/demo.git/info/refs",
		"/git/demo.git/git-upload-pack",
		"/git/demo.git/git-receive-pack",
		"/git/demo.git/",
		"/git/demo.git",
		"/git/.git/info/refs",
		"/git/demo/info/refs",
		"/git/demo.git/%2e%2e/info/refs",
		"/git/../demo.git/info/refs",
		"/git/a.git//info/refs",
		"git/demo.git/info/refs",
		"",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, path string) {
		name, rest, ok := Route(path)
		if !ok {
			return
		}
		if name == "" {
			t.Fatalf("Route(%q) accepted an empty repository name", path)
		}
		if strings.Contains(name, "/") {
			t.Fatalf("Route(%q) returned name %q, which names more than one path segment", path, name)
		}
		// The same request has to route the same way when it is written back out
		// from its own parts. That is what makes the split a route rather than a
		// prefix that happens to match once.
		name2, rest2, ok2 := Route("/git/" + name + ".git/" + rest)
		if !ok2 || name2 != name || rest2 != rest {
			t.Fatalf("Route(%q) = (%q, %q), but routing from those parts gives (%q, %q, %v)", path, name, rest, name2, rest2, ok2)
		}
	})
}

// FuzzIsPush drives the decision that separates a read from a write, which is the
// one call that decides whether a request is offered the receive path at all.
func FuzzIsPush(f *testing.F) {
	for _, seed := range []struct{ rest, query string }{
		{"info/refs", "service=git-receive-pack"},
		{"info/refs", "service=git-upload-pack"},
		{"info/refs", ""},
		{"info/refs", "service=git-receive-pack&version=1"},
		{"info/refs", "service=git-upload-pack&service=git-receive-pack"},
		{"git-receive-pack", ""},
		{"git-upload-pack", ""},
		{"", ""},
	} {
		f.Add(seed.rest, seed.query)
	}
	f.Fuzz(func(t *testing.T, rest, query string) {
		push := IsPush(rest, query)
		// A pair that names no service cannot change the answer, which is what makes
		// the query parsing safe to extend.
		if pushed := IsPush(rest, query+"&version=1"); pushed != push {
			t.Fatalf("IsPush(%q, %q) = %v, but adding an unrelated pair gives %v", rest, query, push, pushed)
		}
		// A receive-pack path is a write whatever the query says; the query only
		// matters for the advertisement.
		if strings.HasPrefix(rest, "git-receive-pack") && !push {
			t.Fatalf("IsPush(%q, %q) = false for a receive-pack path", rest, query)
		}
	})
}

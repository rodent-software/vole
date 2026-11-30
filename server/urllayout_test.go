package server_test

// A repository owns the root of the URL space: /<name> is its page and
// /<name>.git is its Git transport. The forge's own pages live under /-/, a
// prefix no repository name can start with, so the two never compete.

import (
	"net/http"
	"strings"
	"testing"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/repo"
)

func TestRepositoryOwnsTheRootOfTheURLSpace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	code, body := f.get("/" + f.repo)
	if code != http.StatusOK {
		t.Fatalf("/%s = %d", f.repo, code)
	}
	if !strings.Contains(body, f.repo) || !strings.Contains(body, `class="repohead"`) {
		t.Fatalf("/%s is not the repository page:\n%s", f.repo, body)
	}

	// The transport is the same name with .git, so the page a person opens and
	// the URL a clone uses agree.
	code, _ = f.get("/" + f.repo + ".git/info/refs?service=git-upload-pack")
	if code != http.StatusOK {
		t.Fatalf("/%s.git/info/refs = %d, want a clone advertisement", f.repo, code)
	}
	// A bare .git names no repository and is not a page either.
	if code, _ := f.get("/" + f.repo + ".git"); code != http.StatusNotFound {
		t.Fatalf("/%s.git = %d, want 404", f.repo, code)
	}

	// The forge's own pages answer under /-/.
	if code, _ := f.get("/-/healthz"); code != http.StatusOK {
		t.Fatalf("/-/healthz = %d", code)
	}
	if code, _ := f.get("/-/static/vole.css"); code != http.StatusOK {
		t.Fatalf("/-/static/vole.css = %d", code)
	}

	// The paths this layout replaced are gone rather than aliased.
	for _, path := range []string{
		"/r/" + f.repo,
		"/git/" + f.repo + ".git/info/refs?service=git-upload-pack",
		"/static/vole.css",
		"/u/" + f.ownerID,
		"/login",
	} {
		if code, _ := f.get(path); code != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", path, code)
		}
	}
}

// A repository named like a forge page is an ordinary repository: nothing has to
// avoid the forge's vocabulary, only the four root paths the forge keeps.
func TestRepositoryNameNeedNotAvoidTheForge(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	m, err := f.srv.Repos.Create("admin", repo.CreateOptions{Owner: f.ownerID, Description: "an ordinary repository"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
	f.publish("admin")

	code, body := f.get("/admin")
	if code != http.StatusOK {
		t.Fatalf("/admin = %d, want the repository page", code)
	}
	if !strings.Contains(body, "an ordinary repository") {
		t.Fatalf("/admin is not the repository:\n%s", body)
	}
	// The forge's own surface is still its own URL.
	if code, _ := f.get("/-/u/" + f.ownerID); code != http.StatusOK {
		t.Fatalf("/-/u/%s = %d", f.ownerID, code)
	}
}

// With the anonymous transport off, <name>.git is not a transport at all; the
// path falls through to the router and answers like any unknown URL.
func TestGitTransportIsAbsentWhenGitHTTPIsOff(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.GitHTTP = false })
	f.publish(f.repo)
	for _, path := range []string{
		"/" + f.repo + ".git/info/refs?service=git-upload-pack",
		"/" + f.repo + ".git/git-upload-pack",
	} {
		if code, _ := f.get(path); code != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", path, code)
		}
	}
}

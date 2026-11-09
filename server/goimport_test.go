package server_test

// A repository is a Go module without a vanity service: the go command's
// discovery probe at <host>/<repository> gets a go-import tag naming the Git
// transport, and nothing in front of the forge has to serve it.

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"rodent.software/vole/forge/config"
)

func TestPublicRepositoryServesGoImportMetadata(t *testing.T) {
	t.Parallel()
	const site = "https://forge.example.com"
	f := newFixtureWith(t, func(c *config.Config) { c.PublicURL = site })
	f.publish(f.repo)

	tag := fmt.Sprintf(`<meta name="go-import" content="forge.example.com/%s git %s/%s.git">`, f.repo, site, f.repo)
	for _, path := range []string{
		"/" + f.repo + "?go-get=1",
		// A package inside the module asks at its own path first; the same tag
		// answers for the whole prefix, which is what makes one lookup enough.
		"/" + f.repo + "/server/web?go-get=1",
		"/" + f.repo + "/?go-get=1",
	} {
		code, body := f.get(path)
		if code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", path, code)
		}
		if !strings.Contains(body, tag) {
			t.Fatalf("%s does not carry the go-import tag:\n%s", path, body)
		}
	}

	// The tag is HTML the go command parses, and nothing else is.
	resp, err := http.Get(f.http.URL + "/" + f.repo + "?go-get=1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content type = %q, want HTML", ct)
	}

	// Without the probe the path is the repository page: the module path and the
	// page a person opens are the same URL.
	for _, path := range []string{"/" + f.repo, "/" + f.repo + "?go-get=0"} {
		if code, _ := f.get(path); code != http.StatusOK {
			t.Fatalf("%s = %d, want the repository page", path, code)
		}
	}
}

// The tag is fetched without credentials, so answering for a private repository
// would confirm its existence to anyone who guessed the name.
func TestPrivateRepositoryDoesNotAdvertiseAGoModule(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if code, _ := f.get("/" + f.repo + "?go-get=1"); code != http.StatusNotFound {
		t.Fatalf("private repository answered the discovery probe: %d", code)
	}
}

// Nothing names a repository, so nothing is answered. An unknown name is a 404
// like every other unknown path.
func TestGoImportIgnoresPathsThatNameNoRepository(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	for _, path := range []string{
		"/no-such-repository?go-get=1",
		"/no-such-repository/pkg?go-get=1",
	} {
		if code, _ := f.get(path); code != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", path, code)
		}
	}
}

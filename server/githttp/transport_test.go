package githttp

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
)

func TestRoute(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		path, name, rest string
		ok               bool
	}{
		{"/git/demo.git/info/refs", "demo", "info/refs", true},
		{"/git/demo.git/git-upload-pack", "demo", "git-upload-pack", true},
		// Found by FuzzRoute: an empty name used to pass, and only the store
		// refused it.
		{"/git/.git/info/refs", "", "", false},
		{"/git/demo/info/refs", "", "", false},
		{"/other/demo.git/info/refs", "", "", false},
	} {
		name, rest, ok := Route(c.path)
		if ok != c.ok || name != c.name || rest != c.rest {
			t.Errorf("Route(%q)=(%q,%q,%v) want (%q,%q,%v)", c.path, name, rest, ok, c.name, c.rest, c.ok)
		}
	}
}

func TestIsPush(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		rest, query string
		want        bool
	}{
		{"info/refs", "service=git-receive-pack", true},
		{"info/refs", "service=git-upload-pack", false},
		{"git-receive-pack", "", true},
		{"git-upload-pack", "", false},
	} {
		if got := IsPush(c.rest, c.query); got != c.want {
			t.Errorf("IsPush(%q,%q)=%v want %v", c.rest, c.query, got, c.want)
		}
	}
}

// makeRepo creates a repo with one commit and returns its name.
func makeRepo(t *testing.T, root string, public bool, acls *access.Store) string {
	t.Helper()
	st := repo.New(root, "/bin/true", acls)
	m, err := st.Create("demo", "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	g := git.Open(m.Dir)
	blob, err := g.HashObject([]byte("hello\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: "readme.md"}})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(tree, "", "init")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef("refs/heads/main", commit); err != nil {
		t.Fatal(err)
	}
	if public {
		a, err := m.ACL()
		if err != nil {
			t.Fatal(err)
		}
		a.Default = "read"
		if err := m.SetACL(a, "test"); err != nil {
			t.Fatal(err)
		}
	}
	return m.Name
}

func newProxy(t *testing.T, public bool) *Proxy {
	t.Helper()
	root := filepath.Join(t.TempDir(), "repos")
	// The creator and the proxy are two Store values over one root, so they have to
	// share the database the rules were written to.
	acls, err := access.Open(filepath.Join(filepath.Dir(root), "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(filepath.Dir(root), "audit.log")
	t.Cleanup(func() { acls.Close() })
	makeRepo(t, root, public, acls)
	st := repo.New(root, "/bin/true", acls)
	return New(Config{
		Root: root,
		Open: st.Open,
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func TestPrivateRepoIs404(t *testing.T) {
	t.Parallel()
	p := newProxy(t, false)
	req := httptest.NewRequest(http.MethodGet, "/git/demo.git/info/refs?service=git-upload-pack", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("private repo answered %d, want 404 (403 would confirm it exists)", rec.Code)
	}
}

func TestPublicRepoServesUploadPack(t *testing.T) {
	t.Parallel()
	p := newProxy(t, true)
	req := httptest.NewRequest(http.MethodGet, "/git/demo.git/info/refs?service=git-upload-pack", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "refs/heads/main") {
		t.Fatalf("advertisement missing refs: %q", rec.Body.String())
	}
}

func TestPushOverHTTPRefused(t *testing.T) {
	t.Parallel()
	p := newProxy(t, true)
	for _, target := range []string{
		"/git/demo.git/info/refs?service=git-receive-pack",
		"/git/demo.git/git-receive-pack",
	} {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader("x"))
		req.ContentLength = 1
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403", target, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "SSH") {
			t.Fatalf("%s: message should point at SSH: %s", target, rec.Body.String())
		}
	}
	if got := p.Stats()["push_attempts"]; got != 2 {
		t.Fatalf("push_attempts = %d, want 2", got)
	}
}

func TestChunkedReadBodyRefused(t *testing.T) {
	t.Parallel()
	p := newProxy(t, true)
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-upload-pack", strings.NewReader("want x"))
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusLengthRequired {
		t.Fatalf("status = %d, want 411", rec.Code)
	}
}

func TestDumbHTTPRefused(t *testing.T) {
	t.Parallel()
	p := newProxy(t, true)
	for _, target := range []string{"/git/demo.git/HEAD", "/git/demo.git/objects/info/packs"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		p.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", target, rec.Code)
		}
	}
}

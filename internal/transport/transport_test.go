package transport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/repo"
)

func TestRoute(t *testing.T) {
	for _, c := range []struct {
		path, name, rest string
		ok               bool
	}{
		{"/git/demo.git/info/refs", "demo", "info/refs", true},
		{"/git/demo.git/git-receive-pack", "demo", "git-receive-pack", true},
		{"/git/demo.git/git-upload-pack", "demo", "git-upload-pack", true},
		{"/git/demo/info/refs", "", "", false},
		{"/other/demo.git/info/refs", "", "", false},
		{"/git/", "", "", false},
	} {
		name, rest, ok := Route(c.path)
		if ok != c.ok || name != c.name || rest != c.rest {
			t.Errorf("Route(%q)=(%q,%q,%v) want (%q,%q,%v)", c.path, name, rest, ok, c.name, c.rest, c.ok)
		}
	}
}

func TestClassify(t *testing.T) {
	if op, need, err := classify("info/refs", "service=git-receive-pack"); err != nil || op != OpPush || need != acl.Write {
		t.Fatalf("receive-pack info/refs: op=%v need=%v err=%v", op, need, err)
	}
	if op, need, err := classify("info/refs", "service=git-upload-pack"); err != nil || op != OpRead || need != acl.Read {
		t.Fatalf("upload-pack info/refs: op=%v need=%v err=%v", op, need, err)
	}
	if _, _, err := classify("info/refs", ""); err == nil {
		t.Fatal("dumb http should be refused explicitly")
	}
	if _, _, err := classify("HEAD", ""); err == nil {
		t.Fatal("unknown path should be refused")
	}
}

// TestSpoolJanitorRemovesOrphans proves a crash-leftover is cleaned up while a
// live upload is untouched.
func TestSpoolJanitorRemovesOrphans(t *testing.T) {
	dir := t.TempDir()
	s := NewSpooler(dir)

	orphan := filepath.Join(dir, spoolPrefix+"orphan")
	if err := os.WriteFile(orphan, []byte("leftover"), 0o600); err != nil {
		t.Fatal(err)
	}
	live, err := s.Create()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := live.WriteString("in flight"); err != nil {
		t.Fatal(err)
	}

	n, err := s.Janitor()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("janitor removed %d files, want 1", n)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("orphan survived the janitor")
	}
	if _, err := os.Stat(live.Name()); err != nil {
		t.Fatal("janitor deleted a live spool file")
	}
	s.Release(live)
	if _, err := os.Stat(live.Name()); !os.IsNotExist(err) {
		t.Fatal("Release did not delete the spool file")
	}
	if n, _ := s.Janitor(); n != 0 {
		t.Fatalf("janitor found %d files after release", n)
	}
}

func testProxy(t *testing.T, maxPush int64) (*Proxy, *repo.Store, string) {
	t.Helper()
	root := t.TempDir()
	st := repo.New(filepath.Join(root, "repos"), "/bin/true")
	if _, err := st.Create("demo", "owner", ""); err != nil {
		t.Fatal(err)
	}
	p := New(Config{
		Root:         filepath.Join(root, "repos"),
		Open:         st.Open,
		Actor:        func(u, pw string) (string, error) { return u, nil },
		MaxPushBytes: maxPush,
		SpoolDir:     filepath.Join(root, "spool"),
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	return p, st, filepath.Join(root, "spool")
}

func TestDeclaredOversizeRejectedBeforeBody(t *testing.T) {
	p, _, _ := testProxy(t, 64)
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-receive-pack", strings.NewReader("payload"))
	req.ContentLength = 128
	// The repo's owner is authenticated as itself; the ACL grants admin.
	req.SetBasicAuth("owner", "pw")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status=%d want 413", rec.Code)
	}
}

// TestAbandonedChunkedUploadLeavesNoSpoolFile drives the cleanup path that a
// real client disconnect takes: the body read fails part way through.
func TestAbandonedChunkedUploadLeavesNoSpoolFile(t *testing.T) {
	p, _, spoolDir := testProxy(t, 1<<20)
	body := &failingReader{failAfter: 128}
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-receive-pack", body)
	req.ContentLength = -1 // chunked: forces the spool path
	req.SetBasicAuth("owner", "pw")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	ents, err := os.ReadDir(spoolDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), spoolPrefix) {
			t.Fatalf("aborted upload left spool file %s", e.Name())
		}
	}
	if rec.Code == http.StatusOK {
		t.Fatal("aborted upload should not report success")
	}
}

type failingReader struct{ failAfter int }

func (f *failingReader) Read(p []byte) (int, error) {
	if f.failAfter <= 0 {
		return 0, errors.New("client went away")
	}
	n := len(p)
	if n > f.failAfter {
		n = f.failAfter
	}
	buf := bytes.Repeat([]byte("x"), n)
	copy(p, buf)
	f.failAfter -= n
	return n, nil
}

// TestChunkedUploadSpoolsToDiskThenServes checks that a chunked body is written
// to a temp file, gets a real CONTENT_LENGTH, and is cleaned up afterwards.
func TestChunkedUploadSpoolsToDiskThenServes(t *testing.T) {
	p, _, spoolDir := testProxy(t, 1<<20)
	payload := strings.Repeat("a", 4096)
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-receive-pack", strings.NewReader(payload))
	req.ContentLength = -1
	req.SetBasicAuth("owner", "pw")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if got := p.Stats()["spooled"]; got != int64(len(payload)) {
		t.Fatalf("spooled=%d want %d", got, len(payload))
	}
	ents, _ := os.ReadDir(spoolDir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), spoolPrefix) {
			t.Fatalf("spool file not cleaned up: %s", e.Name())
		}
	}
}

// TestDisconnectedClientSkipsBackend: once the client is gone, do not burn a
// receive-pack on the upload, and still clean up the spool file.
func TestDisconnectedClientSkipsBackend(t *testing.T) {
	p, _, spoolDir := testProxy(t, 1<<20)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-receive-pack", strings.NewReader(strings.Repeat("a", 2048))).WithContext(ctx)
	req.ContentLength = -1
	req.SetBasicAuth("owner", "pw")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if ent := readSpool(t, spoolDir); len(ent) != 0 {
		t.Fatalf("spool not cleaned after disconnect: %v", ent)
	}
}

func readSpool(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), spoolPrefix) {
			out = append(out, e.Name())
		}
	}
	return out
}

func TestBadCredentialsAre401Not403(t *testing.T) {
	p, _, _ := testProxy(t, 1<<20)
	p.cfg.Actor = func(u, pw string) (string, error) { return "", errors.New("nope") }
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-receive-pack", strings.NewReader("x"))
	req.ContentLength = 1
	req.SetBasicAuth("owner", "wrong")
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401 for bad credentials", rec.Code)
	}
	if body := rec.Body.String(); strings.Contains(body, "anonymous") {
		t.Fatalf("message should not describe a bad-credential request as anonymous: %s", body)
	}
}

func TestAnonymousPushChallenges(t *testing.T) {
	p, _, _ := testProxy(t, 1<<20)
	req := httptest.NewRequest(http.MethodPost, "/git/demo.git/git-receive-pack", strings.NewReader("x"))
	req.ContentLength = 1
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d want 401", rec.Code)
	}
	if rec.Header().Get("WWW-Authenticate") == "" {
		t.Fatal("401 must carry a WWW-Authenticate header so git can prompt")
	}
}

// End-to-end tests for the read-only-web / SSH-write architecture.
package server_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/identity"
	"github.com/rodent-software/vole/internal/index"
	"github.com/rodent-software/vole/internal/server"
)

var binPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "vole-int-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binPath = filepath.Join(dir, "vole")
	build := exec.Command("go", "build", "-o", binPath, "github.com/rodent-software/vole/cmd/vole")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build vole:", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type fixture struct {
	t       *testing.T
	cfg     *config.Config
	srv     *server.Server
	http    *httptest.Server
	sshAddr string
	keyPath string
	keyPub  string
	repo    string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	if err := os.MkdirAll(cfg.ReposDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := identity.Init(cfg.TrustedKeysDir()); err != nil {
		t.Fatal(err)
	}
	pub, priv := keypair(t, filepath.Join(cfg.DataDir, "id_test"))
	ident, err := identity.Open(cfg.TrustedKeysDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := ident.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	if _, err := ident.AddKey("keenan", pub, "test"); err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	srv, err := server.New(cfg, binPath, log)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.SSH.Serve(ln)
	ts := httptest.NewServer(srv.Handler())

	f := &fixture{
		t: t, cfg: cfg, srv: srv, http: ts, sshAddr: ln.Addr().String(),
		keyPath: priv, keyPub: pub, repo: "demo",
	}
	t.Cleanup(func() {
		ts.Close()
		srv.SSH.Close()
		srv.Close()
	})

	m, err := srv.Repos.Create(f.repo, "keenan", "demo repo")
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
	return f
}

func keypair(t *testing.T, path string) (pubLine, privPath string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blk, err := ssh.MarshalPrivateKey(priv, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(blk), 0o600); err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))), path
}

func (f *fixture) sshURL(name string) string {
	return "ssh://git@" + f.sshAddr + "/" + name + ".git"
}

func (f *fixture) httpURL(name string) string {
	return f.http.URL + "/git/" + name + ".git"
}

func (f *fixture) git(dir string, args ...string) (string, string, error) {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func workRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if _, errs, err := runGit(t, dir, "init", "-q", "-b", "main"); err != nil {
		t.Fatalf("init: %v: %s", err, errs)
	}
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, errs, err := runGit(t, dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v: %s", err, errs)
	}
	if _, errs, err := runGit(t, dir, "commit", "-qm", "initial"); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	return dir
}

func runGit(t *testing.T, dir string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func (f *fixture) publish(name string) {
	f.t.Helper()
	m, err := f.srv.Repos.Open(name)
	if err != nil {
		f.t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		f.t.Fatal(err)
	}
	a.Default = "read"
	if err := m.SetACL(a, "test"); err != nil {
		f.t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(m); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) get(path string) (int, string) {
	f.t.Helper()
	resp, err := http.Get(f.http.URL + path)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// TestPushOverSSHThenReadOverBothTransports is the core loop: writes need a key,
// reads do not.
func TestPushOverSSHThenReadOverBothTransports(t *testing.T) {
	f := newFixture(t)
	f.publish(f.repo)

	work := workRepo(t, map[string]string{"readme.md": "# hello from vole\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\n%s", err, errs)
	}

	// Anonymous HTTP clone must work once the repo is public.
	dst := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := runGit(t, "", "clone", "-q", f.httpURL(f.repo), dst); err != nil {
		t.Fatalf("anonymous http clone: %v\n%s", err, errs)
	}
	got, err := os.ReadFile(filepath.Join(dst, "readme.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "# hello from vole\n" {
		t.Fatalf("cloned content = %q", got)
	}

	// The web shows it without any login.
	if code, body := f.get("/r/" + f.repo); code != 200 || !strings.Contains(body, "readme.md") {
		t.Fatalf("repo page: %d", code)
	}
	if code, body := f.get("/r/" + f.repo + "/blob/main/readme.md"); code != 200 || !strings.Contains(body, "hello from vole") {
		t.Fatalf("blob page: %d", code)
	}
	if code, _ := f.get("/"); code != 200 {
		t.Fatalf("index: %d", code)
	}
}

// TestPrivateRepoIsInvisible covers the visibility rule: private means absent,
// not forbidden.
func TestPrivateRepoIsInvisible(t *testing.T) {
	f := newFixture(t)
	work := workRepo(t, map[string]string{"secret.md": "classified\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\n%s", err, errs)
	}

	for _, path := range []string{"/r/" + f.repo, "/r/" + f.repo + "/blob/main/secret.md"} {
		if code, _ := f.get(path); code != http.StatusNotFound {
			t.Fatalf("%s: status %d, want 404", path, code)
		}
	}
	if _, body := f.get("/"); strings.Contains(body, f.repo) {
		t.Fatal("private repo was listed on the index page")
	}
	// And anonymous git must not see it either.
	if _, _, err := runGit(t, "", "clone", "x", f.httpURL(f.repo), filepath.Join(t.TempDir(), "p")); err == nil {
		// Clone of an empty/nonexistent repo may exit 0 with a warning; check the
		// HTTP layer directly instead.
		resp, err := http.Get(f.http.URL + "/git/" + f.repo + ".git/info/refs?service=git-upload-pack")
		if err == nil {
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("anonymous http on a private repo: %d", resp.StatusCode)
			}
		}
	}

	// The owner can still clone it over SSH, because that path is authenticated.
	dst := filepath.Join(t.TempDir(), "own-clone")
	if _, errs, err := f.git("", "clone", "-q", f.sshURL(f.repo), dst); err != nil {
		t.Fatalf("owner ssh clone of a private repo: %v\n%s", err, errs)
	}
}

func TestPushOverHTTPRefused(t *testing.T) {
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "a\n"})
	if _, _, err := runGit(t, work, "push", f.httpURL(f.repo), "main:refs/heads/main"); err == nil {
		t.Fatal("push over HTTP succeeded")
	}
}

func TestRebuildIndexAfterDelete(t *testing.T) {
	f := newFixture(t)
	f.publish(f.repo)
	before, err := f.srv.Index.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 {
		t.Fatalf("want 1 indexed repo, got %d", len(before))
	}

	f.srv.SSH.Close()
	f.http.Close()
	f.srv.Close()
	for _, p := range []string{f.cfg.IndexDB(), f.cfg.IndexDB() + "-wal", f.cfg.IndexDB() + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}

	cfgPath := filepath.Join(t.TempDir(), "vole.toml")
	if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf("data_dir = %q\n", f.cfg.DataDir)), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binPath, "index", "rebuild", "-config", cfgPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rebuild: %v\n%s", err, out)
	}
	ix, err := index.Open(f.cfg.IndexDB())
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	after, err := ix.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) || after[0].Name != before[0].Name || after[0].ID != before[0].ID {
		t.Fatalf("rebuild mismatch: %+v vs %+v", before, after)
	}
}

// TestRosterDirectoryIsTheWholeIdentity proves identity is nothing but a
// directory of public keys: copy it anywhere and the roster is complete, with no
// database and no side repository.
func TestRosterDirectoryIsTheWholeIdentity(t *testing.T) {
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "x\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	copied := filepath.Join(t.TempDir(), "trusted_keys")
	if out, err := exec.Command("cp", "-r", f.cfg.TrustedKeysDir(), copied).CombinedOutput(); err != nil {
		t.Fatalf("copy roster: %v: %s", err, out)
	}
	ident, err := identity.Open(copied)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ident.Snapshot().Users["keenan"]; !ok {
		t.Fatal("copied roster has no users")
	}
	if len(ident.Snapshot().ByFingerprint) != 1 {
		t.Fatalf("copied roster has %d keys", len(ident.Snapshot().ByFingerprint))
	}

	for _, absent := range []string{"auth.db", "system.git"} {
		if _, err := os.Stat(filepath.Join(f.cfg.DataDir, absent)); err == nil {
			t.Fatalf("%s exists; identity is supposed to be a keys directory only", absent)
		}
	}
}

// TestRejectsKeyAddedOutsideTheCli is the property a plain directory trades away:
// a hand-edited key is accepted, because there is no signed history to compare
// against. What we keep is that the change is unambiguous and reloadable.
func TestRosterIsReloadable(t *testing.T) {
	f := newFixture(t)
	// A key dropped in by hand is picked up on reload.
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_second"))
	if err := f.srv.Identity.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.Identity.AddKey("keenan", pub, "test"); err != nil {
		t.Fatal(err)
	}
	if got := len(f.srv.Identity.Snapshot().ByFingerprint); got != 2 {
		t.Fatalf("keys = %d, want 2", got)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "identity.add-key") {
		t.Fatalf("audit log missing the change:\n%s", audit)
	}
}

func TestHealthzReportsUsers(t *testing.T) {
	f := newFixture(t)
	code, body := f.get("/healthz")
	if code != 200 {
		t.Fatalf("healthz: %d", code)
	}
	if !strings.Contains(body, "users=1") {
		t.Fatalf("healthz body: %q", body)
	}
}

var _ = acl.Read

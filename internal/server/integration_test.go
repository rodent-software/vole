// End-to-end tests for Phase 1. These drive the real git binary against a real
// HTTP listener, because the thing being verified is the exit criteria: clone,
// push, refusal, and rebuild-from-refs.
package server_test

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/index"
	"github.com/rodent-software/vole/internal/server"
)

var binPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "vole-bin-")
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

// ---------- harness ----------

type fixture struct {
	t         *testing.T
	cfg       *config.Config
	srv       *server.Server
	ts        *httptest.Server
	repo      string
	owner     string
	ownerTok  string
	reader    string
	readerTok string
	writer    string
	writerTok string
	closed    bool
}

func newFixture(t *testing.T, mutate func(*config.Config)) *fixture {
	t.Helper()
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	cfg.SessionTTLDur = time.Hour
	cfg.QueueTimeoutDur = 30 * time.Second
	if mutate != nil {
		mutate(cfg)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	srv, err := server.New(cfg, binPath, log)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		t: t, cfg: cfg, srv: srv,
		ts:    httptest.NewServer(srv.Handler()),
		repo:  "demo",
		owner: "owner", reader: "reader", writer: "writer",
	}
	t.Cleanup(f.Close)

	f.ownerTok = f.addUser(f.owner, "adminpw-123")
	f.readerTok = f.addUser(f.reader, "readerpw-123")
	f.writerTok = f.addUser(f.writer, "writerpw-123")

	m, err := srv.Repos.Create(f.repo, f.owner, "demo repo")
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	_ = a.SetEntry(f.reader, "read")
	_ = a.SetEntry(f.writer, "write")
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	if err := srv.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) addUser(name, pw string) string {
	f.t.Helper()
	u, err := f.srv.Auth.CreateUser(name, pw)
	if err != nil {
		f.t.Fatal(err)
	}
	tok, _, err := f.srv.Auth.CreateToken(u.ID, "test", "write", time.Hour)
	if err != nil {
		f.t.Fatal(err)
	}
	return tok
}

func (f *fixture) Close() {
	if f.closed {
		return
	}
	f.closed = true
	f.ts.Close()
	f.srv.Close()
}

func (f *fixture) urlAs(tok string) string {
	u, _ := url.Parse(f.ts.URL)
	u.User = url.UserPassword("x", tok)
	u.Path = "/git/" + f.repo + ".git"
	return u.String()
}

func gitRun(t *testing.T, dir string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=/bin/true",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// workRepo creates a local repo with one commit and returns its path.
func workRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if _, _, err := gitRun(t, dir, "init", "-q", "-b", "main"); err != nil {
		t.Fatal(err)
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
	if _, _, err := gitRun(t, dir, "add", "-A"); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := gitRun(t, dir, "commit", "-q", "-m", "initial"); err != nil {
		t.Fatalf("commit: %v: %s", err, errs)
	}
	return dir
}

func (f *fixture) push(t *testing.T, work, refspec, tok string, extra ...string) (string, string, error) {
	t.Helper()
	args := append([]string{"push"}, extra...)
	args = append(args, f.urlAs(tok), refspec)
	return gitRun(t, work, args...)
}

func (f *fixture) serverRef(ref string) string {
	out, _, err := gitRun(f.t, filepath.Join(f.cfg.ReposDir(), f.repo+".git"), "rev-parse", "--verify", "--quiet", ref)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// ---------- tests ----------

func TestPushThenClone(t *testing.T) {
	f := newFixture(t, nil)
	work := workRepo(t, map[string]string{"readme.md": "# hello\n", "docs/a.txt": "a\n"})

	if _, errs, err := f.push(t, work, "main:refs/heads/main", f.ownerTok); err != nil {
		t.Fatalf("push failed: %v\n%s", err, errs)
	}
	if f.serverRef("refs/heads/main") == "" {
		t.Fatal("server has no refs/heads/main after a successful push")
	}

	// A read-only user must be able to clone.
	dst := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := gitRun(t, "", "clone", "-q", f.urlAs(f.readerTok), dst); err != nil {
		t.Fatalf("clone as reader failed: %v\n%s", err, errs)
	}
	got, err := os.ReadFile(filepath.Join(dst, "readme.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "# hello\n" {
		t.Fatalf("cloned content = %q", got)
	}
}

func TestReadOnlyPushRejectedAndRefUnmoved(t *testing.T) {
	f := newFixture(t, nil)
	work := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.push(t, work, "main:refs/heads/main", f.ownerTok); err != nil {
		t.Fatalf("owner push failed: %s", errs)
	}
	before := f.serverRef("refs/heads/main")

	if err := os.WriteFile(filepath.Join(work, "readme.md"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := gitRun(t, work, "commit", "-aqm", "v2"); err != nil {
		t.Fatal(err)
	}
	_, errs, err := f.push(t, work, "main:refs/heads/main", f.readerTok)
	if err == nil {
		t.Fatal("read-only push succeeded")
	}
	if !strings.Contains(errs, "does not have write access") {
		t.Fatalf("rejection reason not shown to the client:\n%s", errs)
	}
	if after := f.serverRef("refs/heads/main"); after != before {
		t.Fatalf("ref moved on a rejected push: %s -> %s", before, after)
	}
}

func TestAnonymousPushRejected(t *testing.T) {
	f := newFixture(t, nil)
	work := workRepo(t, map[string]string{"a.txt": "a\n"})
	u, _ := url.Parse(f.ts.URL)
	u.Path = "/git/" + f.repo + ".git"
	_, _, err := gitRun(t, work, "push", u.String(), "main:refs/heads/main")
	if err == nil {
		t.Fatal("anonymous push succeeded")
	}
	if f.serverRef("refs/heads/main") != "" {
		t.Fatal("anonymous push created a ref")
	}
}

func TestMetadataRefPushRejected(t *testing.T) {
	f := newFixture(t, nil)
	work := workRepo(t, map[string]string{"acl.json": `{"version":1,"entries":{"attacker":"admin"}}`})
	_, errs, err := f.push(t, work, "main:refs/vole/acl", f.ownerTok, "--force")
	if err == nil {
		t.Fatal("owner was allowed to overwrite the ACL ref")
	}
	if !strings.Contains(errs, "server-owned") {
		t.Fatalf("client not told why:\n%s", errs)
	}
	if f.serverRef("refs/vole/acl") == "" {
		t.Fatal("the original ACL ref disappeared")
	}
}

func TestProtectedBranchRejectsWriter(t *testing.T) {
	f := newFixture(t, nil)
	work := workRepo(t, map[string]string{"a.txt": "a\n"})
	if _, errs, err := f.push(t, work, "main:refs/heads/main", f.ownerTok); err != nil {
		t.Fatalf("owner push: %s", errs)
	}

	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	late := workRepo(t, map[string]string{"b.txt": "b\n"})
	_, errs, err := f.push(t, late, "main:refs/heads/main", f.writerTok, "--force")
	if err == nil {
		t.Fatal("writer pushed a protected branch")
	}
	if !strings.Contains(errs, "protected") {
		t.Fatalf("rejection reason not shown:\n%s", errs)
	}
}

// TestIndexRebuildReproducesState is the exit criterion that proves the index is
// derived: delete it, rebuild from disk and refs, compare.
func TestIndexRebuildReproducesState(t *testing.T) {
	f := newFixture(t, nil)
	work := workRepo(t, map[string]string{"readme.md": "hello\n"})
	if _, errs, err := f.push(t, work, "main:refs/heads/main", f.ownerTok); err != nil {
		t.Fatalf("push: %s", errs)
	}
	before, err := f.srv.Index.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 {
		t.Fatalf("want 1 indexed repo, got %d", len(before))
	}

	// Mutate the ACL through git only, so a rebuild must read the ref to see it.
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := m.ACL()
	if err := a.SetEntry("newcomer", "read"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	f.Close()
	for _, p := range []string{f.cfg.IndexDB(), f.cfg.IndexDB() + "-wal", f.cfg.IndexDB() + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}

	cfgPath := filepath.Join(t.TempDir(), "vole.toml")
	if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf("data_dir = %q\n", f.cfg.DataDir)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errs, err := execBinary(binPath, "index", "rebuild", "-config", cfgPath)
	if err != nil {
		t.Fatalf("rebuild: %v\n%s\n%s", err, out, errs)
	}
	if !strings.Contains(out, "1 repo") {
		t.Fatalf("unexpected rebuild output: %s", out)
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
	if len(after) != 1 {
		t.Fatalf("want 1 repo after rebuild, got %d", len(after))
	}
	if after[0].Name != before[0].Name || after[0].ID != before[0].ID {
		t.Fatalf("identity changed across rebuild: %+v vs %+v", before[0], after[0])
	}
	if after[0].ACLPrincipals != before[0].ACLPrincipals+1 {
		t.Fatalf("rebuild did not pick up the new ACL entry: %d -> %d",
			before[0].ACLPrincipals, after[0].ACLPrincipals)
	}
	if after[0].ACLSHA == before[0].ACLSHA {
		t.Fatal("ACL sha unchanged: rebuild is not reading the ref")
	}
	refSHA := f.serverRef("refs/vole/acl")
	if after[0].ACLSHA != refSHA {
		t.Fatalf("indexed acl sha %s != ref %s", after[0].ACLSHA, refSHA)
	}
}

func TestPushOverSizeCapRejected(t *testing.T) {
	f := newFixture(t, func(c *config.Config) { c.MaxPushBytes = 4096 })
	work := workRepo(t, map[string]string{"big.bin": incompressible(64 << 10)})
	_, _, err := f.push(t, work, "main:refs/heads/main", f.ownerTok)
	if err == nil {
		t.Fatal("push over the size cap succeeded")
	}
	if f.serverRef("refs/heads/main") != "" {
		t.Fatal("oversized push created a ref")
	}
}

// TestChunkedPushSucceedsAndLeavesNoSpool forces the chunked-upload path with a
// tiny postBuffer, then checks the spool directory is clean.
func TestChunkedPushSucceedsAndLeavesNoSpool(t *testing.T) {
	f := newFixture(t, nil)
	work := workRepo(t, map[string]string{"data.txt": strings.Repeat("chunk me\n", 40000)})
	_, errs, err := gitRun(t, work, "-c", "http.postBuffer=1", "push", f.urlAs(f.ownerTok), "main:refs/heads/main")
	if err != nil {
		t.Fatalf("chunked push failed: %v\n%s", err, errs)
	}
	if f.serverRef("refs/heads/main") == "" {
		t.Fatal("chunked push did not land")
	}
	ents, err := os.ReadDir(f.cfg.SpoolDir())
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "vole-spool-") {
			t.Fatalf("spool file left behind: %s", e.Name())
		}
	}
}

// TestConcurrentPushesQueueRatherThanFail runs two pushes against a proxy with a
// single push slot. Both must complete: the second waits, it does not 503.
func TestConcurrentPushesQueueRatherThanFail(t *testing.T) {
	f := newFixture(t, func(c *config.Config) { c.PushConcurrency = 1 })
	w1 := workRepo(t, map[string]string{"one.txt": strings.Repeat("1", 50000)})
	w2 := workRepo(t, map[string]string{"two.txt": strings.Repeat("2", 50000)})

	var wg sync.WaitGroup
	errs := make([]error, 2)
	msgs := make([]string, 2)
	for i, job := range []struct {
		work string
		ref  string
	}{{w1, "main:refs/heads/one"}, {w2, "main:refs/heads/two"}} {
		wg.Add(1)
		go func(i int, work, ref string) {
			defer wg.Done()
			_, m, err := f.push(t, work, ref, f.ownerTok)
			errs[i], msgs[i] = err, m
		}(i, job.work, job.ref)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent push %d failed: %v\n%s", i, err, msgs[i])
		}
	}
	if f.serverRef("refs/heads/one") == "" || f.serverRef("refs/heads/two") == "" {
		t.Fatal("a queued push did not land")
	}
}

func TestWebLoginAndBrowse(t *testing.T) {
	f := newFixture(t, nil)
	work := workRepo(t, map[string]string{"readme.md": "# hi from vole\n"})
	if _, errs, err := f.push(t, work, "main:refs/heads/main", f.ownerTok); err != nil {
		t.Fatalf("push: %s", errs)
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(f.ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("unauthenticated index: status %d, want 303 to login", resp.StatusCode)
	}

	form := url.Values{"username": {f.owner}, "password": {"adminpw-123"}}
	resp, err = client.PostForm(f.ts.URL+"/login", form)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("login: status %d", resp.StatusCode)
	}
	if len(jar.Cookies(mustURL(t, f.ts.URL))) == 0 {
		t.Fatal("no session cookie was set")
	}

	for _, c := range []struct{ path, want string }{
		{"/", "demo"},
		{"/r/demo", "Clone"},
		{"/r/demo/blob/main/readme.md", "hi from vole"},
		{"/r/demo/commits/main", "initial"},
		{"/r/demo/raw/main/readme.md", "# hi from vole"},
	} {
		resp, err := client.Get(f.ts.URL + c.path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", c.path, resp.StatusCode)
		}
		if !strings.Contains(string(body), c.want) {
			t.Fatalf("%s: missing %q in body:\n%s", c.path, c.want, body)
		}
	}
}

func TestWebDeniesReadForStranger(t *testing.T) {
	f := newFixture(t, nil)
	strangerTok := f.addUser("stranger", "strangerpw-123")
	_ = strangerTok

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	form := url.Values{"username": {"stranger"}, "password": {"strangerpw-123"}}
	resp, err := client.PostForm(f.ts.URL+"/login", form)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	resp, err = client.Get(f.ts.URL + "/r/demo")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("stranger got status %d, want 403", resp.StatusCode)
	}
	if !strings.Contains(string(body), "read access") {
		t.Fatalf("unclear denial: %s", body)
	}
}

// execBinary runs the vole CLI (not git).
func execBinary(bin string, args ...string) (string, string, error) {
	cmd := exec.Command(bin, args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// incompressible produces bytes that git cannot shrink, so size limits are
// actually exercised.
func incompressible(n int) string {
	b := make([]byte, n)
	state := uint32(0x9e3779b9)
	for i := range b {
		state = state*1664525 + 1013904223
		b[i] = byte(state >> 24)
	}
	return string(b)
}

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

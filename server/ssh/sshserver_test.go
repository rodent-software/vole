package ssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"rodent.software/vole/ci/logs"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/repo"
)

var binPath string

// binaryBuildArgs returns the -tags setting this test binary was built with, so
// the binary it starts is built the same way. No tag is required today — the
// SQLite driver is pure Go — but the child build must stay identical to the test
// build whenever one is added.
func binaryBuildArgs() []string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	for _, setting := range info.Settings {
		if setting.Key == "-tags" && setting.Value != "" {
			return []string{"-tags", setting.Value}
		}
	}
	return nil
}

// TestMain builds the real binary: installed hooks exec it, so a stub would let
// every policy test pass for the wrong reason.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "vole-ssh-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binPath = filepath.Join(dir, "vole")
	args := append([]string{"build"}, binaryBuildArgs()...)
	args = append(args, "-o", binPath, "rodent.software/vole/cmd/vole")
	build := exec.Command("go", args...)
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "build vole:", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type harness struct {
	t        *testing.T
	dir      string
	addr     string
	ident    *identity.Store
	repos    *repo.Store
	srv      *Server
	keyPath  string // private key file for git
	roKey    string // private key file for the read-only user
	repoName string
	runs     *runs.Store // the CI queue the runner verb serves
	logs     *logs.Store // the attempt logs the run verbs serve
	objects  *lfs.Store  // where a run's artifacts are checked for
	writerID string      // the account id the writer's key belongs to
}

func newHarness(t *testing.T) *harness { return newHarnessWith(t, nil) }

// newHarnessWith lets a test set the server's resource bounds before it starts,
// which is how the handshake, connection and process caps get exercised at a
// size a test can reach.
func newHarnessWith(t *testing.T, tweak func(*Config)) *harness {
	t.Helper()
	h, _ := newRecordingHarness(t, tweak)
	return h
}

// newRecordingHarness is newHarnessWith, plus the listener the server accepted
// from, so a test can see what the server did to the connection — the handshake
// deadline it set, and whether it cleared it — instead of inferring it from a
// clock that a loaded machine does not keep.
func newRecordingHarness(t *testing.T, tweak func(*Config)) (*harness, *recordingListener) {
	t.Helper()
	dir := t.TempDir()
	instanceDB := filepath.Join(dir, "instance.db")
	if err := identity.Init(instanceDB); err != nil {
		t.Fatal(err)
	}
	// A push gate reads the roster, the access rules, the lock table and the
	// channel table, which forge.Open creates in a real instance. This harness keeps
	// the queue in its own file, so it creates the rest of the shape explicitly:
	// the hook opens them read-only and must not be the reason a schema appears.
	locks, err := lfs.OpenLocks(instanceDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { locks.Close() })
	channels, err := channel.Open(instanceDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { channels.Close() })
	ident, err := identity.Open(instanceDB)
	if err != nil {
		t.Fatal(err)
	}
	ident.AuditPath = filepath.Join(dir, "audit.log")

	writer, writerPub := keypair(t, filepath.Join(dir, "writer"))
	reader, readerPub := keypair(t, filepath.Join(dir, "reader"))

	var writerID string
	for _, u := range []struct{ name, pub string }{
		{"writer", writerPub},
		{"reader", readerPub},
	} {
		acct, err := ident.Create(u.name, u.pub, "test")
		if err != nil {
			t.Fatal(err)
		}
		if u.name == "writer" {
			writerID = acct.Name
		}
	}

	acls, err := access.Open(instanceDB)
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(dir, "audit.log")
	t.Cleanup(func() { acls.Close() })
	rs := repo.New(filepath.Join(dir, "repos"), binPath, acls)
	rs.MaxInputBytes = 1 << 20
	m, err := rs.Create("demo", repo.CreateOptions{Owner: writerID})
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry("reader", "read"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	// The runner verb needs a queue and an object store: a finished attempt names a log
	// and its artifacts, and those claims are checked against the store.
	queue, err := runs.Open(filepath.Join(dir, "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { queue.Close() })
	objects := lfs.New(filepath.Join(dir, "objects"), 1<<20)
	logStore := logs.New(filepath.Join(dir, "logs"))

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := Config{
		Identity:    ident,
		Repos:       rs,
		Runs:        queue,
		Logs:        logStore,
		LFS:         objects,
		Log:         log,
		HostKeyPath: filepath.Join(dir, "host_key"),
		AuditPath:   filepath.Join(dir, "audit.log"),
	}
	if tweak != nil {
		tweak(&cfg)
	}
	srv, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rec := &recordingListener{Listener: ln}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(rec) }()
	t.Cleanup(func() {
		ln.Close()
		srv.Close()
		if err := <-serveErr; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})

	return &harness{
		t: t, dir: dir, addr: ln.Addr().String(), ident: ident, repos: rs,
		srv: srv, keyPath: writer, roKey: reader, repoName: "demo",
		runs: queue, logs: logStore, objects: objects, writerID: writerID,
	}, rec
}

// recordingListener wraps the accepted connections in a recordingConn, so a test
// can read back the deadlines the server set on them.
type recordingListener struct {
	net.Listener
	mu    sync.Mutex
	conns []*recordingConn
}

func (l *recordingListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	rec := &recordingConn{Conn: c}
	l.mu.Lock()
	l.conns = append(l.conns, rec)
	l.mu.Unlock()
	return rec, nil
}

// first returns the connection the test's client dialled.
func (l *recordingListener) first(t *testing.T) *recordingConn {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.conns) == 0 {
		t.Fatal("the server accepted no connection")
	}
	return l.conns[0]
}

// recordingConn records the deadlines the server set on one connection.
type recordingConn struct {
	net.Conn
	mu        sync.Mutex
	deadlines []time.Time
}

func (c *recordingConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadlines = append(c.deadlines, t)
	c.mu.Unlock()
	return c.Conn.SetDeadline(t)
}

// deadlinesSeen returns what the server set, in order.
func (c *recordingConn) deadlinesSeen() []time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Time(nil), c.deadlines...)
}

// keypair writes an OpenSSH private key and returns its path plus the public
// key in authorized_keys form.
func keypair(t *testing.T, path string) (string, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blk, err := xssh.MarshalPrivateKey(priv, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(blk), 0o600); err != nil {
		t.Fatal(err)
	}
	sshPub, err := xssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(xssh.MarshalAuthorizedKey(sshPub))) + " test@vole\n"
	if err := os.WriteFile(path+".pub", []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	return path, strings.TrimSpace(line)
}

func (h *harness) url() string {
	return "ssh://git@" + h.addr + "/" + h.repoName + ".git"
}

func (h *harness) git(dir, key string, args ...string) (string, string, error) {
	h.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_SSH_COMMAND=ssh -i "+key+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func workRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.md"), []byte("# hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	return dir
}

func (h *harness) serverRef() string {
	out, _, err := h.git(filepath.Join(h.dir, "repos", "demo.git"), h.keyPath,
		"rev-parse", "--verify", "--quiet", "refs/heads/main")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func TestPushAndCloneOverSSH(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	work := workRepo(t)

	if _, errs, err := h.git(work, h.keyPath, "push", h.url(), "main:refs/heads/main"); err != nil {
		t.Fatalf("push failed: %v\n%s", err, errs)
	}
	if h.serverRef() == "" {
		t.Fatal("push landed no ref")
	}

	dst := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := h.git("", h.roKey, "clone", "-q", h.url(), dst); err != nil {
		t.Fatalf("read-only clone failed: %v\n%s", err, errs)
	}
	got, err := os.ReadFile(filepath.Join(dst, "readme.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "# hi\n" {
		t.Fatalf("cloned content = %q", got)
	}
}

// TestInstanceAdminCanCloneWithoutACLEntry proves the read gate still applies to
// ordinary accounts, and that instance administration is the one overlay: they
// can clone a repository whose rules they can already rewrite.
func TestInstanceAdminCanCloneWithoutACLEntry(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	work := workRepo(t)
	if _, errs, err := h.git(work, h.keyPath, "push", h.url(), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\n%s", err, errs)
	}

	opKey, opPub := keypair(t, filepath.Join(h.dir, "operator"))
	if _, err := h.ident.Create("operator", opPub, "test"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := h.git("", opKey, "clone", "-q", h.url(), filepath.Join(t.TempDir(), "denied")); err == nil {
		t.Fatal("an account with no role cloned a private repository")
	}

	if _, err := h.ident.SetAdmin("operator", true, "test"); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "allowed")
	if _, errs, err := h.git("", opKey, "clone", "-q", h.url(), dst); err != nil {
		t.Fatalf("instance admin clone: %v\n%s", err, errs)
	}
	got, err := os.ReadFile(filepath.Join(dst, "readme.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "# hi\n" {
		t.Fatalf("cloned content = %q", got)
	}
}

// TestReadOnlyUserCannotPush proves the hook sees the SSH identity: the
// rejection has to name the user, not just fail.
func TestReadOnlyUserCannotPush(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	work := workRepo(t)
	if _, errs, err := h.git(work, h.keyPath, "push", h.url(), "main:refs/heads/main"); err != nil {
		t.Fatalf("writer push: %s", errs)
	}
	before := h.serverRef()

	if err := os.WriteFile(filepath.Join(work, "readme.md"), []byte("# changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "commit", "-aqm", "change")
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	_, errs, err := h.git(work, h.roKey, "push", h.url(), "main:refs/heads/main")
	if err == nil {
		t.Fatal("read-only user pushed successfully")
	}
	if !strings.Contains(errs, "does not have maintainer, runner, or contributor access") || !strings.Contains(errs, "reader") {
		t.Fatalf("rejection did not name the SSH identity:\n%s", errs)
	}
	if after := h.serverRef(); after != before {
		t.Fatalf("ref moved on a rejected push: %s -> %s", before, after)
	}
}

// TestExecWhitelistRefusesShell is the security test for this githttp. A
// session that can exec arbitrary commands is a remote shell.
func TestExecWhitelistRefusesShell(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.dial(t, h.keyPath)

	for _, command := range []string{
		"sh -c 'echo pwned'",
		"cat /etc/passwd",
		"/bin/sh",
		"git-upload-pack /demo.git; cat /etc/passwd",
		"git-receive-pack",
		"git-upload-pack '/demo.git' extra",
	} {
		sess, err := client.NewSession()
		if err != nil {
			t.Fatalf("new session: %v", err)
		}
		out, err := sess.CombinedOutput(command)
		sess.Close()
		if err == nil {
			t.Fatalf("command %q succeeded, want refusal (output: %s)", command, out)
		}
		if strings.Contains(string(out), "pwned") || strings.Contains(string(out), "root:") {
			t.Fatalf("command %q executed: %s", command, out)
		}
	}
}

func TestShellRequestRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.dial(t, h.keyPath)
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if err := sess.Shell(); err == nil {
		t.Fatal("interactive shell was accepted")
	}
}

func TestUnknownKeyRejected(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	stranger, _ := keypair(t, filepath.Join(h.dir, "stranger"))
	if _, err := xssh.Dial("tcp", h.addr, &xssh.ClientConfig{
		User:            "git",
		Auth:            []xssh.AuthMethod{publicKey(t, stranger)},
		HostKeyCallback: xssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	}); err == nil {
		t.Fatal("a key that is not registered was accepted")
	}
}

// TestGitClientShowsTheRefusal covers what the operator sees. A sentence on the
// channel body is the first four bytes of git's pkt-line stream, so git reports
// "protocol error: bad line length character" and drops the reason; the same
// sentence on stderr reaches the client's terminal as the reason git failed.
// git inherits the SSH process's stderr rather than relaying it as sideband
// data, so it prints the sentence verbatim instead of prefixing `remote: `.
func TestGitClientShowsTheRefusal(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	missing := "ssh://git@" + h.addr + "/nope.git"
	want := `vole: repository "nope" not found`

	if _, errs, err := h.git("", h.keyPath, "clone", "-q", missing, filepath.Join(t.TempDir(), "clone")); err == nil {
		t.Fatalf("cloning a missing repository succeeded: %s", errs)
	} else {
		if !strings.Contains(errs, want) {
			t.Errorf("clone stderr = %q, want it to contain %q", errs, want)
		}
		if strings.Contains(errs, "protocol error") {
			t.Errorf("clone stderr = %q, which is the broken answer, not the reason", errs)
		}
	}

	work := workRepo(t)
	if _, errs, err := h.git(work, h.keyPath, "push", missing, "main:refs/heads/main"); err == nil {
		t.Fatalf("pushing to a missing repository succeeded: %s", errs)
	} else {
		if !strings.Contains(errs, want) {
			t.Errorf("push stderr = %q, want it to contain %q", errs, want)
		}
		if strings.Contains(errs, "protocol error") {
			t.Errorf("push stderr = %q, which is the broken answer, not the reason", errs)
		}
	}
}

func TestRepoOutsideTheStoreIsRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.dial(t, h.keyPath)
	for _, arg := range []string{
		"/../../etc.git",
		"/demo.git/../../x",
		"/nothere.git",
	} {
		sess, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		out, err := sess.CombinedOutput("git-upload-pack '" + arg + "'")
		sess.Close()
		if err == nil {
			t.Fatalf("path %q was accepted: %s", arg, out)
		}
	}
}

func (h *harness) dial(t *testing.T, keyPath string) *xssh.Client {
	t.Helper()
	c, err := xssh.Dial("tcp", h.addr, &xssh.ClientConfig{
		User:            "git",
		Auth:            []xssh.AuthMethod{publicKey(t, keyPath)},
		HostKeyCallback: xssh.InsecureIgnoreHostKey(),
		Timeout:         5 * time.Second,
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func publicKey(t *testing.T, path string) xssh.AuthMethod {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode(raw)
	if blk == nil {
		t.Fatal("bad private key")
	}
	key, err := xssh.ParseRawPrivateKey(pem.EncodeToMemory(blk))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := xssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return xssh.PublicKeys(signer)
}

func TestSplitCommand(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		want []string
		ok   bool
	}{
		{"git-upload-pack '/demo.git'", []string{"git-upload-pack", "/demo.git"}, true},
		{`git-upload-pack "/demo.git"`, []string{"git-upload-pack", "/demo.git"}, true},
		{"git-receive-pack demo.git", []string{"git-receive-pack", "demo.git"}, true},
		{"git-upload-pack '/unterminated", nil, false},
		{"", nil, true},
	} {
		got, err := splitCommand(c.in)
		if c.ok != (err == nil) {
			t.Fatalf("%q err=%v", c.in, err)
		}
		if !c.ok {
			continue
		}
		if len(got) != len(c.want) {
			t.Fatalf("%q = %v, want %v", c.in, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%q = %v, want %v", c.in, got, c.want)
			}
		}
	}
}

func TestRepoNameValidation(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"/demo.git", "demo", true},
		{"demo.git", "demo", true},
		{"/demo", "", false},
		{"../demo.git", "", false},
		{"/a/b.git", "", false},
	} {
		got, ok := repoName(c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("repoName(%q) = %q,%v want %q,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}

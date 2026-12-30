package main

// The front door's two commands are plumbing, but they are the plumbing that
// decides who gets a session. These tests cover the three answers
// ssh-authorized-keys must give — one line, no line, and a refusal that does not
// become a session — and the binary itself, because the forced command's exit
// status and environment are the contract sshd sees.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/sshsession"
	"rodent.software/vole/internal/sshwire"
)

// testKey is one key as sshd presents it: a fingerprint, and the type and body
// halves it splits the key into.
type testKey struct {
	fp, typ, body string
}

func newTestKey(t *testing.T) testKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := xssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(xssh.MarshalAuthorizedKey(sshPub)))
	if len(fields) != 2 {
		t.Fatalf("unexpected key line: %v", fields)
	}
	return testKey{fp: xssh.FingerprintSHA256(sshPub), typ: fields[0], body: fields[1]}
}

// line is the canonical authorized_keys line for the key, which is what
// ssh-authorized-keys has to print back.
func (k testKey) line() string { return k.typ + " " + k.body }

type sshFixture struct {
	cfgPath string
	dataDir string
	instDB  string
	runsDB  string
	account string
	key     testKey
}

func newSSHFixture(t *testing.T) *sshFixture {
	t.Helper()
	root := filepath.Join(t.TempDir(), "vole")
	captureStdout(t, func() error { return cmdInit([]string{"--dir", root}) })
	cfgPath := filepath.Join(root, "vole.toml")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	f := &sshFixture{
		cfgPath: cfgPath,
		dataDir: cfg.DataDir,
		instDB:  cfg.InstanceDB(),
		runsDB:  cfg.InstanceDB(),
		account: "alice",
		key:     newTestKey(t),
	}
	keyFile := filepath.Join(t.TempDir(), "id.pub")
	if err := os.WriteFile(keyFile, []byte(f.key.line()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	captureStdout(t, func() error {
		return cmdAccount([]string{"create", f.account, "--key", keyFile, "--config", cfgPath})
	})
	return f
}

// connection is what sshd reports for this test's client, and what the token is
// bound to.
const connection = "203.0.113.5 4242 192.0.2.10 22"

func (f *sshFixture) authorizedKeys(t *testing.T, k testKey) string {
	t.Helper()
	return captureStdout(t, func() error {
		return cmdSSHAuthorizedKeys([]string{
			"--fingerprint", k.fp,
			"--type", k.typ,
			"--key", k.body,
			"--connection", connection,
			"--config", f.cfgPath,
		})
	})
}

// tokenCount reads the token table directly, which is how a test can assert that
// a refused key minted nothing at all.
func tokenCount(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM ssh_sessions`).Scan(&n); err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return 0
		}
		t.Fatal(err)
	}
	return n
}

func TestAuthorizedKeysPrintsTheKeyWithOneToken(t *testing.T) {
	f := newSSHFixture(t)
	if n := tokenCount(t, f.instDB); n != 0 {
		t.Fatalf("%d tokens before any key was offered", n)
	}

	out := f.authorizedKeys(t, f.key)
	if strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("more than one line:\n%s", out)
	}
	line := strings.TrimSpace(out)
	if !strings.HasPrefix(line, `restrict,command="`) {
		t.Errorf("the options do not disable forwarding and PTY: %q", line)
	}
	if !strings.HasSuffix(line, f.key.line()) {
		t.Errorf("the line does not end with the client's key: %q", line)
	}

	// The forced command has to name this binary, the config it will read, and
	// the token. It is rebuilt from sshd's halves, so the key itself is canonical.
	rest := strings.TrimPrefix(line, `restrict,command="`)
	forced, _, ok := strings.Cut(rest, `" `)
	if !ok {
		t.Fatalf("the options are not closed: %q", line)
	}
	cfgAbs, err := filepath.Abs(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(forced, " ssh-exec ") || !strings.Contains(forced, "--config "+cfgAbs+" ") {
		t.Errorf("the forced command does not run ssh-exec with this config: %q", forced)
	}
	_, token, ok := strings.Cut(forced, "--session ")
	if !ok || token == "" {
		t.Fatalf("the forced command carries no session: %q", forced)
	}

	store, err := sshsession.Open(f.instDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess, err := store.Consume(token, connection, time.Now().UTC())
	if err != nil {
		t.Fatalf("consume: %v", err)
	}
	if sess == nil || sess.Account != f.account || sess.Credential != "" {
		t.Fatalf("the token opened %+v, want an account session for %s", sess, f.account)
	}
	if again, err := store.Consume(token, connection, time.Now().UTC()); err != nil || again != nil {
		t.Fatalf("the token worked twice: %+v, %v", again, err)
	}
}

func TestAuthorizedKeysPrintsNothingForAKeyItCannotUse(t *testing.T) {
	f := newSSHFixture(t)
	before := tokenCount(t, f.instDB)

	if out := f.authorizedKeys(t, newTestKey(t)); out != "" {
		t.Errorf("an unknown key produced a line: %q", out)
	}

	// A retired account keeps its keys in the roster but must not authenticate.
	// Retiring through the store rather than the CLI keeps this test to what it
	// is about; the CLI's own retirement is covered by the admin tests.
	ident, err := identity.Open(f.instDB)
	if err != nil {
		t.Fatal(err)
	}
	ident.AuditPath = filepath.Join(f.dataDir, "audit.log")
	if _, err := ident.Retire(f.account, "test"); err != nil {
		t.Fatalf("retire: %v", err)
	}
	ident.Close()
	if out := f.authorizedKeys(t, f.key); out != "" {
		t.Errorf("a retired account produced a line: %q", out)
	}

	// A credential whose run ended, or whose runner never reported, is expired.
	queue, err := runs.Open(f.runsDB)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	expired := newTestKey(t)
	past := time.Now().UTC().Add(-2 * time.Hour)
	if err := queue.SetRunCredential(runs.RunCredential{
		Fingerprint: expired.fp,
		Account:     f.account,
		Repo:        "demo",
		RunID:       "run-expired",
		Expires:     past.Add(time.Hour),
	}, past); err != nil {
		t.Fatal(err)
	}
	if out := f.authorizedKeys(t, expired); out != "" {
		t.Errorf("an expired credential produced a line: %q", out)
	}

	if after := tokenCount(t, f.instDB); after != before {
		t.Errorf("%d tokens were minted for keys that cannot be used (was %d)", after, before)
	}
}

func TestAuthorizedKeysScopesARunCredential(t *testing.T) {
	f := newSSHFixture(t)
	queue, err := runs.Open(f.runsDB)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.Close()
	cred := newTestKey(t)
	now := time.Now().UTC()
	if err := queue.SetRunCredential(runs.RunCredential{
		Fingerprint: cred.fp,
		Account:     f.account,
		Repo:        "demo",
		RunID:       "run-1",
		Expires:     now.Add(time.Hour),
	}, now); err != nil {
		t.Fatal(err)
	}

	line := strings.TrimSpace(f.authorizedKeys(t, cred))
	_, forced, ok := strings.Cut(line, `restrict,command="`)
	if !ok {
		t.Fatalf("no forced command: %q", line)
	}
	_, token, ok := strings.Cut(forced, "--session ")
	if !ok {
		t.Fatalf("no session in %q", forced)
	}
	token, _, _ = strings.Cut(token, `"`)

	store, err := sshsession.Open(f.instDB)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	sess, err := store.Consume(token, connection, time.Now().UTC())
	if err != nil || sess == nil {
		t.Fatalf("consume = %+v, %v", sess, err)
	}
	if sess.Account != f.account || sess.Credential != cred.fp || sess.Repo != "demo" || sess.RunID != "run-1" {
		t.Errorf("the session lost its scope: %+v", sess)
	}
}

// TestTheBinaryRunsTheFrontDoorCommands executes the built binary, because what
// sshd reads is a process: its environment in, its output and exit status out.
func TestTheBinaryRunsTheFrontDoorCommands(t *testing.T) {
	bin := buildVole(t)
	f := newSSHFixture(t)

	t.Run("exec copies the streams and returns the status", func(t *testing.T) {
		srv := serveWireOnce(t, func(t *testing.T, conn net.Conn, hello sshwire.Hello) {
			if hello.Command != "git-upload-pack 'demo.git'" {
				t.Errorf("hello command = %q", hello.Command)
			}
			if hello.Remote != connection {
				t.Errorf("hello remote = %q", hello.Remote)
			}
			if hello.Session != "tok" {
				t.Errorf("hello session = %q", hello.Session)
			}
			_ = sshwire.WriteJSON(conn, sshwire.KindAccept, sshwire.Accept{OK: true})
			var in bytes.Buffer
			for {
				kind, payload, err := sshwire.ReadFrame(conn)
				if err != nil {
					t.Errorf("read input: %v", err)
					return
				}
				if kind == sshwire.KindStdinEOF {
					break
				}
				in.Write(payload)
			}
			_ = sshwire.WriteFrame(conn, sshwire.KindStdout, append([]byte("saw "), in.Bytes()...))
			_ = sshwire.WriteFrame(conn, sshwire.KindStderr, []byte("warning\n"))
			_ = sshwire.WriteJSON(conn, sshwire.KindExit, sshwire.Exit{Code: 129})
		})
		cfgPath := socketConfig(t, f, srv.path)
		out, errOut, code := runBinary(t, bin, "input", cfgPath,
			"SSH_ORIGINAL_COMMAND=git-upload-pack 'demo.git'", "SSH_CONNECTION="+connection)
		if code != 129 {
			t.Errorf("exit %d, want the session's 129", code)
		}
		if out != "saw input" {
			t.Errorf("stdout %q", out)
		}
		if errOut != "warning\n" {
			t.Errorf("stderr %q", errOut)
		}
	})

	t.Run("exec reports a refused token and fails", func(t *testing.T) {
		srv := serveWireOnce(t, func(t *testing.T, conn net.Conn, _ sshwire.Hello) {
			_ = sshwire.WriteJSON(conn, sshwire.KindAccept, sshwire.Accept{Error: "that session token is not valid"})
		})
		cfgPath := socketConfig(t, f, srv.path)
		out, errOut, code := runBinary(t, bin, "", cfgPath,
			"SSH_ORIGINAL_COMMAND=git-upload-pack 'demo.git'", "SSH_CONNECTION="+connection)
		if code != 1 {
			t.Errorf("exit %d, want 1", code)
		}
		if out != "" {
			t.Errorf("a refusal wrote to stdout: %q", out)
		}
		if !strings.Contains(errOut, "that session token is not valid") {
			t.Errorf("the refusal was not reported: %q", errOut)
		}
	})

	t.Run("exec without a command never reaches the socket", func(t *testing.T) {
		// A path that does not exist proves the point: if the command dialled
		// first, the message would be about the socket instead of the shell.
		cfgPath := socketConfig(t, f, shortSocket(t))
		out, errOut, code := runBinary(t, bin, "", cfgPath, "SSH_CONNECTION="+connection)
		if code != 1 {
			t.Errorf("exit %d, want 1", code)
		}
		if out != "" {
			t.Errorf("stdout %q", out)
		}
		if !strings.Contains(errOut, "runs no shell") {
			t.Errorf("the refusal does not say why: %q", errOut)
		}
		if strings.Contains(errOut, "cannot reach") {
			t.Errorf("a connection with no command tried to open a session: %q", errOut)
		}
	})
}

// TestSSHShellRunsOnlyTheForcedCommand covers what sshd actually does with a
// command= option: it runs the login shell with -c and the forced command. The
// shell has to exec that one line and refuse everything else, including the -c
// form a person would expect to work.
func TestSSHShellRunsOnlyTheForcedCommand(t *testing.T) {
	bin := buildVole(t)
	f := newSSHFixture(t)

	srv := serveWireOnce(t, func(t *testing.T, conn net.Conn, hello sshwire.Hello) {
		if hello.Session != "tok" || hello.Command != "git-upload-pack 'demo.git'" {
			t.Errorf("hello = %+v", hello)
		}
		_ = sshwire.WriteJSON(conn, sshwire.KindAccept, sshwire.Accept{OK: true})
		_ = sshwire.WriteFrame(conn, sshwire.KindStdout, []byte("served"))
		drainWireInput(conn)
		_ = sshwire.WriteJSON(conn, sshwire.KindExit, sshwire.Exit{Code: 0})
	})
	cfgPath := socketConfig(t, f, srv.path)
	forced := bin + " ssh-exec --config " + cfgPath + " --session tok"

	cmd := exec.Command(bin, "ssh-shell", "-c", forced)
	cmd.Env = shellEnv()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("the forced command did not run: %v (stderr %q)", err, errOut.String())
	}
	if out.String() != "served" {
		t.Errorf("stdout %q, want the session's output", out.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr %q", errOut.String())
	}

	for _, line := range []string{
		"sh -c 'echo pwned'",
		"/bin/sh ssh-exec --config " + cfgPath + " --session tok",
		bin + " ssh-exec --config " + cfgPath + " --session tok; id",
		bin + " ssh-exec --session tok --config " + cfgPath,
		forced + " extra",
	} {
		cmd := exec.Command(bin, "ssh-shell", "-c", line)
		cmd.Env = shellEnv()
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		err := cmd.Run()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Errorf("ssh-shell -c %q = %v, want exit 1", line, err)
		}
		if strings.Contains(out.String(), "pwned") || out.Len() != 0 {
			t.Errorf("ssh-shell -c %q wrote to stdout: %q", line, out.String())
		}
		if !strings.Contains(errOut.String(), "no shell") {
			t.Errorf("ssh-shell -c %q did not refuse: %q", line, errOut.String())
		}
	}

	// No command at all: the interactive case, which must not become a shell.
	cmd = exec.Command(bin, "ssh-shell")
	cmd.Env = shellEnv()
	var out2, errOut2 bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out2, &errOut2
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("ssh-shell = %v, want exit 1", err)
	}
	if out2.Len() != 0 || !strings.Contains(errOut2.String(), "no shell") {
		t.Errorf("an interactive session got a shell: stdout %q stderr %q", out2.String(), errOut2.String())
	}
}

// shellEnv is what sshd sets for a front-door command.
func shellEnv() []string {
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"SSH_CONNECTION=" + connection,
		"SSH_ORIGINAL_COMMAND=git-upload-pack 'demo.git'",
	}
}

// socketConfig writes a minimal config that points ssh-exec at a test socket.
func socketConfig(t *testing.T, f *sshFixture, socket string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "vole.toml")
	body := fmt.Sprintf("data_dir = %q\nssh_socket = %q\n", f.dataDir, socket)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// runBinary runs `vole ssh-exec --config cfg --session tok` with the given stdin
// and extra environment, and reports what the client would see.
func runBinary(t *testing.T, bin, stdin, cfgPath string, env ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, "ssh-exec", "--config", cfgPath, "--session", "tok")
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}, env...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("run: %v (stderr %q)", err, errOut.String())
		}
		code = exit.ExitCode()
	}
	return out.String(), errOut.String(), code
}

// buildVole builds the command once per test that needs it. The tests below run
// it as sshd would, so the argv, environment, and exit status are real.
func buildVole(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "vole")
	cmd := exec.Command("go", "build", "-o", bin, "rodent.software/vole/cmd/vole")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build vole: %v\n%s", err, out)
	}
	return bin
}

// shortSocket returns a socket path that fits in sun_path: a temporary directory
// under /tmp is short, and t.TempDir is not.
func shortSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "vole-wire-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

// serveWireOnce answers one session on a Unix socket, with fn writing every
// frame the service would write.
func serveWireOnce(t *testing.T, fn func(*testing.T, net.Conn, sshwire.Hello)) *wireServer {
	t.Helper()
	s := &wireServer{path: shortSocket(t)}
	ln, err := net.Listen("unix", s.path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var hello sshwire.Hello
		if kind, payload, err := sshwire.ReadFrame(conn); err == nil && kind == sshwire.KindHello {
			_ = json.Unmarshal(payload, &hello)
		}
		fn(t, conn, hello)
	}()
	return s
}

// drainWireInput consumes the client's input before the server ends the
// connection. Closing with unread frames makes the socket reset, which can race
// the exit frame on its way to the client.
func drainWireInput(conn net.Conn) {
	for {
		kind, _, err := sshwire.ReadFrame(conn)
		if err != nil || kind == sshwire.KindStdinEOF {
			return
		}
	}
}

type wireServer struct{ path string }

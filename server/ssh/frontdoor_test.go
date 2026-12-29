package ssh

// One dispatcher, two transports.
//
// The front door does not reimplement any verb: sshd authenticates the key, the
// forced command reaches this process over a Unix socket, and `handleLocal` calls
// the same `exec` the built-in listener calls with the same account and key. The
// test below holds that to its promise by running one command at a time over both
// transports and comparing everything a client would see.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/sshsession"
	"rodent.software/vole/internal/sshwire"
)

// testConnection is the endpoint sshd reports for the front door's client, and
// the value the token is minted for.
const testConnection = "203.0.113.5 4242 192.0.2.10 22"

// frontDoorHarness is the usual harness with the stores the front door needs:
// the token table it consumes and a channel store so the channel verb answers
// rather than reporting a missing store. Both are set before the server exists,
// so nothing is reconfigured under a running handler.
func frontDoorHarness(t *testing.T) (*harness, *sshsession.Store) {
	t.Helper()
	var tokens *sshsession.Store
	h := newHarnessWith(t, func(cfg *Config) {
		s, err := sshsession.Open(cfg.Identity.Path())
		if err != nil {
			t.Fatalf("open tokens: %v", err)
		}
		cfg.Sessions = s
		tokens = s
		ch, err := channel.Open(cfg.Identity.Path())
		if err != nil {
			t.Fatalf("open channels: %v", err)
		}
		cfg.Channels = ch
		t.Cleanup(func() {
			s.Close()
			ch.Close()
		})
	})
	return h, tokens
}

// frontDoor starts the local transport on a server the harness already serves
// over SSH.
func frontDoor(t *testing.T, h *harness) string {
	t.Helper()
	socket := filepath.Join(shortTempDir(t), "ssh.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- h.srv.ServeLocal(ln) }()
	t.Cleanup(func() {
		ln.Close()
		if err := <-serveErr; err != nil {
			t.Errorf("ServeLocal: %v", err)
		}
	})
	return socket
}

// fingerprint is the SHA-256 fingerprint of an authorized_keys line.
func fingerprint(t *testing.T, authorizedKey string) string {
	t.Helper()
	k, _, _, _, err := xssh.ParseAuthorizedKey([]byte(authorizedKey))
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}
	return xssh.FingerprintSHA256(k)
}

// shortTempDir returns a directory short enough for a Unix socket path.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "vole-ssh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// runOverSSH runs one command through the built-in listener.
func runOverSSH(t *testing.T, h *harness, keyPath, command, stdin string) (string, string, int) {
	t.Helper()
	sess, err := h.dial(t, keyPath).NewSession()
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	defer sess.Close()
	var out, errOut bytes.Buffer
	sess.Stdout, sess.Stderr = &out, &errOut
	sess.Stdin = strings.NewReader(stdin)
	err = sess.Run(command)
	code := 0
	if err != nil {
		var exit *xssh.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("%q over SSH: %v", command, err)
		}
		code = exit.ExitStatus()
	}
	return out.String(), errOut.String(), code
}

// runOverFrontDoor runs the same command through the local transport, with a
// token minted for the account the request is about.
func runOverFrontDoor(t *testing.T, socket string, tokens *sshsession.Store, tok sshsession.Token, command, stdin string) (string, string, int) {
	t.Helper()
	tok.Client = testConnection
	token, err := tokens.Mint(tok, time.Now().UTC())
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	var out, errOut bytes.Buffer
	code, err := sshwire.Exec(socket, sshwire.Hello{
		Session: token, Command: command, Remote: testConnection,
	}, strings.NewReader(stdin), &out, &errOut)
	if err != nil {
		t.Fatalf("%q over the front door: %v", command, err)
	}
	return out.String(), errOut.String(), code
}

// TestBothTransportsAnswerTheSameWay is the equivalence test for the front door.
//
// It covers one command from each kind of handler — the identity query, the
// roster, git's two pack services, the admin API, the run queue, release
// channels, a refused verb, and a job credential that may do less than its
// account — and asserts the bytes and the status are the same on both paths.
func TestBothTransportsAnswerTheSameWay(t *testing.T) {
	t.Parallel()
	h, tokens := frontDoorHarness(t)
	socket := frontDoor(t, h)

	// The admin API needs an admin; the harness's writer becomes one so the
	// comparison covers a command that runs rather than one that is refused.
	if _, err := h.ident.SetInstanceRole("writer", access.Admin, "test"); err != nil {
		t.Fatalf("grant admin: %v", err)
	}

	writer, err := h.ident.Find("writer")
	if err != nil {
		t.Fatal(err)
	}
	writerKey := writer.Keys[0].Fingerprint

	// A job credential, so the rules that stop a job administering the instance
	// are compared too.
	credKey, credPub := keypair(t, filepath.Join(h.dir, "credential"))
	credFP := fingerprint(t, credPub)
	now := time.Now().UTC()
	if err := h.runs.SetRunCredential(runs.RunCredential{
		Fingerprint: credFP,
		Account:     "writer",
		Repo:        "demo",
		RunID:       "run-1",
		Expires:     now.Add(time.Hour),
	}, now); err != nil {
		t.Fatalf("set credential: %v", err)
	}

	// git-upload-pack has something to advertise once a branch exists.
	work := workRepo(t)
	if _, errs, err := h.git(work, h.keyPath, "push", h.url(), "main:refs/heads/main"); err != nil {
		t.Fatalf("seed push: %v\n%s", err, errs)
	}

	account := sshsession.Token{Account: "writer", Key: writerKey}
	credential := sshsession.Token{Account: "writer", Key: credFP}

	for _, tc := range []struct {
		name    string
		command string
		stdin   string
		keyPath string
		token   sshsession.Token
	}{
		{"whoami", "vole-whoami", "", h.keyPath, account},
		{"roster", "vole-roster", "", h.keyPath, account},
		{"upload-pack", "git-upload-pack 'demo.git'", "", h.keyPath, account},
		{"receive-pack", "git-receive-pack 'demo.git'", "", h.keyPath, account},
		{"admin list", "vole-admin account list", "", h.keyPath, account},
		{"run list", "vole-run-list demo", "", h.keyPath, account},
		{"channel list", "vole-channel list demo", "", h.keyPath, account},
		{"refused verb", "cat /etc/passwd", "", h.keyPath, account},
		{"credential refusal", "vole-admin account list", "", credKey, credential},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sshOut, sshErr, sshCode := runOverSSH(t, h, tc.keyPath, tc.command, tc.stdin)
			doorOut, doorErr, doorCode := runOverFrontDoor(t, socket, tokens, tc.token, tc.command, tc.stdin)

			if doorOut != sshOut {
				t.Errorf("%q: stdout differs\n front door: %q\n         ssh: %q", tc.command, doorOut, sshOut)
			}
			if doorErr != sshErr {
				t.Errorf("%q: stderr differs\n front door: %q\n         ssh: %q", tc.command, doorErr, sshErr)
			}
			if doorCode != sshCode {
				t.Errorf("%q: the front door exited %d, ssh exited %d", tc.command, doorCode, sshCode)
			}
		})
	}
}

// TestFrontDoorRefusesUnusableTokens covers the answers a request can get before
// any verb runs: an unknown token, a spent one, one minted for another endpoint,
// and an empty command.
func TestFrontDoorRefusesUnusableTokens(t *testing.T) {
	t.Parallel()
	h, tokens := frontDoorHarness(t)
	socket := frontDoor(t, h)
	command := "git-upload-pack 'demo.git'"

	exec := func(t *testing.T, hello sshwire.Hello) (string, string, int, error) {
		t.Helper()
		var out, errOut bytes.Buffer
		code, err := sshwire.Exec(socket, hello, nil, &out, &errOut)
		return out.String(), errOut.String(), code, err
	}

	// Unknown.
	if _, _, _, err := exec(t, sshwire.Hello{Session: "not-a-token", Command: command, Remote: testConnection}); err == nil {
		t.Error("an unknown token was accepted")
	}

	// Minted for another endpoint: refused, and the token is spent rather than
	// left available for the rest of its minute.
	token, err := tokens.Mint(sshsession.Token{Account: "writer", Client: testConnection}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := exec(t, sshwire.Hello{Session: token, Command: command, Remote: "198.51.100.9 4242 192.0.2.10 22"}); err == nil {
		t.Error("a token minted for another endpoint was accepted")
	}
	if _, _, _, err := exec(t, sshwire.Hello{Session: token, Command: command, Remote: testConnection}); err == nil {
		t.Error("the refused token was still usable")
	}

	// A valid token, spent by the first real request.
	token, err = tokens.Mint(sshsession.Token{Account: "writer", Client: testConnection}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := exec(t, sshwire.Hello{Session: token, Command: "vole-whoami", Remote: testConnection}); err != nil {
		t.Fatalf("a good token was refused: %v", err)
	}
	if _, _, _, err := exec(t, sshwire.Hello{Session: token, Command: "vole-whoami", Remote: testConnection}); err == nil {
		t.Error("a spent token was accepted")
	}

	// No command: a connection that asked for a shell.
	token, err = tokens.Mint(sshsession.Token{Account: "writer", Client: testConnection}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := exec(t, sshwire.Hello{Session: token, Command: "", Remote: testConnection}); err == nil {
		t.Error("a request with no command was accepted")
	}
}

// TestLocalTransportFinishSurvivesUnreadInput checks that a session which ends
// without consuming the client's input still delivers a clean EOF after its
// last frame. Closing the socket with input queued makes Linux reset the
// connection, which can lose the exit status the client is waiting for.
func TestLocalTransportFinishSurvivesUnreadInput(t *testing.T) {
	t.Parallel()
	path := filepath.Join(shortTempDir(t), "s.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })

	unread := make(chan struct{})
	serverDone := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		if err := sshwire.WriteFrame(conn, sshwire.KindStdout, []byte("done")); err != nil {
			serverDone <- err
			return
		}
		<-unread
		finishLocal(conn)
		serverDone <- nil
	}()

	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(bytes.Repeat([]byte("x"), 1024)); err != nil {
		t.Fatalf("write input: %v", err)
	}
	close(unread)

	kind, payload, err := sshwire.ReadFrame(conn)
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	if kind != sshwire.KindStdout || string(payload) != "done" {
		t.Fatalf("frame = %q %q, want stdout done", kind, payload)
	}
	if _, _, err := sshwire.ReadFrame(conn); !errors.Is(err, io.EOF) {
		t.Fatalf("connection ended with %v, want EOF", err)
	}
	conn.Close()
	if err := <-serverDone; err != nil {
		t.Fatalf("server: %v", err)
	}
}

// TestLocalSessionSplitsAndSeparatesStreams checks the transport itself: a write
// larger than one frame arrives whole, and stderr stays out of stdout.
func TestLocalSessionSplitsAndSeparatesStreams(t *testing.T) {
	t.Parallel()
	server, client := net.Pipe()
	sess := &localSession{conn: server}
	t.Cleanup(func() { server.Close(); client.Close() })

	big := bytes.Repeat([]byte("a"), sshwire.MaxFrame*2+7)
	go func() {
		_, _ = sess.Write(big)
		_, _ = sess.Stderr().Write([]byte("diagnostic"))
		sess.Exit(3)
	}()

	var out, errOut bytes.Buffer
	code := -1
	for {
		kind, payload, err := sshwire.ReadFrame(client)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		switch kind {
		case sshwire.KindStdout:
			out.Write(payload)
		case sshwire.KindStderr:
			errOut.Write(payload)
		case sshwire.KindExit:
			var exit sshwire.Exit
			if err := json.Unmarshal(payload, &exit); err != nil {
				t.Fatal(err)
			}
			code = exit.Code
			goto done
		}
	}
done:
	if out.Len() != len(big) || !bytes.Equal(out.Bytes(), big) {
		t.Errorf("stdout is %d bytes, want %d", out.Len(), len(big))
	}
	if errOut.String() != "diagnostic" {
		t.Errorf("stderr %q", errOut.String())
	}
	if code != 3 {
		t.Errorf("exit %d, want 3", code)
	}
}

package ssh

// The SSH listener is the only write transport, so it is the one place an
// anonymous client can spend instance resources before it has proved anything.
// These tests hold a connection without handshaking, open channels without using
// them, and send a request line larger than the service will parse — the three
// shapes of a flood — and assert that each is bounded rather than absorbed.

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"
	"rodent.software/vole/internal/secure"
)

// readUntil is a bounded read of whatever the server says before it hangs up.
func readUntil(t *testing.T, c net.Conn) string {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	raw, _ := io.ReadAll(io.LimitReader(c, 4096))
	return string(raw)
}

// A client that opens a socket and sends nothing must be cut off by the handshake
// deadline, and the connection slot has to come back when it is.
func TestHandshakeSlowlorisIsCutOff(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, func(c *Config) {
		c.HandshakeTimeout = 150 * time.Millisecond
		c.MaxConnections = 1
	})

	idle, err := net.Dial("tcp", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()

	// The only slot is taken by the idle connection, so the next one is refused
	// without a handshake.
	refused, err := net.Dial("tcp", h.addr)
	if err != nil {
		t.Fatal(err)
	}
	if got := readUntil(t, refused); got != "" {
		t.Fatalf("the refused connection was answered: %q", got)
	}
	if _, err := refused.Read(make([]byte, 1)); err == nil {
		t.Fatal("the refused connection stayed open")
	}
	refused.Close()

	// The slowloris is dropped when its handshake deadline passes. The server has
	// already written its version banner, so the connection is read to the end
	// rather than once.
	start := time.Now()
	_ = idle.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 512)
	for {
		if _, err := idle.Read(buf); err != nil {
			if errors.Is(err, io.EOF) {
				break // the server hung up
			}
			t.Fatalf("the idle connection was not closed: %v", err)
		}
	}
	if waited := time.Since(start); waited > 3*time.Second {
		t.Fatalf("the idle connection was held for %s", waited)
	}
	// ...and its slot comes back: a real client can still connect.
	deadline := time.Now().Add(5 * time.Second)
	for {
		client, err := xssh.Dial("tcp", h.addr, &xssh.ClientConfig{
			User:            "git",
			Auth:            []xssh.AuthMethod{publicKey(t, h.keyPath)},
			HostKeyCallback: xssh.InsecureIgnoreHostKey(),
			Timeout:         2 * time.Second,
		})
		if err == nil {
			client.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the connection slot never came back: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// One connection may hold only so many session channels. Past the cap the server
// rejects the channel rather than starting a goroutine for it.
func TestChannelFloodIsRejected(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.dial(t, h.keyPath)

	open := make([]*xssh.Session, 0, maxChannelsPerConnection)
	for i := 0; i < maxChannelsPerConnection; i++ {
		sess, err := client.NewSession()
		if err != nil {
			t.Fatalf("session %d of %d was refused: %v", i+1, maxChannelsPerConnection, err)
		}
		open = append(open, sess)
	}
	defer func() {
		for _, s := range open {
			s.Close()
		}
	}()

	if sess, err := client.NewSession(); err == nil {
		sess.Close()
		t.Fatalf("%d channels were accepted, want at most %d",
			maxChannelsPerConnection+1, maxChannelsPerConnection)
	}

	// Closing one releases a slot, so the cap is a bound on concurrency and not a
	// lifetime budget.
	open[0].Close()
	open = open[1:]
	deadline := time.Now().Add(5 * time.Second)
	for {
		sess, err := client.NewSession()
		if err == nil {
			sess.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("a closed channel did not release its slot: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The exec line is the client's only payload. A command far longer than any git
// verb is refused before it is parsed.
func TestOversizedCommandIsRefused(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	client := h.dial(t, h.keyPath)

	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	out, err := sess.CombinedOutput(strings.Repeat("a", maxCommandBytes+1))
	if err == nil {
		t.Fatalf("an oversized command was accepted: %q", out)
	}
	if !strings.Contains(string(out), "longer than") {
		t.Fatalf("the refusal does not say why: %q", out)
	}
}

// A runner request is a few hundred bytes. The bound is per line, and crossing it
// ends the session with an error rather than growing with the client's input.
func TestRunnerRequestLineIsBounded(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.runner(t, h.keyPath)

	// A --repos list is a field a client can grow without bound, and every name in
	// it would otherwise be looked up.
	huge := runnerRequest{Op: "lease", Repos: []string{
		strings.Repeat("r", int(maxRunnerRequestBytes)+1024),
	}}
	if err := c.enc.Encode(huge); err != nil {
		t.Fatal(err)
	}
	var rep runnerReply
	if err := c.dec.Decode(&rep); err != nil {
		t.Fatalf("no reply to the oversized request: %v", err)
	}
	if rep.Op != "error" || !strings.Contains(rep.Error, "must fit") {
		t.Fatalf("reply = %+v, want an error naming the bound", rep)
	}
}

// The chunked reader exists so json.Decoder's buffering cannot hide a large
// request, and so the bound is per line rather than per session.
func TestLineLimitReaderIsPerLine(t *testing.T) {
	t.Parallel()
	lim := &lineLimitReader{r: strings.NewReader(`{"a":1}` + "\n" + `{"b":2}` + "\n"), limit: 8}
	br := bufio.NewReader(lim)
	for i := 0; i < 2; i++ {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("line %d: %v", i+1, err)
		}
		if strings.TrimSpace(line) == "" {
			t.Fatalf("line %d was empty", i+1)
		}
	}
	if _, err := bufio.NewReader(&lineLimitReader{r: strings.NewReader(`{"longer":true}`), limit: 8}).
		ReadString('\n'); err == nil {
		t.Fatal("a line past the limit was accepted")
	}
}

// A saturated process pool turns the command away after a bounded wait instead of
// parking the session forever.
func TestGitProcessCapRefusesAfterAWait(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, func(c *Config) { c.MaxGitProcesses = 1 })
	srv := h.srv

	release, ok := srv.acquireGitProcess(time.Second)
	if !ok {
		t.Fatal("the only slot was not available")
	}
	start := time.Now()
	if _, ok := srv.acquireGitProcess(100 * time.Millisecond); ok {
		t.Fatal("a second process was started with the pool full")
	}
	if waited := time.Since(start); waited < 100*time.Millisecond || waited > 2*time.Second {
		t.Fatalf("waited %s for a slot, want a bounded wait", waited)
	}
	release()
	if _, ok := srv.acquireGitProcess(time.Second); !ok {
		t.Fatal("the slot was not released")
	}
}

// The host key is the instance's long-term secret. A key left readable by other
// accounts is corrected when the server loads it, and the correction is not
// silent.
func TestLooseHostKeyModeIsTightened(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "host_key")
	if _, err := loadOrCreateHostKey(path, discardLogger()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrCreateHostKey(path, discardLogger()); err != nil {
		t.Fatalf("a group/world-readable host key did not load: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != secure.FileMode {
		t.Fatalf("host key mode = %04o, want %04o", st.Mode().Perm(), secure.FileMode)
	}
}

// discardLogger is a logger that keeps the "tightened permissions" line out of
// the test output.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// The handshake is the one part of a connection with a deadline, and it has to
// come off when the handshake completes: an idle session that outlived the bound
// would be cut in the middle of its work.
//
// The test reads the deadlines the server set rather than sleeping past one. That
// is what makes it a test of this property and not of the machine: waiting for a
// short deadline fails on a loaded host for having cut the test's own handshake,
// which says nothing about whether the deadline was cleared. Deleting the clearing
// in serveConn fails this test directly.
func TestHandshakeDeadlineIsClearedForTheSession(t *testing.T) {
	t.Parallel()
	h, rec := newRecordingHarness(t, func(c *Config) { c.HandshakeTimeout = 30 * time.Second })
	client := h.dial(t, h.keyPath)

	sess, err := client.NewSession()
	if err != nil {
		t.Fatalf("a session after the handshake: %v", err)
	}
	defer sess.Close()

	seen := rec.first(t).deadlinesSeen()
	if len(seen) < 2 {
		t.Fatalf("the server set %d deadlines on the connection, want the handshake bound and its removal", len(seen))
	}
	if seen[0].IsZero() {
		t.Fatal("the handshake ran with no deadline, so an idle client could hold it open")
	}
	if !seen[len(seen)-1].IsZero() {
		t.Fatalf("the deadline was not cleared after the handshake: %v", seen)
	}

	// And the session is usable once the bound is gone, which is what an idle
	// session depends on.
	out, err := sess.Output("vole-whoami")
	if err != nil {
		t.Fatalf("the session did not run after the handshake: %v", err)
	}
	if !strings.Contains(string(out), "writer") {
		t.Fatalf("vole-whoami answered %q", out)
	}
}

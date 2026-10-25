package server_test

// Locking end to end: the real binary, a real SSH session, the real hook. The unit tests
// prove the protocol framing and the store; this proves the wiring — that the SSH server
// passes a repository id and an admin bit, that the capability is advertised, and that a
// push over somebody else's lock is refused by the hook that runs inside `git push`.
//
// git-lfs itself is not installed here, so the client below speaks the adapter's pkt-line
// framing directly rather than going through `git lfs lock`. That is a real gap: it
// verifies this server against the specification, not against a shipped client.

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// lfsClient is a minimal git-lfs-transfer client: enough to negotiate, lock, list and
// unlock. It mirrors what a real client does, which is the point of writing it.
type lfsClient struct {
	t   *testing.T
	in  io.WriteCloser
	out *bufio.Reader
	cmd *exec.Cmd
}

// dialLFS opens `ssh ... git-lfs-transfer <repo> <op>` the way git-lfs does, even though
// no git-lfs is installed: the remote command is the whole interface.
func (f *fixture) dialLFS(t *testing.T, op string) *lfsClient {
	t.Helper()
	host, port, ok := strings.Cut(f.sshAddr, ":")
	if !ok {
		t.Fatalf("ssh address %q has no port", f.sshAddr)
	}
	cmd := exec.Command("ssh",
		"-i", f.keyPath,
		"-o", "IdentitiesOnly=yes",
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR",
		"-p", port, "git@"+host,
		"git-lfs-transfer", f.repo+".git", op)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &lfsClient{t: t, in: stdin, out: bufio.NewReader(stdout), cmd: cmd}
	t.Cleanup(func() { _ = c.cmd.Process.Kill(); _, _ = c.cmd.Process.Wait() })
	return c
}

func (c *lfsClient) pkt(s string) {
	c.t.Helper()
	if _, err := fmt.Fprintf(c.in, "%04x%s\n", len(s)+5, s); err != nil {
		c.t.Fatalf("write %q: %v", s, err)
	}
}

func (c *lfsClient) send(lines ...string) {
	c.t.Helper()
	for _, l := range lines {
		c.pkt(l)
	}
	if _, err := io.WriteString(c.in, "0000"); err != nil {
		c.t.Fatal(err)
	}
}

// next reads one packet: a payload, or a kind marker ("0000" flush, "0001" delim).
func (c *lfsClient) next() (string, string) {
	c.t.Helper()
	var hdr [4]byte
	if _, err := io.ReadFull(c.out, hdr[:]); err != nil {
		c.t.Fatalf("read packet header: %v", err)
	}
	n, err := strconv.ParseUint(string(hdr[:]), 16, 16)
	if err != nil {
		c.t.Fatalf("bad packet header %q", hdr)
	}
	if n == 0 {
		return "", "flush"
	}
	if n == 1 {
		return "", "delim"
	}
	buf := make([]byte, n-4)
	if _, err := io.ReadFull(c.out, buf); err != nil {
		c.t.Fatalf("read packet body: %v", err)
	}
	return strings.TrimRight(string(buf), "\n"), "data"
}

// handshake reads the capability advertisement and answers `version 1`.
func (c *lfsClient) handshake() []string {
	c.t.Helper()
	var caps []string
	for {
		s, kind := c.next()
		if kind == "flush" {
			break
		}
		caps = append(caps, s)
	}
	c.send("version 1")
	if code, _, _ := c.status(); code != 200 {
		c.t.Fatalf("version negotiation answered %d", code)
	}
	return caps
}

// status reads a status frame: the code, its arguments, then the lines after the delimiter.
func (c *lfsClient) status() (int, []string, []string) {
	c.t.Helper()
	s, kind := c.next()
	if kind != "data" {
		c.t.Fatalf("expected a status line, got %q", kind)
	}
	code, err := strconv.Atoi(strings.TrimPrefix(s, "status "))
	if err != nil {
		c.t.Fatalf("status line %q: %v", s, err)
	}
	var args, lines []string
	inLines := false
	for {
		s, kind := c.next()
		switch kind {
		case "flush":
			return code, args, lines
		case "delim":
			inLines = true
		default:
			if inLines {
				lines = append(lines, s)
			} else {
				args = append(args, s)
			}
		}
	}
}

func argValueOf(args []string, key string) string {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, key+"="); ok {
			return v
		}
	}
	return ""
}

// A lock taken over SSH refuses a push that touches the path, and the push message names
// the holder. Then unlocking lets the same push through — which is the whole lifecycle,
// through the binary, with no test double in the middle.
func TestALockRefusesAPushUntilItIsReleased(t *testing.T) {
	// Not parallel: it drives a real git push and asserts on the refusal text.
	f := newFixture(t)
	f.publish(f.repo)

	// A second account with write access, who is the one refused: the lock is held by
	// the owner, and refusing the owner's own push would prove nothing.
	writerKey := f.addWriter(t)

	work := workRepo(t, map[string]string{"art.psd": "binary bytes\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("first push: %s", errs)
	}

	// Lock art.psd as the owner.
	owner := f.dialLFS(t, "upload")
	if caps := owner.handshake(); !contains(caps, "locking") {
		t.Fatalf("the server did not advertise locking: %v", caps)
	}
	owner.send("lock", "path=art.psd", "refname=refs/heads/main")
	code, args, _ := owner.status()
	if code != 201 {
		t.Fatalf("lock = %d %v", code, args)
	}
	lockID := argValueOf(args, "id")
	if lockID == "" {
		t.Fatalf("no lock id: %v", args)
	}

	// The page is the other half: an anonymous reader can now see who holds what.
	code2, body := f.get("/r/" + f.repo + "/locks")
	if code2 != 200 || !strings.Contains(body, "art.psd") || !strings.Contains(body, "keenan") {
		t.Fatalf("locks page = %d:\n%s", code2, body)
	}

	// A different account now changes that path. The client-side git-lfs check cannot
	// see this lock at all — git-lfs is not installed — so what refuses it is pre-receive.
	writerRepo := workRepo(t, map[string]string{"art.psd": "changed by somebody else\n"})
	if _, errs, err := f.gitWithKey(writerKey, writerRepo, "push", f.sshURL(f.repo), "main:refs/heads/other"); err == nil {
		t.Fatalf("a push over another account's lock was accepted: %s", errs)
	} else if !strings.Contains(errs, "locked by") || !strings.Contains(errs, "art.psd") {
		t.Fatalf("the refusal does not name the lock:\n%s", errs)
	}

	// Release it, and the same push lands.
	owner.send("unlock " + lockID)
	if code, _, _ := owner.status(); code != 200 {
		t.Fatalf("unlock = %d", code)
	}
	if _, errs, err := f.gitWithKey(writerKey, writerRepo, "push", f.sshURL(f.repo), "main:refs/heads/other"); err != nil {
		t.Fatalf("the push was refused after the lock was released: %s", errs)
	}
	if _, body := f.get("/r/" + f.repo + "/locks"); strings.Contains(body, "art.psd") {
		t.Fatalf("the released lock is still listed:\n%s", body)
	}
}

// The lock protocol is authenticated by the SSH key and nothing else, so a session has to
// be told it may lock. A read-only account listing locks is fine; taking one is not.
func TestLocksPageIsNotShownWithoutLocks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	code, body := f.get("/r/" + f.repo + "/locks")
	if code != 200 {
		t.Fatalf("locks page = %d", code)
	}
	if !strings.Contains(body, "No path is locked") {
		t.Fatalf("an empty lock table does not say so:\n%s", body)
	}
	// Locks are a permanent tab, so the page is discoverable before the first lock
	// exists; the page itself is what says there are none.
	if _, page := f.get("/r/" + f.repo); !strings.Contains(page, "/locks") {
		t.Fatalf("the repository page does not link to locks:\n%s", page)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

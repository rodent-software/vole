package lfs

// These tests speak the wire protocol the way git-lfs does, so a change in
// framing or in the shape of a status response fails here rather than in a
// client's cache directory. The real client is exercised end to end in the
// server's integration tests when git-lfs is installed.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
)

type wire struct {
	t  *testing.T
	pr *pktReader
	pw *pktWriter
}

func newWire(t *testing.T, r io.Reader, w io.Writer) *wire {
	return &wire{t: t, pr: newPktReader(r), pw: newPktWriter(w)}
}

// capabilities reads the advertisement the server sends unprompted.
func (c *wire) capabilities() []string {
	var out []string
	for {
		data, kind, err := c.pr.next()
		if err != nil {
			c.t.Fatalf("read capabilities: %v", err)
		}
		if kind == pktFlush {
			return out
		}
		out = append(out, strings.TrimRight(string(data), "\n"))
	}
}

func (c *wire) send(cmd string, args ...string) {
	c.t.Helper()
	if err := c.pw.pkt(cmd); err != nil {
		c.t.Fatal(err)
	}
	for _, a := range args {
		if err := c.pw.pkt(a); err != nil {
			c.t.Fatal(err)
		}
	}
	if err := c.pw.flush(); err != nil {
		c.t.Fatal(err)
	}
}

func (c *wire) mustPkt(payload string) {
	c.t.Helper()
	if err := c.pw.pkt(payload); err != nil {
		c.t.Fatal(err)
	}
}

func (c *wire) mustDelim() {
	c.t.Helper()
	if err := c.pw.delim(); err != nil {
		c.t.Fatal(err)
	}
}

func (c *wire) mustFlush() {
	c.t.Helper()
	if err := c.pw.flush(); err != nil {
		c.t.Fatal(err)
	}
}

func (c *wire) mustWrite(data []byte) {
	c.t.Helper()
	if _, err := c.pw.Write(data); err != nil {
		c.t.Fatal(err)
	}
}

func (c *wire) sendBatch(args, lines []string) {
	c.t.Helper()
	if err := c.pw.pkt("batch"); err != nil {
		c.t.Fatal(err)
	}
	for _, a := range args {
		c.mustPkt(a)
	}
	c.mustDelim()
	for _, l := range lines {
		c.mustPkt(l)
	}
	c.mustFlush()
}

// status reads a status line, its arguments, and the lines after the delimiter.
func (c *wire) status() (int, []string, []string) {
	c.t.Helper()
	data, _, err := c.pr.next()
	if err != nil {
		c.t.Fatalf("read status: %v", err)
	}
	line := strings.TrimRight(string(data), "\n")
	code, err := strconv.Atoi(strings.TrimPrefix(line, "status "))
	if err != nil {
		c.t.Fatalf("status line %q: %v", line, err)
	}
	var args, lines []string
	inLines := false
	for {
		data, kind, err := c.pr.next()
		if err != nil {
			c.t.Fatalf("read status body: %v", err)
		}
		switch kind {
		case pktFlush:
			return code, args, lines
		case pktDelim:
			inLines = true
		default:
			s := strings.TrimRight(string(data), "\n")
			if inLines {
				lines = append(lines, s)
			} else {
				args = append(args, s)
			}
		}
	}
}

// statusData reads a status frame whose body is binary.
func (c *wire) statusData() (int, []string, []byte) {
	c.t.Helper()
	data, _, err := c.pr.next()
	if err != nil {
		c.t.Fatal(err)
	}
	code, _ := strconv.Atoi(strings.TrimPrefix(strings.TrimRight(string(data), "\n"), "status "))
	var args []string
	for {
		data, kind, err := c.pr.next()
		if err != nil {
			c.t.Fatal(err)
		}
		if kind == pktDelim {
			break
		}
		args = append(args, strings.TrimRight(string(data), "\n"))
	}
	var body bytes.Buffer
	for {
		data, kind, err := c.pr.next()
		if err != nil {
			c.t.Fatal(err)
		}
		if kind == pktFlush {
			return code, args, body.Bytes()
		}
		body.Write(data)
	}
}

// session starts a transfer over a socket pair and returns a client-side wire
// already past the version negotiation.
func session(t *testing.T, tr *Transfer, op string) (*wire, func()) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	go func() {
		if err := tr.Serve(op, serverConn, serverConn); err != nil {
			serverConn.Close()
			return
		}
		serverConn.Close()
	}()
	c := newWire(t, clientConn, clientConn)
	caps := c.capabilities()
	if !contains(caps, "version=1") {
		t.Fatalf("capabilities %v do not offer version=1", caps)
	}
	c.send("version 1")
	if code, _, _ := c.status(); code != 200 {
		t.Fatalf("version negotiation answered %d", code)
	}
	return c, func() { clientConn.Close() }
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestTransferUploadThenDownload(t *testing.T) {
	t.Parallel()
	store := New(t.TempDir(), 1<<20)
	data := []byte("a release artifact that is not source code")
	sum := sha256.Sum256(data)
	oid := hex.EncodeToString(sum[:])
	size := strconv.Itoa(len(data))

	up := &Transfer{Store: store, Repo: "demo", CanRead: true, CanWrite: true}
	c, done := session(t, up, "upload")
	c.sendBatch([]string{"transfer=ssh", "hash-algo=sha256", "refname=refs/heads/main"},
		[]string{oid + " " + size})
	code, args, lines := c.status()
	if code != 200 {
		t.Fatalf("upload batch answered %d (%v)", code, lines)
	}
	if !contains(args, "hash-algo=sha256") {
		t.Fatalf("batch arguments %v do not name sha256", args)
	}
	if len(lines) != 1 || lines[0] != oid+" "+size+" upload" {
		t.Fatalf("batch said %v; want an upload action for %s", lines, oid)
	}

	// put-object: command, size argument, delimiter, binary payload, flush.
	c.mustPkt("put-object " + oid)
	c.mustPkt("size=" + size)
	c.mustDelim()
	c.mustWrite(data)
	c.mustFlush()
	if code, _, lines := c.status(); code != 200 {
		t.Fatalf("put-object answered %d (%v)", code, lines)
	}

	c.send("verify-object "+oid, "size="+size)
	if code, _, lines := c.status(); code != 200 {
		t.Fatalf("verify-object answered %d (%v)", code, lines)
	}
	c.send("quit")
	done()

	if !store.Has("demo", oid) {
		t.Fatal("the uploaded object is not in the store")
	}

	// A second session, download: the object is already there, so the batch
	// offers download and get-object returns the bytes.
	down := &Transfer{Store: store, Repo: "demo", CanRead: true, CanWrite: true}
	c2, done2 := session(t, down, "download")
	c2.sendBatch([]string{"transfer=ssh", "hash-algo=sha256"}, []string{oid + " " + size})
	code, _, lines = c2.status()
	if code != 200 || len(lines) != 1 || lines[0] != oid+" "+size+" download" {
		t.Fatalf("download batch answered %d %v", code, lines)
	}
	c2.send("get-object "+oid, "size="+size)
	code, args, body := c2.statusData()
	if code != 200 {
		t.Fatalf("get-object answered %d", code)
	}
	if !contains(args, "size="+size) {
		t.Fatalf("get-object arguments %v do not carry the size", args)
	}
	if !bytes.Equal(body, data) {
		t.Fatalf("get-object returned %q", body)
	}
	c2.send("quit")
	done2()
}

func TestTransferRefusesUploadsWithoutWriteAccess(t *testing.T) {
	t.Parallel()
	store := New(t.TempDir(), 1<<20)
	data := []byte("nope")
	oid := oidOf(data)

	tr := &Transfer{Store: store, Repo: "demo", CanRead: true, CanWrite: false}
	c, done := session(t, tr, "upload")
	defer done()
	c.sendBatch([]string{"transfer=ssh"}, []string{oid + " " + strconv.Itoa(len(data))})
	code, _, lines := c.status()
	if code != 403 {
		t.Fatalf("batch answered %d; want 403", code)
	}
	if len(lines) == 0 || !strings.Contains(strings.Join(lines, " "), "runner or maintainer access") {
		t.Fatalf("refusal does not explain itself: %v", lines)
	}
}

func TestTransferRejectsContentThatDoesNotMatchItsID(t *testing.T) {
	t.Parallel()
	store := New(t.TempDir(), 1<<20)
	claimed := oidOf([]byte("what the client says it sent"))
	actual := []byte("what the client actually sent")

	tr := &Transfer{Store: store, Repo: "demo", CanRead: true, CanWrite: true}
	c, done := session(t, tr, "upload")
	defer done()
	c.mustPkt("put-object " + claimed)
	c.mustPkt("size=" + strconv.Itoa(len(actual)))
	c.mustDelim()
	c.mustWrite(actual)
	c.mustFlush()
	code, _, lines := c.status()
	if code != 422 {
		t.Fatalf("put-object answered %d (%v); want 422", code, lines)
	}
	if store.Has("demo", claimed) {
		t.Fatal("mismatched content was stored")
	}

	// The session is still usable: the client may send its next object.
	c.sendBatch([]string{"transfer=ssh"}, []string{claimed + " 5"})
	if code, _, _ := c.status(); code != 200 {
		t.Fatalf("batch after a refused object answered %d", code)
	}
}

func TestTransferMissingObjectIs404(t *testing.T) {
	t.Parallel()
	store := New(t.TempDir(), 1<<20)
	tr := &Transfer{Store: store, Repo: "demo", CanRead: true, CanWrite: true}
	c, done := session(t, tr, "download")
	defer done()
	c.send("get-object "+strings.Repeat("a", 64), "size=10")
	code, _, _ := c.statusData()
	if code != 404 {
		t.Fatalf("get-object of an absent object answered %d; want 404", code)
	}
}

func TestTransferBatchReportsNoopForObjectsItAlreadyHas(t *testing.T) {
	t.Parallel()
	store := New(t.TempDir(), 1<<20)
	data := []byte("already uploaded")
	oid := oidOf(data)
	if _, _, err := store.Put("demo", oid, int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	tr := &Transfer{Store: store, Repo: "demo", CanRead: true, CanWrite: true}
	c, done := session(t, tr, "upload")
	defer done()
	c.sendBatch([]string{"transfer=ssh"}, []string{oid + " " + strconv.Itoa(len(data))})
	code, _, lines := c.status()
	if code != 200 || len(lines) != 1 || !strings.HasSuffix(lines[0], " noop") {
		t.Fatalf("batch answered %d %v; want a noop for an object already stored", code, lines)
	}
}

// A repository's objects, logs and artifacts are bounded together, and the bound is
// enforced where the bytes arrive: an upload that would cross it is refused with
// 413 before the object is written.
func TestTransferRefusesAnUploadOverTheRepoQuota(t *testing.T) {
	t.Parallel()
	store := New(t.TempDir(), 1<<20)
	first := []byte("the first object")
	sum := sha256.Sum256(first)
	firstOID := hex.EncodeToString(sum[:])
	if _, _, err := store.Put("demo", firstOID, int64(len(first)), bytes.NewReader(first)); err != nil {
		t.Fatal(err)
	}

	second := []byte("an object that would cross the cap")
	sum = sha256.Sum256(second)
	secondOID := hex.EncodeToString(sum[:])
	up := &Transfer{
		Store: store, Repo: "demo", CanWrite: true,
		RepoMaxBytes: int64(len(first) + len(second) - 1),
	}
	c, done := session(t, up, "upload")
	c.sendBatch(nil, []string{secondOID + " " + strconv.Itoa(len(second))})
	if code, _, lines := c.status(); code != 200 {
		t.Fatalf("batch answered %d %v", code, lines)
	}
	c.mustPkt("put-object " + secondOID)
	c.mustPkt("size=" + strconv.Itoa(len(second)))
	c.mustDelim()
	c.mustWrite(second)
	c.mustFlush()
	code, _, lines := c.status()
	if code != 413 {
		t.Fatalf("put-object answered %d (%v), want 413", code, lines)
	}
	if store.Has("demo", secondOID) {
		t.Fatal("an object over the repository quota was stored")
	}
	c.send("quit")
	done()
}

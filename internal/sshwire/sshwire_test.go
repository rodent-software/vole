package sshwire

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFramesRoundTrip(t *testing.T) {
	for _, payload := range [][]byte{nil, []byte("x"), bytes.Repeat([]byte("a"), MaxFrame)} {
		var buf bytes.Buffer
		if err := WriteFrame(&buf, KindStdout, payload); err != nil {
			t.Fatalf("%d-byte frame: %v", len(payload), err)
		}
		kind, got, err := ReadFrame(&buf)
		if err != nil {
			t.Fatalf("%d-byte frame: %v", len(payload), err)
		}
		if kind != KindStdout || !bytes.Equal(got, payload) {
			t.Fatalf("%d-byte frame came back as %q, %d bytes", len(payload), kind, len(got))
		}
	}
}

func TestOversizedFramesAreRefused(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteFrame(&buf, KindStdout, bytes.Repeat([]byte("a"), MaxFrame+1)); err == nil {
		t.Error("a frame larger than MaxFrame was written")
	}

	// A length this side never sent, which is what a broken peer would do: refuse
	// it before allocating the payload.
	var head [5]byte
	head[0] = byte(KindStdout)
	binary.BigEndian.PutUint32(head[1:], MaxFrame+1)
	if _, _, err := ReadFrame(bytes.NewReader(head[:])); err == nil {
		t.Error("an oversized length was accepted")
	}
}

// TestExecRunsOneSession drives the client against a listener that answers by
// hand, which is what `vole serve` will do: the client's input arrives, then
// stdout, stderr, and a status.
func TestExecRunsOneSession(t *testing.T) {
	srv := serveOnce(t, func(t *testing.T, conn net.Conn) {
		if err := WriteJSON(conn, KindAccept, Accept{OK: true}); err != nil {
			t.Error(err)
			return
		}
		var in bytes.Buffer
		for {
			kind, payload, err := ReadFrame(conn)
			if err != nil {
				t.Errorf("read: %v", err)
				return
			}
			if kind == KindStdinEOF {
				break
			}
			if kind != KindStdin {
				t.Errorf("unexpected %q frame before end of input", string(rune(kind)))
				return
			}
			in.Write(payload)
		}
		_ = WriteFrame(conn, KindStdout, append([]byte("saw "), in.Bytes()...))
		_ = WriteFrame(conn, KindStderr, []byte("a warning"))
		_ = WriteJSON(conn, KindExit, Exit{Code: 129})
	})

	var out, errOut bytes.Buffer
	hello := Hello{Session: "tok", Command: "git-upload-pack 'demo.git'", Remote: "203.0.113.5 4242 192.0.2.10 22"}
	code, err := Exec(srv.socket, hello, strings.NewReader("hello"), &out, &errOut)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if code != 129 {
		t.Errorf("exit %d, want 129", code)
	}
	if out.String() != "saw hello" {
		t.Errorf("stdout %q", out.String())
	}
	if errOut.String() != "a warning" {
		t.Errorf("stderr %q", errOut.String())
	}
	if got := srv.hello(t); got != hello {
		t.Errorf("the hello lost fields: %+v", got)
	}
}

func TestExecReportsARefusal(t *testing.T) {
	srv := serveOnce(t, func(t *testing.T, conn net.Conn) {
		_ = WriteJSON(conn, KindAccept, Accept{Error: "this session token was already spent"})
	})
	_, err := Exec(srv.socket, Hello{Session: "tok"}, nil, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "already spent") {
		t.Fatalf("exec = %v, want the refusal's reason", err)
	}
}

func TestExecWithoutASocket(t *testing.T) {
	if _, err := Exec(filepath.Join(t.TempDir(), "missing.sock"), Hello{Session: "tok"}, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("a session with no socket reached something")
	}
	if _, err := Exec("", Hello{Session: "tok"}, nil, io.Discard, io.Discard); err == nil {
		t.Fatal("an empty socket path was accepted")
	}
}

func TestExecWithoutAnExitStatusFails(t *testing.T) {
	srv := serveOnce(t, func(t *testing.T, conn net.Conn) {
		_ = WriteJSON(conn, KindAccept, Accept{OK: true})
		_ = WriteFrame(conn, KindStdout, []byte("partial"))
		// Read the client's end-of-input before ending the connection. Closing
		// with input still queued makes the kernel reset the socket, which can
		// race the client's last read and hide the missing-status path this test
		// is about.
		drainInput(conn)
		// Then the connection ends, which a command that crashed would do.
	})
	_, err := Exec(srv.socket, Hello{Session: "tok"}, nil, io.Discard, io.Discard)
	if err == nil {
		t.Fatal("a session that ended without a status was reported as complete")
	}
	if !strings.Contains(err.Error(), "without an exit status") {
		t.Errorf("error %q does not say what was missing", err)
	}
}

// drainInput consumes the client's input frames until end-of-input or an error.
func drainInput(conn net.Conn) {
	for {
		kind, _, err := ReadFrame(conn)
		if err != nil || kind == KindStdinEOF {
			return
		}
	}
}

// fakeServer is one accepted connection, answered by a test.
type fakeServer struct {
	socket string
	ln     net.Listener
	got    chan Hello
}

// serveOnce starts a Unix listener and answers one connection with fn.
func serveOnce(t *testing.T, fn func(*testing.T, net.Conn)) *fakeServer {
	t.Helper()
	// macOS caps a Unix socket path at 103 bytes, and t.TempDir names the
	// directory after the test, which can already be past the limit. A short,
	// nameless directory keeps the socket bindable on every platform.
	dir, err := os.MkdirTemp("", "sshwire-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s := &fakeServer{socket: filepath.Join(dir, "ssh.sock"), got: make(chan Hello, 1)}
	ln, err := net.Listen("unix", s.socket)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s.ln = ln
	t.Cleanup(func() { ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var hello Hello
		if kind, payload, err := ReadFrame(conn); err == nil && kind == KindHello {
			_ = json.Unmarshal(payload, &hello)
		}
		s.got <- hello
		fn(t, conn)
	}()
	return s
}

// hello waits for the request the client sent.
func (s *fakeServer) hello(t *testing.T) Hello {
	t.Helper()
	select {
	case h := <-s.got:
		return h
	case <-time.After(10 * time.Second):
		t.Fatal("the client never sent a hello")
		return Hello{}
	}
}

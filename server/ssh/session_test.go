package ssh

// The exec verbs run on a Session, not on an SSH channel. These tests are what
// hold that seam to its promise: the same command, the same bytes on both
// streams, and the same exit status with no SSH connection in the picture.

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	xssh "golang.org/x/crypto/ssh"
)

// memorySession is a Session with nothing behind it. It is the shape a second
// transport will take, kept here so a handler cannot quietly grow a dependency
// on a channel it will not have.
type memorySession struct {
	stdin  bytes.Buffer
	stdout bytes.Buffer
	stderr bytes.Buffer

	accepted bool
	exited   bool
	code     int
	closed   bool
}

func (s *memorySession) Read(p []byte) (int, error)  { return s.stdin.Read(p) }
func (s *memorySession) Write(p []byte) (int, error) { return s.stdout.Write(p) }
func (s *memorySession) Stderr() io.Writer           { return &s.stderr }
func (s *memorySession) CloseWrite() error           { return nil }
func (s *memorySession) Close() error                { s.closed = true; return nil }

func (s *memorySession) Accept() error { s.accepted = true; return nil }

func (s *memorySession) Exit(code int) {
	s.exited, s.code = true, code
}

// TestVerbsRunOnALocalSession drives the same two commands over SSH and over a
// Session that is not an SSH channel, then compares everything the client would
// see. It is the equivalence test the front door needs, at the size the seam has
// today: one read-only identity query and one git read, so both the in-process
// and the subprocess path are exercised.
func TestVerbsRunOnALocalSession(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	work := workRepo(t)
	if _, errs, err := h.git(work, h.keyPath, "push", h.url(), "main:refs/heads/main"); err != nil {
		t.Fatalf("seed push failed: %v\n%s", err, errs)
	}

	for _, command := range []string{
		"vole-whoami",
		"git-upload-pack 'demo.git'",
	} {
		t.Run(command, func(t *testing.T) {
			// The SSH answer, which is the behaviour that must not change.
			client := h.dial(t, h.keyPath)
			sess, err := client.NewSession()
			if err != nil {
				t.Fatalf("new session: %v", err)
			}
			var remoteErr bytes.Buffer
			sess.Stderr = &remoteErr
			out, err := sess.Output(command)
			sess.Close()
			code := 0
			if err != nil {
				var exit *xssh.ExitError
				if !errors.As(err, &exit) {
					t.Fatalf("%q over SSH: %v", command, err)
				}
				code = exit.ExitStatus()
			}

			// The same command with no SSH channel underneath it.
			local := &memorySession{}
			h.srv.exec(local, command, "writer", "", "127.0.0.1:1")

			if !local.accepted {
				t.Errorf("%q: the exec request was never accepted", command)
			}
			if !local.exited {
				t.Errorf("%q: no exit status was reported", command)
			}
			if got, want := local.stdout.String(), string(out); got != want {
				t.Errorf("%q: local stdout differs from SSH\n local: %q\n   ssh: %q", command, got, want)
			}
			// git-upload-pack answers a client that closes stdin without a want
			// list with an error and status 128. That is the same on both paths,
			// which is the point: the local transport must not turn a hung-up
			// client into a different answer.
			if got, want := local.stderr.String(), remoteErr.String(); got != want {
				t.Errorf("%q: local stderr differs from SSH\n local: %q\n   ssh: %q", command, got, want)
			}
			if local.code != code {
				t.Errorf("%q: local exit %d, ssh exit %d", command, local.code, code)
			}
		})
	}
}

// TestRefusalRunsOnALocalSession covers the path every verb shares: a command
// that is refused is answered on the session with a status, and nothing runs.
func TestRefusalRunsOnALocalSession(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	local := &memorySession{}
	h.srv.exec(local, "cat /etc/passwd", "writer", "", "127.0.0.1:1")

	if !local.accepted || !local.exited {
		t.Fatalf("accepted=%v exited=%v; a refusal is still answered on the session", local.accepted, local.exited)
	}
	if local.code != 1 {
		t.Errorf("exit %d, want 1", local.code)
	}
	if strings.Contains(local.stdout.String(), "root:") {
		t.Errorf("the refused command ran: %q", local.stdout.String())
	}
	if !strings.Contains(local.stdout.String(), "not permitted") {
		t.Errorf("the refusal does not say why: %q", local.stdout.String())
	}
}

// TestSessionWithoutRequestAccepts covers the session the connection layer
// builds only to report that it refused a shell: there is no exec request to
// answer, and that is not an error.
func TestSessionWithoutRequestAccepts(t *testing.T) {
	t.Parallel()
	if err := (&sshSession{}).Accept(); err != nil {
		t.Fatalf("Accept with no request = %v, want nil", err)
	}
}

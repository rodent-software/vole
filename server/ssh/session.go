package ssh

// A session is the transport a verb runs on.
//
// Behind the exec verb are git, the admin API, secrets, runs, channels, LFS and
// the runner lease. They all need the same three things from the connection:
// stdin, stdout, a separate error stream, and two control messages — confirm the
// exec request, and report an exit status. None of that is specific to SSH.
//
// So the handlers take this interface rather than *xssh.Channel. sshSession is
// the only implementation that knows what an SSH channel is, which is what keeps
// a second transport from becoming a second copy of the access rules.

import (
	"io"

	xssh "golang.org/x/crypto/ssh"
)

// Session is one exec session: the streams a verb reads and writes, and the
// control messages it sends back.
type Session interface {
	io.Reader
	io.Writer
	// Stderr is the error stream, kept apart from stdout so a verb's output can be
	// redirected or piped without its diagnostics mixed in.
	Stderr() io.Writer
	// Accept confirms the exec request. A session built only to report a refusal
	// has no request to answer and returns nil.
	Accept() error
	// CloseWrite ends the output stream while leaving the input open, which is how
	// a client is told the command has finished writing.
	CloseWrite() error
	// Exit reports the command's exit status.
	Exit(code int)
	// Close ends the session.
	Close() error
}

// sshSession is the SSH transport: one session channel, and the exec request
// that opened it when there was one.
type sshSession struct {
	ch  xssh.Channel
	req *xssh.Request
}

func (s *sshSession) Read(p []byte) (int, error)  { return s.ch.Read(p) }
func (s *sshSession) Write(p []byte) (int, error) { return s.ch.Write(p) }
func (s *sshSession) Stderr() io.Writer           { return s.ch.Stderr() }
func (s *sshSession) CloseWrite() error           { return s.ch.CloseWrite() }
func (s *sshSession) Close() error                { return s.ch.Close() }

// Accept answers the exec request. sshd's client is the only party that reads
// the answer; a transport without a request does not have one to send.
func (s *sshSession) Accept() error {
	if s.req == nil {
		return nil
	}
	return s.req.Reply(true, nil)
}

// Exit sends the status an ssh client turns into its own exit code. It is
// best-effort: the channel may already be gone, and a caller reporting an exit
// status has nothing better to do about that than return.
func (s *sshSession) Exit(code int) {
	_, _ = s.ch.SendRequest("exit-status", false, xssh.Marshal(struct{ Status uint32 }{uint32(code)}))
}

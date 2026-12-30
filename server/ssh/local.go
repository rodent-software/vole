package ssh

// The front door's transport.
//
// sshd authenticates the key and runs a forced command as the `git` account,
// which has no access to the instance's data. That command (`vole ssh-exec`)
// hands the request to this process over a Unix socket, and this file turns the
// request back into the same Session the built-in listener produces. The verb
// that runs is the verb `exec` dispatches, with the account and the credential
// scope the token carries: one dispatch path, one set of access rules.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"rodent.software/vole/internal/sshwire"
)

// sweepInterval is how often expired tokens are dropped. Tokens live for a
// minute, so this keeps the table within about two minutes of rows; the mint
// path prunes as well, which bounds an instance that authenticates hard.
const sweepInterval = 30 * time.Second

// ServeLocal answers framed requests from the forced command until the listener
// is closed.
func (s *Server) ServeLocal(ln net.Listener) error {
	if s.cfg.Sessions == nil {
		return errors.New("ssh: the front door needs a session token store")
	}
	s.sweepOnce.Do(func() { go s.sweepSessions() })
	return s.accept(ln, s.handleLocal)
}

// sweepSessions drops tokens that expired without being spent: a connection
// that never reached the forced command, or one whose command never ran.
func (s *Server) sweepSessions() {
	t := time.NewTicker(sweepInterval)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case now := <-t.C:
			if n, err := s.cfg.Sessions.Prune(now.UTC()); err != nil {
				s.cfg.Log.Warn("ssh: cannot prune session tokens", "err", err)
			} else if n > 0 {
				s.cfg.Log.Debug("ssh: dropped expired session tokens", "count", n)
			}
		}
	}
}

// handleLocal serves one framed request. The handshake is a deadline-bounded
// hello, then the token, then the session: a connection that says nothing, or
// answers slowly, cannot hold a slot.
func (s *Server) handleLocal(conn net.Conn) {
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(s.cfg.handshakeTimeout())); err != nil {
		return
	}
	kind, payload, err := sshwire.ReadFrame(conn)
	if err != nil || kind != sshwire.KindHello {
		return
	}
	var hello sshwire.Hello
	if err := json.Unmarshal(payload, &hello); err != nil {
		return
	}
	if hello.Command == "" {
		s.refuseLocal(conn, "no command: this account runs no shell")
		return
	}

	tok, err := s.cfg.Sessions.Consume(hello.Session, hello.Remote, time.Now().UTC())
	if err != nil {
		s.cfg.Log.Error("ssh: cannot read the session token table", "err", err)
		s.refuseLocal(conn, "the instance cannot read its session store")
		return
	}
	if tok == nil {
		// One answer for unknown, spent, expired, and minted-for-somebody-else: a
		// caller that could tell them apart could probe the table.
		s.cfg.Log.Warn("ssh: refused a front door session", "remote", hello.Remote)
		s.refuseLocal(conn, "no session: the token is unknown, spent, expired, or was minted for another connection")
		return
	}

	// The request is answered before the command runs, so a client that is
	// waiting for an answer never confuses one with the command's output.
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return
	}
	if err := sshwire.WriteJSON(conn, sshwire.KindAccept, sshwire.Accept{OK: true}); err != nil {
		return
	}
	s.cfg.Log.Info("ssh front door", "user", tok.Account, "remote", hello.Remote)
	s.exec(&localSession{conn: conn}, hello.Command, tok.Account, tok.Key, hello.Remote)
	finishLocal(conn)
}

// finishLocal ends the output before closing the socket. Closing with input
// still unread makes Linux reset the connection instead of delivering a clean
// EOF, which can discard the exit frame and turn a finished command into "the
// session was cut short". Half-close the write side, then drain the client's
// remaining frames until it closes (which it does once it has the exit status).
func finishLocal(conn net.Conn) {
	if cw, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	_, _ = io.Copy(io.Discard, conn)
}

// refuseLocal answers a request that cannot be served, then ends the connection.
func (s *Server) refuseLocal(conn net.Conn, reason string) {
	_ = sshwire.WriteJSON(conn, sshwire.KindAccept, sshwire.Accept{Error: reason})
}

// localSession is a Session carried by frames on a Unix socket.
//
// Reading is a single goroutine (git copying its stdin); writing is not, because
// stdout, stderr and the exit frame all travel on the same socket and share one
// lock. A write larger than a frame is split rather than refused, so a caller
// that writes a 1 MiB buffer still gets all of it across.
type localSession struct {
	conn net.Conn
	mu   sync.Mutex
	buf  []byte // stdin bytes read from a frame and not yet consumed
}

var _ Session = (*localSession)(nil)

// Accept is the hello's answer, already sent: the exec request of a local
// session is the request itself, and answering it twice would put a second
// control frame in the client's stream.
func (s *localSession) Accept() error { return nil }

// CloseWrite is a no-op. A stream of frames has no half-close to signal: the
// client stops reading when the exit frame or the connection ends.
func (s *localSession) CloseWrite() error { return nil }

func (s *localSession) Close() error { return s.conn.Close() }

// Exit sends the status the client turns into its own exit code.
func (s *localSession) Exit(code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = sshwire.WriteJSON(s.conn, sshwire.KindExit, sshwire.Exit{Code: code})
}

func (s *localSession) Write(p []byte) (int, error) {
	return s.write(sshwire.KindStdout, p)
}

// Stderr is a writer that frames its bytes as the session's error stream, so a
// client can keep the two apart.
func (s *localSession) Stderr() io.Writer { return localStream{s: s, kind: sshwire.KindStderr} }

type localStream struct {
	s    *localSession
	kind sshwire.Kind
}

func (w localStream) Write(p []byte) (int, error) { return w.s.write(w.kind, p) }

func (s *localSession) write(kind sshwire.Kind, p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	written := 0
	for len(p) > 0 {
		n := min(len(p), sshwire.MaxFrame)
		if err := sshwire.WriteFrame(s.conn, kind, p[:n]); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

func (s *localSession) Read(p []byte) (int, error) {
	if len(s.buf) > 0 {
		n := copy(p, s.buf)
		s.buf = s.buf[n:]
		return n, nil
	}
	for {
		kind, payload, err := sshwire.ReadFrame(s.conn)
		if err != nil {
			return 0, err
		}
		switch kind {
		case sshwire.KindStdin:
			if len(payload) == 0 {
				continue
			}
			n := copy(p, payload)
			if n < len(payload) {
				s.buf = payload[n:]
			}
			return n, nil
		case sshwire.KindStdinEOF:
			return 0, io.EOF
		default:
			return 0, fmt.Errorf("ssh: unexpected %q frame on a session", string(rune(kind)))
		}
	}
}

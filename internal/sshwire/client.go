package sshwire

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
)

// stdinChunk is how much of the client's input one frame carries. It is well
// under MaxFrame so a frame's header costs little on a stream of small writes.
const stdinChunk = 32 << 10

// Exec sends one request to the service's Unix socket and runs the session it
// answers. The session's output is written to stdout and its diagnostics to
// stderr as they arrive, the caller's input is streamed from stdin, and the
// result is the command's own exit status.
//
// An error means no session ran: the socket could not be reached, the service
// refused the token, or the connection ended without a status. The caller turns
// that into its own failure; a session that ran and failed is the second return
// value, not an error.
func Exec(socket string, hello Hello, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if socket == "" {
		return 0, errors.New("no front door socket is configured")
	}
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return 0, fmt.Errorf("cannot reach the forge at %s: %w", socket, err)
	}
	defer conn.Close()

	if err := WriteJSON(conn, KindHello, hello); err != nil {
		return 0, fmt.Errorf("cannot send the request: %w", err)
	}
	kind, payload, err := ReadFrame(conn)
	if err != nil {
		return 0, fmt.Errorf("the forge did not answer: %w", err)
	}
	if kind != KindAccept {
		return 0, fmt.Errorf("the forge answered with an unexpected %q frame", string(rune(kind)))
	}
	var accept Accept
	if err := json.Unmarshal(payload, &accept); err != nil {
		return 0, fmt.Errorf("the forge's answer is not readable: %w", err)
	}
	if !accept.OK {
		if accept.Error == "" {
			accept.Error = "the session was refused"
		}
		return 0, errors.New(accept.Error)
	}

	// Input goes out in the background: the service does not answer until the
	// command has run, and a command that writes before it reads must not wait for
	// input that may never come. Closing the connection when Exec returns is what
	// ends this goroutine if the command exits first.
	go pumpStdin(conn, stdin)

	for {
		kind, payload, err := ReadFrame(conn)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return 0, errors.New("the session ended without an exit status")
			}
			return 0, fmt.Errorf("the session was cut short: %w", err)
		}
		switch kind {
		case KindStdout:
			if _, err := stdout.Write(payload); err != nil {
				return 0, err
			}
		case KindStderr:
			if _, err := stderr.Write(payload); err != nil {
				return 0, err
			}
		case KindExit:
			var exit Exit
			if err := json.Unmarshal(payload, &exit); err != nil {
				return 0, fmt.Errorf("the exit status is not readable: %w", err)
			}
			return exit.Code, nil
		}
		// An unknown frame is ignored rather than fatal: this side cannot know
		// what a newer service might add, and the exit frame still ends the
		// session.
	}
}

// pumpStdin streams the caller's input to the session and then says it ended. A
// read error is reported as end-of-input: the only thing the service can do with
// a client whose input failed is finish the command.
func pumpStdin(w io.Writer, stdin io.Reader) {
	if stdin == nil {
		_ = WriteFrame(w, KindStdinEOF, nil)
		return
	}
	buf := make([]byte, stdinChunk)
	for {
		n, err := stdin.Read(buf)
		if n > 0 {
			if err := WriteFrame(w, KindStdin, buf[:n]); err != nil {
				return
			}
		}
		if err != nil {
			_ = WriteFrame(w, KindStdinEOF, nil)
			return
		}
	}
}

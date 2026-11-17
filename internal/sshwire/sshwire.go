// Package sshwire is the local protocol between `vole ssh-exec`, which sshd runs
// as a forced command, and `vole serve`.
//
// One request per connection: a hello naming the session token, the command the
// client asked for, and the connection it arrived on; one accept or refusal;
// then the session's streams and its exit status. Every message is a
// length-prefixed frame, so stdout and stderr stay separate by construction and
// a slow reader on either end pushes back on the other instead of buffering.
//
// The socket is local and private to the service, so this is a protocol, not a
// cryptographic boundary: the session token is what authenticates a request.
// Framing exists so one byte stream carries four kinds of message without any of
// them being parsed out of another.
package sshwire

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

// MaxFrame bounds one frame. Git moves a pack in chunks; this is the largest
// chunk either side will accept, and it keeps a corrupt or hostile length from
// becoming an allocation.
const MaxFrame = 64 << 10

// Kind is a frame's first byte.
type Kind byte

const (
	// KindHello is the client's one request, as JSON.
	KindHello Kind = 'H'
	// KindAccept answers the hello, as JSON.
	KindAccept Kind = 'A'
	// KindStdin is a chunk of the client's standard input.
	KindStdin Kind = 'i'
	// KindStdinEOF says the client's standard input ended.
	KindStdinEOF Kind = 'I'
	// KindStdout is a chunk of the command's standard output.
	KindStdout Kind = 'o'
	// KindStderr is a chunk of the command's standard error.
	KindStderr Kind = 'e'
	// KindExit is the command's exit status, as JSON. It is the last frame.
	KindExit Kind = 'x'
)

// Hello is what the forced command asks for.
type Hello struct {
	// Session is the token `vole ssh-authorized-keys` minted for this connection.
	Session string `json:"session"`
	// Command is the client's SSH_ORIGINAL_COMMAND, verbatim.
	Command string `json:"command"`
	// Remote is the client's SSH_CONNECTION, which the service compares with the
	// endpoint the token was minted for.
	Remote string `json:"remote"`
}

// Accept is the service's answer to a hello. A refusal carries the reason the
// client should print.
type Accept struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Exit is a command's status.
type Exit struct {
	Code int `json:"code"`
}

// WriteFrame writes one frame: the kind, a big-endian length, then the payload.
func WriteFrame(w io.Writer, kind Kind, payload []byte) error {
	if len(payload) > MaxFrame {
		return fmt.Errorf("sshwire: %d-byte frame is larger than %d", len(payload), MaxFrame)
	}
	head := [5]byte{byte(kind)}
	binary.BigEndian.PutUint32(head[1:], uint32(len(payload)))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	if len(payload) == 0 {
		return nil
	}
	_, err := w.Write(payload)
	return err
}

// ReadFrame reads one frame and its payload. A payload is reused by the caller
// immediately, so it is returned as a slice of a fresh buffer.
func ReadFrame(r io.Reader) (Kind, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	kind := Kind(head[0])
	n := binary.BigEndian.Uint32(head[1:])
	if n > MaxFrame {
		return 0, nil, fmt.Errorf("sshwire: %d-byte frame is larger than %d", n, MaxFrame)
	}
	if n == 0 {
		return kind, nil, nil
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return kind, payload, nil
}

// WriteJSON writes one framed JSON message.
func WriteJSON(w io.Writer, kind Kind, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteFrame(w, kind, payload)
}

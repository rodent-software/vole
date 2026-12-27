package client

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"rodent.software/vole/core/lfs"
	"rodent.software/vole/internal/format"
)

// Transfer is one SSH object-transfer session (`git-lfs-transfer`).
type Transfer struct {
	p     *pktConn
	cmd   *exec.Cmd
	stdin io.Closer
	// closed guards Close so a deferred Close after an error is harmless.
	closed bool
}

// DialTransfer starts `ssh host git-lfs-transfer <repo> <op>` and negotiates the
// protocol version. remote is the URL of the git remote, so the upload cannot
// land on a different instance than the push.
func DialTransfer(remote, op string) (*Transfer, error) {
	host, port, path, err := ParseSSHRemote(remote)
	if err != nil {
		return nil, err
	}
	cmd := SSHCommand(host, port, "git-lfs-transfer", path, op)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start ssh: %w", err)
	}
	t := &Transfer{p: newPktConn(stdout, stdin), cmd: cmd, stdin: stdin}
	if err := t.hello(); err != nil {
		t.Close()
		return nil, err
	}
	return t, nil
}

// hello reads the capability advertisement and negotiates the version. It is a
// separate step from starting ssh so a test can drive it over a pipe.
func (t *Transfer) hello() error {
	// The server advertises version=1 before the client says anything.
	var caps []string
	for {
		data, kind, err := t.p.next()
		if err != nil {
			return fmt.Errorf("read capabilities: %w", err)
		}
		if kind == kindFlush {
			break
		}
		if kind == kindData {
			caps = append(caps, strings.TrimRight(string(data), "\n"))
		}
	}
	if !slices.Contains(caps, "version=1") {
		return fmt.Errorf("this instance does not speak LFS transfer v1 (advertised %v)", caps)
	}
	if err := t.p.pkt("version 1"); err != nil {
		return err
	}
	if err := t.p.flush(); err != nil {
		return err
	}
	_, err := t.p.expect()
	return err
}

// Upload sends one file and returns the pointer that names it. The object is
// hashed locally first, so a file that changes while it is being sent cannot be
// filed under a key that lies about its content — the store checks the same sum
// on arrival and would refuse it anyway.
func (t *Transfer) Upload(path string) (lfs.Pointer, error) {
	f, err := os.Open(path)
	if err != nil {
		return lfs.Pointer{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return lfs.Pointer{}, err
	}
	if st.IsDir() {
		return lfs.Pointer{}, fmt.Errorf("%s is a directory; attach files", path)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return lfs.Pointer{}, err
	}
	oid := hex.EncodeToString(h.Sum(nil))
	size := st.Size()
	ptr := lfs.Pointer{OID: oid, Size: size}

	action, err := t.batch(oid, size)
	if err != nil {
		return lfs.Pointer{}, err
	}
	if action == "noop" {
		// Content-addressed: the object is already there, so the same bytes
		// uploaded twice cost one copy and no transfer.
		return ptr, nil
	}
	if action != "upload" {
		return lfs.Pointer{}, fmt.Errorf("the server asked for %q on an upload session", action)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return lfs.Pointer{}, err
	}
	if err := t.put(oid, size, f); err != nil {
		return lfs.Pointer{}, err
	}
	if err := t.verify(oid, size); err != nil {
		return lfs.Pointer{}, err
	}
	return ptr, nil
}

// DownloadTo fetches one object into dest, verifying both its declared size and
// its SHA-256 content id before atomically renaming the temporary file into place.
// It speaks the same git-lfs-transfer v1 session as Upload, so a runner needs no
// second credential or endpoint to fetch pinned artifact inputs.
func (t *Transfer) DownloadTo(oid string, size int64, dest string) error {
	action, err := t.batch(oid, size)
	if err != nil {
		return err
	}
	if action != "download" {
		return fmt.Errorf("the server offered %q on a download session for object %s", action, format.OID(oid))
	}
	if err := t.p.pkt("get-object " + oid); err != nil {
		return err
	}
	if err := t.p.delim(); err != nil {
		return err
	}
	if err := t.p.flush(); err != nil {
		return err
	}
	code, args, err := t.p.readStatusData()
	if err != nil {
		return err
	}
	if code/100 != 2 {
		msg := strings.Join(args, "; ")
		if msg == "" {
			msg = "no detail"
		}
		return fmt.Errorf("the server refused the download (%d): %s", code, msg)
	}
	part := dest + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		_ = f.Close()
		if !ok {
			_ = os.Remove(part)
		}
	}()
	h := sha256.New()
	var got int64
	for {
		data, kind, err := t.p.next()
		if err != nil {
			return err
		}
		if kind == kindFlush {
			break
		}
		if kind != kindData {
			continue
		}
		got += int64(len(data))
		if got > size {
			return fmt.Errorf("object %s is larger than the declared %d bytes", format.OID(oid), size)
		}
		if _, err := f.Write(data); err != nil {
			return err
		}
		_, _ = h.Write(data)
	}
	if got != size {
		return fmt.Errorf("object %s arrived as %d bytes, wanted %d", format.OID(oid), got, size)
	}
	if sum := fmt.Sprintf("%x", h.Sum(nil)); sum != oid {
		return fmt.Errorf("object %s hashes to %s", format.OID(oid), format.OID(sum))
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(part, dest); err != nil {
		return err
	}
	ok = true
	return nil
}

func (t *Transfer) batch(oid string, size int64) (string, error) {
	for _, s := range []string{"batch", "transfer=ssh", "hash-algo=sha256"} {
		if err := t.p.pkt(s); err != nil {
			return "", err
		}
	}
	if err := t.p.delim(); err != nil {
		return "", err
	}
	if err := t.p.pkt(fmt.Sprintf("%s %d", oid, size)); err != nil {
		return "", err
	}
	if err := t.p.flush(); err != nil {
		return "", err
	}
	lines, err := t.p.expect()
	if err != nil {
		return "", err
	}
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) >= 3 && f[0] == oid {
			return f[2], nil
		}
	}
	return "", fmt.Errorf("the server did not answer for object %s", format.OID(oid))
}

func (t *Transfer) put(oid string, size int64, r io.Reader) error {
	if err := t.p.pkt("put-object " + oid); err != nil {
		return err
	}
	if err := t.p.pkt("size=" + strconv.FormatInt(size, 10)); err != nil {
		return err
	}
	if err := t.p.delim(); err != nil {
		return err
	}
	buf := make([]byte, 32<<10)
	var sent int64
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if werr := t.p.data(buf[:n]); werr != nil {
				return werr
			}
			sent += int64(n)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
	}
	if sent != size {
		// The server would reject the size anyway; failing here names the file.
		return fmt.Errorf("read %d bytes, wanted %d", sent, size)
	}
	if err := t.p.flush(); err != nil {
		return err
	}
	_, err := t.p.expect()
	return err
}

func (t *Transfer) verify(oid string, size int64) error {
	if err := t.p.pkt("verify-object " + oid); err != nil {
		return err
	}
	if err := t.p.pkt("size=" + strconv.FormatInt(size, 10)); err != nil {
		return err
	}
	if err := t.p.flush(); err != nil {
		return err
	}
	_, err := t.p.expect()
	return err
}

// Close ends the session and waits for ssh to exit.
func (t *Transfer) Close() error {
	if t == nil || t.closed {
		return nil
	}
	t.closed = true
	_ = t.p.pkt("quit")
	_ = t.p.flush()
	_, _, _ = t.p.readStatus()
	// Closing the pipe is the EOF the server session ends on; signalling the
	// process instead would race the last packets out of the door.
	if t.stdin != nil {
		_ = t.stdin.Close()
	}
	if t.cmd == nil { // a test drives the protocol without spawning ssh
		return nil
	}
	return t.cmd.Wait()
}

// ---------- protocol ----------
//
// git's pkt-line framing over the SSH session's stdin/stdout. The server side is
// lfs.Transfer; the framing here mirrors it, and a test drives this client against
// the real handler rather than a mock, so a change to one that does not match the
// other fails immediately.

const (
	kindData  = -1
	kindFlush = 0
	kindDelim = 1
	pktMax    = 65516
)

type pktConn struct {
	in  *bufio.Writer
	out *bufio.Reader
}

func newPktConn(r io.Reader, w io.Writer) *pktConn {
	return &pktConn{in: bufio.NewWriterSize(w, 64<<10), out: bufio.NewReaderSize(r, 64<<10)}
}

func (p *pktConn) pkt(s string) error {
	if len(s) > pktMax {
		return fmt.Errorf("lfs: packet of %d bytes", len(s))
	}
	if _, err := fmt.Fprintf(p.in, "%04x%s\n", len(s)+5, s); err != nil {
		return err
	}
	return nil
}

// data frames binary bytes. A packet's length covers only its payload, so the
// newline pkt() adds for text must not appear here.
func (p *pktConn) data(b []byte) error {
	for len(b) > 0 {
		n := len(b)
		if n > pktMax {
			n = pktMax
		}
		if _, err := fmt.Fprintf(p.in, "%04x", n+4); err != nil {
			return err
		}
		if _, err := p.in.Write(b[:n]); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

func (p *pktConn) delim() error { _, err := p.in.WriteString("0001"); return err }

func (p *pktConn) flush() error {
	if _, err := p.in.WriteString("0000"); err != nil {
		return err
	}
	return p.in.Flush()
}

func (p *pktConn) next() ([]byte, int, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(p.out, hdr[:]); err != nil {
		return nil, 0, err
	}
	n, err := strconv.ParseUint(string(hdr[:]), 16, 16)
	if err != nil {
		return nil, 0, fmt.Errorf("lfs: bad packet header %q", hdr)
	}
	if n <= 3 {
		return nil, int(n), nil
	}
	buf := make([]byte, n-4)
	if _, err := io.ReadFull(p.out, buf); err != nil {
		return nil, 0, err
	}
	return buf, kindData, nil
}

// readStatus reads one status frame: the code, then the lines after the
// delimiter. The object lines of a batch answer arrive as those lines.
func (p *pktConn) readStatus() (int, []string, error) {
	data, _, err := p.next()
	if err != nil {
		return 0, nil, err
	}
	line := strings.TrimRight(string(data), "\n")
	s, ok := strings.CutPrefix(line, "status ")
	if !ok {
		return 0, nil, fmt.Errorf("lfs: expected a status line, got %q", line)
	}
	code, err := strconv.Atoi(s)
	if err != nil {
		return 0, nil, fmt.Errorf("lfs: bad status line %q", line)
	}
	var lines []string
	inLines := false
	for {
		data, kind, err := p.next()
		if err != nil {
			return code, nil, err
		}
		switch kind {
		case kindFlush:
			return code, lines, nil
		case kindDelim:
			inLines = true
		case kindData:
			if inLines {
				lines = append(lines, strings.TrimRight(string(data), "\n"))
			}
		}
	}
}

// readStatusData reads the status frame of a get-object response: the status and
// argument packets up to the delimiter, leaving the binary data packets for the
// caller to stream until the terminating flush. readStatus cannot be used here
// because it consumes through to flush and would swallow the object bytes.
func (p *pktConn) readStatusData() (int, []string, error) {
	data, _, err := p.next()
	if err != nil {
		return 0, nil, err
	}
	line := strings.TrimRight(string(data), "\n")
	s, ok := strings.CutPrefix(line, "status ")
	if !ok {
		return 0, nil, fmt.Errorf("lfs: expected a status line, got %q", line)
	}
	code, err := strconv.Atoi(s)
	if err != nil {
		return 0, nil, fmt.Errorf("lfs: bad status line %q", line)
	}
	var args []string
	for {
		data, kind, err := p.next()
		if err != nil {
			return code, nil, err
		}
		switch kind {
		case kindDelim:
			return code, args, nil
		case kindFlush:
			return code, args, nil
		case kindData:
			args = append(args, strings.TrimRight(string(data), "\n"))
		}
	}
}

func (p *pktConn) expect() ([]string, error) {
	code, lines, err := p.readStatus()
	if err != nil {
		return nil, err
	}
	if code/100 != 2 {
		msg := strings.Join(lines, "; ")
		if msg == "" {
			msg = "no detail"
		}
		return nil, fmt.Errorf("the server refused (%d): %s", code, msg)
	}
	return lines, nil
}

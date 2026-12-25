package lfs

// The pure SSH transfer protocol: what a git-lfs client speaks when it runs
// `ssh host git-lfs-transfer <repo> upload|download`. Objects move inside the
// SSH session that carries the push, so there is no token and no second
// endpoint to authenticate: the key that pushed the pointer is the key that
// uploaded the bytes it names.
//
// The wire format is git's pkt-line framing with a JSON-free command set; see
// git-lfs docs/proposals/ssh_adapter.md. Moving objects needs version, batch,
// put-object, get-object, verify-object and quit; locking adds lock, unlock and
// list-lock, and is advertised as the `locking` capability — a client will not
// offer it otherwise (see locks.go).

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
)

const (
	pktFlush = 0
	pktDelim = 1
	pktEnd   = 2
	pktErr   = 3
	// maxPkt is the largest packet payload: the 4-byte length is hex and must
	// fit in 16 bits, so a whole packet is 65520 bytes including the header.
	maxPkt = 65516
)

var errProtocol = errors.New("lfs: protocol error")

// Transfer serves one LFS session. CanRead, CanWrite and IsAdmin come from the
// repo's ACL, resolved by the SSH server from the account that owns the key.
type Transfer struct {
	Store *Store
	Repo  string
	// RepoID is the repository's stable id, which is what a lock is keyed by: a
	// rename must not release a lock.
	RepoID string
	// User is the account name the SSH key resolved to.
	User     string
	CanRead  bool
	CanWrite bool
	// IsAdmin lets an account release somebody else's lock. The lock store does not
	// read ACLs; the session tells it, so the decision stays in one place.
	IsAdmin bool
	// Locks is the lock table. Nil means this server offers none, and the `locking`
	// capability is not advertised.
	Locks *LockStore
	// RepoMaxBytes caps the objects, logs and artifacts one repository may hold.
	// It is checked on each upload, against what the repository already holds, so
	// the bytes are refused where they arrive rather than after a push names them.
	// Zero disables the cap.
	RepoMaxBytes int64
	Log          *slog.Logger
}

// Serve runs the session until the client quits or the connection ends. op is
// the operation the client asked for ("upload" or "download").
func (t *Transfer) Serve(op string, r io.Reader, w io.Writer) error {
	if op != "upload" && op != "download" {
		return fmt.Errorf("%w: unsupported operation %q", errProtocol, op)
	}
	pr := newPktReader(r)
	pw := newPktWriter(w)

	// Capabilities first: the client reads them before it says anything. `locking` is
	// advertised only when there is a lock table, because a client that sees it will
	// offer `git lfs lock` and expects it to work.
	if err := pw.pkt("version=1"); err != nil {
		return err
	}
	if t.Locks != nil {
		if err := pw.pkt("locking"); err != nil {
			return err
		}
	}
	if err := pw.flush(); err != nil {
		return err
	}

	for {
		head, kind, err := pr.next()
		if err != nil {
			return err
		}
		if kind == pktFlush {
			continue
		}
		line := strings.TrimSpace(string(head))
		switch {
		case line == "version 1":
			if err := pr.skipArgs(); err != nil {
				return err
			}
			if err := pw.statusLines(200, nil, nil); err != nil {
				return err
			}
		case line == "quit":
			if err := pr.skipArgs(); err != nil {
				return err
			}
			return pw.status(200)
		case line == "batch":
			if err := t.batch(op, pr, pw); err != nil {
				return err
			}
		case strings.HasPrefix(line, "put-object "):
			if err := t.put(op, strings.TrimSpace(strings.TrimPrefix(line, "put-object ")), pr, pw); err != nil {
				return err
			}
		case strings.HasPrefix(line, "get-object "):
			if err := t.get(strings.TrimSpace(strings.TrimPrefix(line, "get-object ")), pr, pw); err != nil {
				return err
			}
		case strings.HasPrefix(line, "verify-object "):
			if err := t.verify(strings.TrimSpace(strings.TrimPrefix(line, "verify-object ")), pr, pw); err != nil {
				return err
			}
		case line == "lock":
			if err := t.lock(pr, pw); err != nil {
				return err
			}
		case line == "list-lock":
			if err := t.listLock(op, pr, pw); err != nil {
				return err
			}
		case strings.HasPrefix(line, "unlock "):
			if err := t.unlock(strings.TrimSpace(strings.TrimPrefix(line, "unlock ")), pr, pw); err != nil {
				return err
			}
		default:
			// Unknown commands must still consume their arguments, or the next
			// command is read from the middle of this one.
			if err := pr.skipArgs(); err != nil {
				return err
			}
			if err := pw.statusLines(400, nil, []string{"unsupported command: " + line}); err != nil {
				return err
			}
		}
	}
}

// batch answers which objects the client still has to send (upload) or may
// fetch (download). Existing objects are answered `noop`, which is how the
// client learns it can skip them.
func (t *Transfer) batch(op string, pr *pktReader, pw *pktWriter) error {
	args, oidLines, err := pr.readBatch()
	if err != nil {
		return err
	}
	_ = args // transfer=, hash-algo=, refname=: nothing here changes the answer
	if op == "upload" && !t.CanWrite {
		return pw.statusLines(403, []string{t.denied()}, []string{t.denied()})
	}
	if op == "download" && !t.CanRead {
		return pw.statusLines(403, []string{t.denied()}, []string{t.denied()})
	}

	var out []string
	for _, l := range oidLines {
		f := strings.Fields(l)
		if len(f) < 2 || !ValidOID(f[0]) {
			return pw.statusLines(400, nil, []string{"malformed object line: " + l})
		}
		oid := f[0]
		size, _ := strconv.ParseInt(f[1], 10, 64)
		switch op {
		case "upload":
			if t.Store.Has(t.Repo, oid) {
				out = append(out, oid+" "+strconv.FormatInt(size, 10)+" noop")
			} else {
				out = append(out, oid+" "+strconv.FormatInt(size, 10)+" upload")
			}
		case "download":
			// An object we do not have gets no action; the client then reports
			// the missing object by oid, which is the only thing it can say.
			if n, err := t.Store.Stat(t.Repo, oid); err == nil {
				out = append(out, oid+" "+strconv.FormatInt(n, 10)+" download")
			}
		}
	}
	return pw.statusLines(200, []string{"hash-algo=sha256"}, out)
}

// put receives one object. The bytes are hashed while they stream to disk, so a
// client that sends the wrong content gets an error instead of an object filed
// under a key that lies about it.
func (t *Transfer) put(op, oid string, pr *pktReader, pw *pktWriter) error {
	if op != "upload" {
		if err := pr.skipMessage(); err != nil {
			return err
		}
		return pw.statusLines(403, nil, []string{"uploads are not accepted in a download session"})
	}
	args, data, stop, err := pr.readData()
	if err != nil {
		return err
	}
	defer stop()
	if !t.CanWrite {
		if _, err := io.Copy(io.Discard, data); err != nil {
			return err
		}
		return pw.statusLines(403, []string{t.denied()}, []string{t.denied()})
	}
	var size int64
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "size="); ok {
			size, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	if t.RepoMaxBytes > 0 && size > 0 {
		used, err := t.repoBytes()
		if err != nil {
			if _, derr := io.Copy(io.Discard, data); derr != nil && err == nil {
				err = derr
			}
			return pw.statusLines(500, nil, []string{"cannot measure the repository's object usage: " + err.Error()})
		}
		if used+size > t.RepoMaxBytes {
			if _, derr := io.Copy(io.Discard, data); derr != nil && err == nil {
				err = derr
			}
			return pw.statusLines(413, nil, []string{fmt.Sprintf(
				"this repository's objects, logs and artifacts take %d bytes; a %d-byte object would exceed the limit of %d",
				used, size, t.RepoMaxBytes)})
		}
	}
	n, created, err := t.Store.Put(t.Repo, oid, size, data)
	// Drain whatever the client still has queued so the session stays in sync.
	if _, derr := io.Copy(io.Discard, data); derr != nil && err == nil {
		err = derr
	}
	if err != nil {
		msg := err.Error()
		code := 422
		if errors.Is(err, ErrTooLarge) {
			code = 413
		}
		if t.Log != nil {
			t.Log.Warn("lfs upload refused", "repo", t.Repo, "oid", oid, "err", err)
		}
		return pw.statusLines(code, nil, []string{msg})
	}
	if t.Log != nil {
		t.Log.Info("lfs upload", "repo", t.Repo, "oid", oid, "bytes", n, "created", created, "user", t.User)
	}
	return pw.statusLines(200, nil, nil)
}

// repoBytes is what this repository's objects, logs and artifacts already take. It
// is a walk of the repository's links, so it is done once per upload: an upload is
// a large object by definition, and the count is what the cap is measured against.
func (t *Transfer) repoBytes() (int64, error) {
	var total int64
	err := t.Store.RepoWalk(t.Repo, func(_ string, size int64) error {
		total += size
		return nil
	})
	return total, err
}

// get sends one object. `size=` is mandatory on a successful response; the
// client uses it to size its temp file and rejects the object without it.
func (t *Transfer) get(oid string, pr *pktReader, pw *pktWriter) error {
	if err := pr.skipArgs(); err != nil {
		return err
	}
	if !t.CanRead {
		return pw.statusLines(403, []string{t.denied()}, []string{t.denied()})
	}
	f, size, err := t.Store.Open(t.Repo, oid)
	if err != nil {
		code := 404
		if !errors.Is(err, ErrNotFound) {
			code = 500
		}
		return pw.statusLines(code, nil, []string{err.Error()})
	}
	defer f.Close()
	if err := pw.statusData(200, []string{"size=" + strconv.FormatInt(size, 10)}); err != nil {
		return err
	}
	buf := make([]byte, 32<<10)
	if _, err := io.CopyBuffer(pw, f, buf); err != nil {
		return err
	}
	return pw.flush()
}

// verify confirms an upload landed and is the size the client said. A client
// that gets a non-2xx here reports the upload as failed.
func (t *Transfer) verify(oid string, pr *pktReader, pw *pktWriter) error {
	args, err := pr.readUntilFlush()
	if err != nil {
		return err
	}
	if !t.CanWrite {
		return pw.statusLines(403, nil, []string{t.denied()})
	}
	want := int64(-1)
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "size="); ok {
			want, _ = strconv.ParseInt(v, 10, 64)
		}
	}
	n, err := t.Store.Stat(t.Repo, oid)
	if err != nil {
		return pw.statusLines(404, nil, []string{err.Error()})
	}
	if want >= 0 && n != want {
		return pw.statusLines(422, nil, []string{
			fmt.Sprintf("object %s is %d bytes, client said %d", oid, n, want)})
	}
	return pw.statusLines(200, nil, nil)
}

func (t *Transfer) denied() string {
	return "your account does not have contributor, runner or maintainer access to " + t.Repo
}

// --- pkt-line -------------------------------------------------------------

type pktReader struct {
	r *bufio.Reader
}

func newPktReader(r io.Reader) *pktReader { return &pktReader{r: bufio.NewReaderSize(r, 64<<10)} }

// next returns one packet. kind is pktFlush, pktDelim, pktEnd or -1 for data.
func (p *pktReader) next() ([]byte, int, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(p.r, hdr[:]); err != nil {
		return nil, -1, err
	}
	n, err := strconv.ParseUint(string(hdr[:]), 16, 16)
	if err != nil {
		return nil, -1, fmt.Errorf("%w: bad packet header %q", errProtocol, hdr)
	}
	switch n {
	case pktFlush, pktDelim, pktEnd, pktErr:
		return nil, int(n), nil
	}
	if n < 4 {
		return nil, -1, fmt.Errorf("%w: short packet %d", errProtocol, n)
	}
	data := make([]byte, n-4)
	if _, err := io.ReadFull(p.r, data); err != nil {
		return nil, -1, err
	}
	return data, -1, nil
}

// readBatch reads the argument packets, the delimiter, and then the object
// lines of a batch request.
func (p *pktReader) readBatch() (args, lines []string, err error) {
	args, err = p.readUntilDelim()
	if err != nil {
		return nil, nil, err
	}
	for {
		data, kind, err := p.next()
		if err != nil {
			return nil, nil, err
		}
		if kind == pktFlush {
			return args, lines, nil
		}
		if kind != -1 {
			continue
		}
		lines = append(lines, strings.TrimRight(string(data), "\n"))
	}
}

// readData reads the argument packets of a put-object, then hands back a reader
// over the binary packets that follow. stop must be called: it consumes the
// rest of the message so the stream does not desynchronise.
func (p *pktReader) readData() (args []string, data io.Reader, stop func(), err error) {
	args, err = p.readUntilDelim()
	if err != nil {
		return nil, nil, nil, err
	}
	dr := &dataStream{p: p}
	return args, dr, dr.stop, nil
}

// skipArgs consumes packets until a flush, discarding them.
func (p *pktReader) skipArgs() error {
	_, err := p.readUntilFlush()
	return err
}

// skipMessage consumes packets until a flush, including packets after a
// delimiter.
func (p *pktReader) skipMessage() error {
	for {
		_, kind, err := p.next()
		if err != nil {
			return err
		}
		if kind == pktFlush {
			return nil
		}
	}
}

func (p *pktReader) readUntilDelim() ([]string, error) {
	var out []string
	for {
		data, kind, err := p.next()
		if err != nil {
			return nil, err
		}
		switch kind {
		case pktFlush:
			return out, nil
		case pktDelim:
			return out, nil
		case -1:
			out = append(out, strings.TrimRight(string(data), "\n"))
		}
	}
}

func (p *pktReader) readUntilFlush() ([]string, error) {
	var out []string
	for {
		data, kind, err := p.next()
		if err != nil {
			return nil, err
		}
		if kind == pktFlush {
			return out, nil
		}
		if kind == -1 {
			out = append(out, strings.TrimRight(string(data), "\n"))
		}
	}
}

// dataStream presents the binary part of a put-object as an io.Reader. Once a
// flush is seen it reports EOF; further reads keep returning EOF, and stop is
// idempotent so a caller can always defer it.
type dataStream struct {
	p       *pktReader
	buf     []byte
	done    bool
	stopped bool
}

func (d *dataStream) Read(b []byte) (int, error) {
	for len(d.buf) == 0 {
		if d.done {
			return 0, io.EOF
		}
		data, kind, err := d.p.next()
		if err != nil {
			return 0, err
		}
		if kind == pktFlush {
			d.done = true
			return 0, io.EOF
		}
		if kind != -1 {
			continue
		}
		d.buf = data
	}
	n := copy(b, d.buf)
	d.buf = d.buf[n:]
	return n, nil
}

func (d *dataStream) stop() {
	d.stopped = true
	_, _ = io.Copy(io.Discard, d)
}

type pktWriter struct {
	w *bufio.Writer
}

func newPktWriter(w io.Writer) *pktWriter { return &pktWriter{w: bufio.NewWriterSize(w, 64<<10)} }

// pkt writes one text packet. git's framing includes the trailing newline
// inside the length, and the client strips it.
func (p *pktWriter) pkt(s string) error {
	b := []byte(s)
	if len(b) > maxPkt {
		return fmt.Errorf("%w: packet of %d bytes", errProtocol, len(b))
	}
	if _, err := fmt.Fprintf(p.w, "%04x%s\n", len(b)+5, b); err != nil {
		return err
	}
	return nil
}

func (p *pktWriter) delim() error { _, err := p.w.WriteString("0001"); return err }
func (p *pktWriter) flush() error {
	if _, err := p.w.WriteString("0000"); err != nil {
		return err
	}
	return p.w.Flush()
}

func (p *pktWriter) status(code int) error {
	if err := p.pkt(fmt.Sprintf("status %d", code)); err != nil {
		return err
	}
	return p.flush()
}

func (p *pktWriter) statusLines(code int, args, lines []string) error {
	if err := p.pkt(fmt.Sprintf("status %d", code)); err != nil {
		return err
	}
	for _, a := range args {
		if err := p.pkt(a); err != nil {
			return err
		}
	}
	if err := p.delim(); err != nil {
		return err
	}
	for _, l := range lines {
		if err := p.pkt(l); err != nil {
			return err
		}
	}
	return p.flush()
}

// statusData writes the status and arguments, then the delimiter. The caller
// writes the payload through pktWriter's Write and ends with flush, so a large
// object is never held in memory.
func (p *pktWriter) statusData(code int, args []string) error {
	if err := p.pkt(fmt.Sprintf("status %d", code)); err != nil {
		return err
	}
	for _, a := range args {
		if err := p.pkt(a); err != nil {
			return err
		}
	}
	return p.delim()
}

// Write frames b as binary packets of at most maxPkt bytes.
func (p *pktWriter) Write(b []byte) (int, error) {
	written := 0
	for len(b) > 0 {
		n := len(b)
		if n > maxPkt {
			n = maxPkt
		}
		if _, err := fmt.Fprintf(p.w, "%04x", n+4); err != nil {
			return written, err
		}
		if _, err := p.w.Write(b[:n]); err != nil {
			return written, err
		}
		b = b[n:]
		written += n
	}
	return written, nil
}

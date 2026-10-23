package main

// `vole release attach` uploads the bytes over SSH, then commits a pointer for
// them on the metadata branch.
//
// That order is the guarantee: an artifact exists only once the ref names it, so a
// failed upload leaves nothing published, and the reverse order would publish a
// pointer to bytes that were never sent. The GC grace period covers the window
// between the two.
//
// The upload speaks the same pure-SSH protocol a git-lfs client speaks —
// `ssh host git-lfs-transfer <repo> upload` — so there is no token, no second
// endpoint, and no new write surface: the key that pushes is the key that uploads.

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/issues"
	"github.com/rodent-software/vole/internal/lfs"
	"github.com/rodent-software/vole/internal/releases"
)

func releaseAttachUsage() string {
	return `usage: vole release attach <tag> <file>... [--remote <name>]

Uploads each file over SSH into the instance's object store and records it on
the metadata branch as releases/<tag>/<name>. Nothing is published until the
pointer is pushed, and a pointer whose bytes are missing is refused by the
server, so attach after ` + "`git push --follow-tags`" + `, not before.`
}

func cmdReleaseAttach(args []string) error {
	f, err := parseFlags(args,
		flagSpec{long: "remote"},
		flagSpec{long: "help", short: "h", boolean: true},
	)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Println(releaseAttachUsage())
		return nil
	}
	if len(f.rest) < 2 {
		return usageErr{msg: "usage: vole release attach <tag> <file>... [--remote <name>]"}
	}
	tag, paths := f.rest[0], f.rest[1:]

	c, err := newBranchCLI(f.one("remote"), issues.Ref)
	if err != nil {
		return err
	}

	// The tag has to be an annotated tag on the server before artifacts can hang
	// off it: a release whose notes nobody wrote is a release page with no
	// description, and the artifacts would be the only thing on it.
	typ, err := c.git.Run(nil, "cat-file", "-t", "refs/tags/"+tag)
	if err != nil {
		return fmt.Errorf("no tag %s here; create and push the release first "+
			"(vole release create %s -F notes.md && git push --follow-tags)", tag, tag)
	}
	if strings.TrimSpace(string(typ)) != "tag" {
		return fmt.Errorf("%s is a lightweight tag; a release needs an annotated tag with notes "+
			"(git tag -a %s -F notes.md)", tag, tag)
	}

	remoteURL, err := gitRemoteURL(c.git.Dir, c.remote)
	if err != nil {
		return err
	}
	arts := make([]releases.Artifact, 0, len(paths))
	seen := map[string]string{}
	for _, p := range paths {
		name := filepath.Base(p)
		if err := releases.ValidName(name); err != nil {
			return err
		}
		if prev, dup := seen[name]; dup && prev != p {
			return fmt.Errorf("two files would be attached as %q (%s and %s); rename one", name, prev, p)
		}
		seen[name] = p
	}

	tx, err := dialTransfer(remoteURL, "upload")
	if err != nil {
		return err
	}
	defer tx.Close()

	for _, p := range paths {
		name := filepath.Base(p)
		pointer, err := tx.Upload(p)
		if err != nil {
			return fmt.Errorf("upload %s: %w", p, err)
		}
		fmt.Printf("uploaded %s  %s  %s\n", name, humanSize(pointer.Size), shortOID(pointer.OID))
		arts = append(arts, releases.Artifact{Name: name, OID: pointer.OID, Size: pointer.Size})
	}

	message := fmt.Sprintf("release: %s artifacts", tag)
	write := func() error { return writePointers(c.git, tag, arts, message, c.author) }
	if err := write(); err != nil {
		return err
	}
	if err := c.commitAndPush(false, write); err != nil {
		return err
	}
	fmt.Printf("attached %d artifact(s) to %s on %s\n", len(arts), tag, issues.Ref)
	return nil
}

// writePointers records the artifacts on the metadata branch. It is idempotent so
// a lost push race can simply re-apply it on the new tip.
func writePointers(g *gitx.Repo, tag string, arts []releases.Artifact, message, author string) error {
	_, err := gitx.CommitFiles(g, issues.Ref, func(files map[string][]byte) error {
		for _, a := range arts {
			files[releases.Path(tag, a.Name)] = lfs.Pointer{OID: a.OID, Size: a.Size}.Encode()
		}
		return nil
	}, message, author)
	return err
}

func shortOID(oid string) string {
	if len(oid) > 12 {
		return oid[:12]
	}
	return oid
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// gitRemoteURL reads the URL a metadata push would go to, so the upload and the
// pointer land on the same instance.
func gitRemoteURL(gitDir, remote string) (string, error) {
	cmd := exec.Command("git", "remote", "get-url", remote)
	cmd.Dir = gitDir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("no remote named %q (%s); an artifact upload needs the SSH URL "+
			"of the instance to attach to", remote, strings.TrimSpace(stderr.String()))
	}
	u := strings.TrimSpace(string(out))
	if u == "" {
		return "", fmt.Errorf("remote %q has no URL", remote)
	}
	return u, nil
}

// ---------- protocol ----------
//
// git's pkt-line framing over the SSH session's stdin/stdout. The server side is
// internal/lfs.Transfer; the framing here mirrors it, and a test drives this
// client against the real handler rather than a mock, so a change to one that does
// not match the other fails immediately.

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

// ---------- session ----------

type transfer struct {
	p     *pktConn
	cmd   *exec.Cmd
	stdin io.Closer
	// closed guards Close so a deferred Close after an error is harmless.
	closed bool
}

// dialTransfer starts `ssh host git-lfs-transfer <repo> <op>` and negotiates the
// protocol version. remote is the URL of the git remote, so the upload cannot
// land on a different instance than the push.
func dialTransfer(remote, op string) (*transfer, error) {
	host, port, path, err := parseSSHRemote(remote)
	if err != nil {
		return nil, err
	}
	// VOLE_SSH_COMMAND mirrors GIT_SSH_COMMAND, so a key or config that makes the
	// push work makes the upload work.
	base := []string{"ssh"}
	if v := strings.TrimSpace(os.Getenv("VOLE_SSH_COMMAND")); v != "" {
		base = strings.Fields(v)
	}
	args := append([]string{}, base[1:]...)
	args = append(args, "-T", "-o", "BatchMode=yes")
	if port != "" {
		args = append(args, "-p", port)
	}
	args = append(args, host, "git-lfs-transfer", path, op)

	cmd := exec.Command(base[0], args...)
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
	t := &transfer{p: newPktConn(stdout, stdin), cmd: cmd, stdin: stdin}
	if err := t.hello(); err != nil {
		t.Close()
		return nil, err
	}
	return t, nil
}

// hello reads the capability advertisement and negotiates the version. It is a
// separate step from starting ssh so a test can drive it over a pipe.
func (t *transfer) hello() error {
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
	if !containsString(caps, "version=1") {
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

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// Upload sends one file and returns the pointer that names it. The object is
// hashed locally first, so a file that changes while it is being sent cannot be
// filed under a key that lies about its content — the store checks the same sum
// on arrival and would refuse it anyway.
func (t *transfer) Upload(path string) (lfs.Pointer, error) {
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

func (t *transfer) batch(oid string, size int64) (string, error) {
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
	return "", fmt.Errorf("the server did not answer for object %s", shortOID(oid))
}

func (t *transfer) put(oid string, size int64, r io.Reader) error {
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

func (t *transfer) verify(oid string, size int64) error {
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

func (t *transfer) Close() error {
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

// parseSSHRemote turns a git remote URL into the pieces ssh needs. It accepts the
// URL form (ssh://git@host:port/repo.git) and git's scp-like shorthand
// (git@host:repo.git), because a clone URL may be either.
func parseSSHRemote(remote string) (host, port, path string, err error) {
	if !strings.Contains(remote, "://") {
		i := strings.Index(remote, ":")
		if i < 0 {
			return "", "", "", fmt.Errorf("%q is not an SSH remote", remote)
		}
		user, h := remote[:i], remote[i+1:]
		if user == "" || h == "" {
			return "", "", "", fmt.Errorf("%q is not an SSH remote", remote)
		}
		return user, "", "/" + strings.TrimPrefix(h, "/"), nil
	}
	u, err := url.Parse(remote)
	if err != nil {
		return "", "", "", fmt.Errorf("%q is not a URL: %w", remote, err)
	}
	if u.Scheme != "ssh" {
		return "", "", "", fmt.Errorf("artifacts upload over SSH only, and %q is %s: "+
			"add an ssh remote and attach through it", remote, u.Scheme)
	}
	if u.Hostname() == "" {
		return "", "", "", fmt.Errorf("%q has no host", remote)
	}
	user := u.User.Username()
	if user == "" {
		user = "git"
	}
	p := u.Path
	if p == "" {
		return "", "", "", fmt.Errorf("%q names no repository", remote)
	}
	return user + "@" + u.Hostname(), u.Port(), p, nil
}

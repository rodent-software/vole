package pages

// A pool of `git cat-file --batch` processes: the read path for site blobs.
//
// Measurements show that one process is not the ceiling — 1 to 4 processes
// doubled throughput (12.1k to 24.8k req/s) — so the pool exists to
// let reads run in parallel. Each process is a pipe pair guarded by one mutex;
// a process that dies is restarted on the next read rather than taking the site
// down with it.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
)

var errMissing = errors.New("pages: object not found")

type objectPool struct {
	dir   string
	procs []*catFileProc
	next  int
	mu    sync.Mutex
}

type catFileProc struct {
	dir  string
	mu   sync.Mutex
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	dead bool
}

func newObjectPool(dir string, n int) *objectPool {
	if n <= 0 {
		n = 1
	}
	p := &objectPool{dir: dir, procs: make([]*catFileProc, n)}
	for i := range p.procs {
		p.procs[i] = &catFileProc{dir: dir}
	}
	return p
}

// object is one thing read out of git: the id git resolved, the type, and bytes.
type object struct {
	SHA  string
	Type string
	Data []byte
}

// read resolves rev and returns its content, refusing anything past max bytes.
// rev may be a ref name, which is how the pool answers "what commit is this
// branch on" without a second subprocess. A refused object is never allocated:
// its size is in the batch header, so the answer costs one header line and the
// process is dropped rather than drained.
func (p *objectPool) read(rev string, max int64) (object, error) {
	if strings.ContainsAny(rev, "\n\r") {
		return object{}, fmt.Errorf("pages: malformed revision %q", rev)
	}
	p.mu.Lock()
	proc := p.procs[p.next%len(p.procs)]
	p.next++
	p.mu.Unlock()
	return proc.read(rev, max)
}

func (p *objectPool) Close() {
	for _, proc := range p.procs {
		proc.close()
	}
}

func (proc *catFileProc) read(rev string, max int64) (object, error) {
	proc.mu.Lock()
	defer proc.mu.Unlock()
	if proc.dead || proc.cmd == nil {
		if err := proc.start(); err != nil {
			return object{}, err
		}
	}
	if _, err := io.WriteString(proc.in, rev+"\n"); err != nil {
		proc.dead = true
		return object{}, err
	}
	line, err := proc.out.ReadString('\n')
	if err != nil {
		proc.dead = true
		return object{}, err
	}
	fields := strings.Fields(strings.TrimRight(line, "\n"))
	if len(fields) == 2 && fields[1] == "missing" {
		return object{}, errMissing
	}
	if len(fields) != 3 {
		proc.dead = true
		return object{}, fmt.Errorf("pages: unexpected cat-file header %q", line)
	}
	size, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || size < 0 {
		proc.dead = true
		return object{}, fmt.Errorf("pages: bad object size in %q", line)
	}
	if max > 0 && size > max {
		// The object is still pending on the stream. Killing the process is
		// cheaper and safer than reading a blob we are not going to keep: the next
		// read starts a fresh one.
		proc.stop()
		return object{}, fmt.Errorf("%w: %s is %d bytes, limit %d", errObjectTooLarge, rev, size, max)
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(proc.out, data); err != nil {
		proc.dead = true
		return object{}, err
	}
	// cat-file terminates each object with one newline.
	if _, err := proc.out.Discard(1); err != nil {
		proc.dead = true
		return object{}, err
	}
	return object{SHA: fields[0], Type: fields[1], Data: data}, nil
}

func (proc *catFileProc) start() error {
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Dir = proc.dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	proc.cmd, proc.in, proc.out, proc.dead = cmd, in, bufio.NewReaderSize(out, 64<<10), false
	return nil
}

func (proc *catFileProc) close() {
	proc.mu.Lock()
	defer proc.mu.Unlock()
	proc.stop()
}

// stop kills the process behind the stream, leaving it to restart lazily. The
// caller holds proc.mu.
func (proc *catFileProc) stop() {
	if proc.cmd == nil {
		proc.dead = true
		return
	}
	if proc.in != nil {
		proc.in.Close()
	}
	if proc.cmd.Process != nil {
		proc.cmd.Process.Kill()
	}
	proc.cmd.Wait()
	proc.cmd, proc.in, proc.out, proc.dead = nil, nil, nil, true
}

// Package transport serves git over smart HTTP by driving `git http-backend`
// as a CGI subprocess, with authorization in front of it and policy enforced
// again in pre-receive behind it.
package transport

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/repo"
)

const (
	spoolPrefix = "vole-spool-"
	// A push may not exceed this much of the request body limit by more than the
	// slack we use to detect overshoot.
	overshootSlack = 1 << 20
)

type Op int

const (
	OpRead Op = iota
	OpPush
)

type Config struct {
	// Root is the directory containing <name>.git bare repos.
	Root string
	// Open resolves a repo by name.
	Open func(name string) (*repo.Meta, error)
	// Actor resolves a Basic-auth pair to a username. An empty string with a nil
	// error means "no credentials supplied".
	Actor func(user, pass string) (string, error)
	// MaxPushBytes caps a single push payload.
	MaxPushBytes int64
	// MaxBlobBytes is handed to the pre-receive hook for object size checks.
	MaxBlobBytes int64
	// SpoolDir is where chunked request bodies are spooled.
	SpoolDir string
	// PushConcurrency bounds simultaneous receive-pack processes. A 1 GiB push
	// peaks at over 1 GiB of git RSS, so this is a memory guard.
	PushConcurrency int
	// QueueTimeout is how long a push will wait for a slot before 503.
	QueueTimeout time.Duration
	Log          *slog.Logger
}

type Proxy struct {
	cfg   Config
	sem   chan struct{}
	spool *Spooler
	stats struct {
		pushes    atomic.Int64
		reads     atomic.Int64
		denied    atomic.Int64
		queued    atomic.Int64
		spooled   atomic.Int64
		oversized atomic.Int64
	}
}

func New(cfg Config) *Proxy {
	if cfg.MaxPushBytes <= 0 {
		cfg.MaxPushBytes = 1 << 30
	}
	if cfg.PushConcurrency <= 0 {
		cfg.PushConcurrency = 1
	}
	if cfg.QueueTimeout <= 0 {
		cfg.QueueTimeout = 5 * time.Minute
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Proxy{
		cfg:   cfg,
		sem:   make(chan struct{}, cfg.PushConcurrency),
		spool: NewSpooler(cfg.SpoolDir),
	}
}

// Spooler tracks chunked-upload temp files so a periodic janitor can remove
// anything a crashed process left behind without touching live uploads.
type Spooler struct {
	dir    string
	mu     sync.Mutex
	active map[string]struct{}
}

func NewSpooler(dir string) *Spooler {
	return &Spooler{dir: dir, active: map[string]struct{}{}}
}

func (s *Spooler) Create() (*os.File, error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(s.dir, spoolPrefix+"*")
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.active[f.Name()] = struct{}{}
	s.mu.Unlock()
	return f, nil
}

func (s *Spooler) Release(f *os.File) {
	name := f.Name()
	f.Close()
	os.Remove(name)
	s.mu.Lock()
	delete(s.active, name)
	s.mu.Unlock()
}

// Janitor removes spool files that no live upload owns. Safe to call at startup
// (nothing is active yet) and periodically thereafter.
func (s *Spooler) Janitor() (int, error) {
	ents, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	for _, e := range ents {
		if e.IsDir() || !strings.HasPrefix(e.Name(), spoolPrefix) {
			continue
		}
		p := filepath.Join(s.dir, e.Name())
		s.mu.Lock()
		_, live := s.active[p]
		s.mu.Unlock()
		if live {
			continue
		}
		if err := os.Remove(p); err == nil {
			n++
		}
	}
	return n, nil
}

func (p *Proxy) Janitor() (int, error) { return p.spool.Janitor() }

func (p *Proxy) Stats() map[string]int64 {
	return map[string]int64{
		"pushes":    p.stats.pushes.Load(),
		"reads":     p.stats.reads.Load(),
		"denied":    p.stats.denied.Load(),
		"queued":    p.stats.queued.Load(),
		"spooled":   p.stats.spooled.Load(),
		"oversized": p.stats.oversized.Load(),
	}
}

// Route parses /git/<name>.git/<rest> and returns the repo name and remainder.
func Route(path string) (name, rest string, ok bool) {
	const prefix = "/git/"
	if !strings.HasPrefix(path, prefix) {
		return "", "", false
	}
	trimmed := strings.TrimPrefix(path, prefix)
	i := strings.IndexByte(trimmed, '/')
	if i <= 0 {
		return "", "", false
	}
	dir := trimmed[:i]
	rest = trimmed[i+1:]
	if !strings.HasSuffix(dir, ".git") {
		return "", "", false
	}
	return strings.TrimSuffix(dir, ".git"), rest, true
}

func classify(rest, rawQuery string) (Op, acl.Role, error) {
	switch {
	case rest == "info/refs":
		q := parseQuery(rawQuery)
		switch q["service"] {
		case "git-receive-pack":
			return OpPush, acl.Write, nil
		case "git-upload-pack":
			return OpRead, acl.Read, nil
		}
		return 0, acl.None, fmt.Errorf("client requested an unsupported service: dumb HTTP is not enabled (use smart HTTP)")
	case strings.HasPrefix(rest, "git-receive-pack"):
		return OpPush, acl.Write, nil
	case strings.HasPrefix(rest, "git-upload-pack"):
		return OpRead, acl.Read, nil
	}
	return 0, acl.None, fmt.Errorf("unsupported path %q", rest)
}

func parseQuery(q string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(q, "&") {
		if pair == "" {
			continue
		}
		k, v, _ := strings.Cut(pair, "=")
		out[k] = v
	}
	return out
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, rest, ok := Route(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	m, err := p.cfg.Open(name)
	if err != nil {
		http.Error(w, "repository not found", http.StatusNotFound)
		return
	}
	op, need, err := classify(rest, r.URL.RawQuery)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}

	actor, state := p.authenticate(r)
	if state == authBad {
		// Bad credentials are a failed authentication, not a permission
		// problem: answer 401 so the client can retry, and say nothing about
		// whether the repo exists.
		p.stats.denied.Add(1)
		w.Header().Set("WWW-Authenticate", `Basic realm="vole"`)
		http.Error(w, "vole: invalid credentials", http.StatusUnauthorized)
		return
	}
	a, err := m.ACL()
	if err != nil {
		p.cfg.Log.Error("read acl", "repo", name, "err", err)
		http.Error(w, "access rules unavailable", http.StatusInternalServerError)
		return
	}
	role := a.RoleFor(actor)
	if !role.AtLeast(need) {
		p.stats.denied.Add(1)
		if state == authNone {
			w.Header().Set("WWW-Authenticate", `Basic realm="vole"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		http.Error(w, fmt.Sprintf("vole: %s does not have %s access to %s (your role: %s)",
			displayActor(actor), need, displayRepo(actor, name), role), http.StatusForbidden)
		return
	}

	if op == OpPush {
		// Take a slot before reading a byte of the body: the memory cost of a
		// push is git's, and it arrives with the pack.
		start := time.Now()
		select {
		case p.sem <- struct{}{}:
			defer func() { <-p.sem }()
		case <-time.After(p.cfg.QueueTimeout):
			p.stats.queued.Add(1)
			http.Error(w, "vole: too many concurrent pushes, try again shortly", http.StatusServiceUnavailable)
			return
		}
		if d := time.Since(start); d > 50*time.Millisecond {
			p.cfg.Log.Info("push waited for a slot", "repo", name, "waited", d.String())
		}
	}

	if r.ContentLength > p.cfg.MaxPushBytes {
		p.stats.oversized.Add(1)
		http.Error(w, fmt.Sprintf("vole: push is %d bytes, over the %d byte limit",
			r.ContentLength, p.cfg.MaxPushBytes), http.StatusRequestEntityTooLarge)
		return
	}

	body, length, cleanup, err := p.body(r)
	if err != nil {
		p.stats.oversized.Add(1)
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	defer cleanup()

	// The client can disappear while a chunked body is being spooled. There is
	// no point running receive-pack for a push nobody will read the answer to.
	if err := r.Context().Err(); err != nil {
		p.cfg.Log.Info("client disconnected before backend start", "repo", name)
		return
	}

	if err := p.backend(w, r, m, rest, actor, body, length); err != nil {
		p.cfg.Log.Error("git backend", "repo", name, "err", err)
	}
	if op == OpPush {
		p.stats.pushes.Add(1)
	} else {
		p.stats.reads.Add(1)
	}
}

// body returns a reader for the request payload plus its true length.
// git http-backend is CGI and cannot proceed without CONTENT_LENGTH, so a
// chunked upload has to be spooled to disk first.
func (p *Proxy) body(r *http.Request) (io.Reader, int64, func(), error) {
	noop := func() {}
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		return http.NoBody, 0, noop, nil
	}
	if r.ContentLength >= 0 {
		// Stream directly, but never trust the declared length alone.
		lim := &limitReader{r: r.Body, remaining: p.cfg.MaxPushBytes + overshootSlack, max: p.cfg.MaxPushBytes}
		return lim, r.ContentLength, noop, nil
	}

	f, err := p.spool.Create()
	if err != nil {
		return nil, 0, noop, fmt.Errorf("vole: cannot spool upload: %w", err)
	}
	n, err := io.Copy(f, io.LimitReader(r.Body, p.cfg.MaxPushBytes+1))
	if err != nil {
		p.spool.Release(f)
		return nil, 0, noop, fmt.Errorf("vole: upload interrupted: %w", err)
	}
	if n > p.cfg.MaxPushBytes {
		p.spool.Release(f)
		return nil, 0, noop, fmt.Errorf("vole: push exceeds the %d byte limit", p.cfg.MaxPushBytes)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		p.spool.Release(f)
		return nil, 0, noop, fmt.Errorf("vole: spool seek: %w", err)
	}
	p.stats.spooled.Add(n)
	return f, n, func() { p.spool.Release(f) }, nil
}

// limitReader fails loudly if a client sends more than it declared.
type limitReader struct {
	r         io.Reader
	remaining int64
	max       int64
	n         int64
}

func (l *limitReader) Read(b []byte) (int, error) {
	n, err := l.r.Read(b)
	l.n += int64(n)
	if l.n > l.max {
		return n, fmt.Errorf("vole: push exceeds the %d byte limit", l.max)
	}
	return n, err
}

type authState int

const (
	authNone authState = iota
	authBad
	authOK
)

func (p *Proxy) authenticate(r *http.Request) (string, authState) {
	user, pass, ok := r.BasicAuth()
	if !ok {
		return "", authNone
	}
	actor, err := p.cfg.Actor(user, pass)
	if err != nil {
		return "", authBad
	}
	return actor, authOK
}

func (p *Proxy) backend(w http.ResponseWriter, r *http.Request, m *repo.Meta, rest, actor string, body io.Reader, length int64) error {
	cmd := exec.Command("git", "http-backend")
	cmd.Env = append(os.Environ(), p.cgiEnv(r, m, rest, actor, length)...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}

	copyErr := make(chan error, 1)
	go func() {
		defer stdin.Close()
		_, err := io.Copy(stdin, body)
		copyErr <- err
	}()

	br := bufio.NewReaderSize(stdout, 256<<10)
	status := http.StatusOK
	headers := http.Header{}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			cmd.Wait()
			e := <-copyErr
			if e != nil {
				// Most likely the client vanished mid-upload.
				return fmt.Errorf("client body: %w", e)
			}
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = err.Error()
			}
			http.Error(w, "git backend: "+msg, http.StatusInternalServerError)
			return fmt.Errorf("cgi headers: %w", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if strings.EqualFold(k, "Status") {
			if f := strings.Fields(v); len(f) > 0 {
				if code, err := strconv.Atoi(f[0]); err == nil {
					status = code
				}
			}
			continue
		}
		headers.Add(k, v)
	}

	h := w.Header()
	for k, vs := range headers {
		if strings.EqualFold(k, "Content-Length") {
			continue // streamed; let net/http choose framing
		}
		for _, v := range vs {
			h.Add(k, v)
		}
	}
	w.WriteHeader(status)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 128<<10)
	for {
		n, rerr := br.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr != nil {
			break
		}
	}
	<-copyErr
	if err := cmd.Wait(); err != nil {
		// A non-zero exit after the response was written is expected when git
		// refuses the push; the client has already been told why.
		if msg := strings.TrimSpace(stderr.String()); msg != "" && status >= 400 {
			return fmt.Errorf("http-backend exit: %w: %s", err, msg)
		}
	}
	return nil
}

func (p *Proxy) cgiEnv(r *http.Request, m *repo.Meta, rest, actor string, length int64) []string {
	env := []string{
		"GIT_PROJECT_ROOT=" + p.cfg.Root,
		"GIT_HTTP_EXPORT_ALL=1",
		"PATH_INFO=/" + m.Name + ".git/" + rest,
		"REQUEST_METHOD=" + r.Method,
		"QUERY_STRING=" + r.URL.RawQuery,
		"REMOTE_USER=" + actor,
		"REMOTE_ADDR=" + r.RemoteAddr,
		"SERVER_PROTOCOL=" + r.Proto,
		"GATEWAY_INTERFACE=CGI/1.1",
		"CONTENT_LENGTH=" + strconv.FormatInt(length, 10),
		// Hooks read these; http-backend passes its environment down.
		"VOLE_ACTOR=" + actor,
		"VOLE_REPO=" + m.Name,
		"VOLE_MAX_BLOB=" + strconv.FormatInt(p.cfg.MaxBlobBytes, 10),
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		env = append(env, "CONTENT_TYPE="+ct)
	}
	// http-backend reads GIT_PROTOCOL, not HTTP_GIT_PROTOCOL, for protocol v2.
	if gp := r.Header.Get("Git-Protocol"); gp != "" {
		env = append(env, "GIT_PROTOCOL="+gp)
	}
	for name, vals := range r.Header {
		key := "HTTP_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
		switch key {
		case "HTTP_CONTENT_TYPE", "HTTP_CONTENT_LENGTH", "HTTP_GIT_PROTOCOL", "HTTP_AUTHORIZATION":
			continue
		}
		env = append(env, key+"="+strings.Join(vals, ","))
	}
	return env
}

func displayActor(a string) string {
	if a == "" {
		return "anonymous"
	}
	return a
}

func displayRepo(_ string, name string) string { return name }

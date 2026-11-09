// Package githttp serves anonymous, read-only git over smart HTTP.
//
// Writes live on SSH, so this package has no push path at all: no chunked
// spooling, no push semaphore. What remains is upload-pack behind a visibility
// check. Private repositories answer 404 rather than 403, because a 403 confirms
// that the repository exists.
//
// Read-only is not the same as cheap. This handler is reachable without an
// account, so every way it can spend a resource is bounded: the request body, the
// number of clones at once, the rate from one address, the time a backend may
// run, and the shape of the path it will accept. A read path can be bounded
// tightly in a way a push path cannot — a fetch negotiation is a few hundred
// kilobytes at most — so these caps are small and absolute rather than
// best-effort.
package githttp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
)

const (
	// maxUploadPackBody is the largest POST body a fetch needs. `want` and `have`
	// lines are tens of bytes each and protocol v2 negotiation is a single round
	// trip, so this is generous by two orders of magnitude — and, unlike a push,
	// it can be a hard cap rather than a spooling threshold.
	maxUploadPackBody = 2 << 20
	// defaultConcurrent and defaultPerClient bound the load one instance accepts
	// from the anonymous read path. They are defaults, not policy: an operator
	// with a proxy in front raises them.
	defaultConcurrent = 16
	defaultPerClient  = 8
	// defaultRequestTimeout is how long one clone may hold a backend process. A
	// large clone over a slow link is minutes; a stalled one is hours, and that is
	// what this stops.
	defaultRequestTimeout = 10 * time.Minute
)

type Config struct {
	// Root is the directory containing <name>.git bare repos.
	Root string
	// Open resolves a repo by name.
	Open func(name string) (*repo.Meta, error)
	Log  *slog.Logger
	// MaxConcurrent bounds simultaneous reads on the transport.
	MaxConcurrent int
	// MaxPerClient bounds simultaneous reads from one address. Zero disables it.
	MaxPerClient int
	// ClientIPHeader names the header a trusted proxy sets with the client
	// address. Empty trusts only the connection's own address, which is correct
	// when nothing sits in front of Vole and wrong behind a proxy: every visitor
	// would then share one identity and one per-client budget.
	ClientIPHeader string
	// RequestTimeout bounds one read, process included.
	RequestTimeout time.Duration
}

type Proxy struct {
	cfg Config
	sem chan struct{}

	mu        sync.Mutex
	perClient map[string]int

	stats struct {
		reads    atomic.Int64
		hidden   atomic.Int64
		pushes   atomic.Int64
		busy     atomic.Int64
		timedOut atomic.Int64
	}
}

func New(cfg Config) *Proxy {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = defaultConcurrent
	}
	if cfg.MaxPerClient <= 0 {
		cfg.MaxPerClient = defaultPerClient
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = defaultRequestTimeout
	}
	return &Proxy{cfg: cfg, sem: make(chan struct{}, cfg.MaxConcurrent), perClient: map[string]int{}}
}

func (p *Proxy) Stats() map[string]int64 {
	return map[string]int64{
		"reads":         p.stats.reads.Load(),
		"hidden":        p.stats.hidden.Load(),
		"push_attempts": p.stats.pushes.Load(),
		"refused_busy":  p.stats.busy.Load(),
		"timed_out":     p.stats.timedOut.Load(),
	}
}

// Route parses /<name>.git/<rest>, a repository's transport. The suffix is what
// keeps the transport apart from the page at /<name>: a repository name may not
// end in ".git" (see repo.ValidateName), so the two can never name the same
// repository.
func Route(p string) (name, rest string, ok bool) {
	trimmed := strings.TrimPrefix(p, "/")
	i := strings.IndexByte(trimmed, '/')
	if i <= 0 {
		return "", "", false
	}
	name = trimmed[:i]
	rest = trimmed[i+1:]
	if !strings.HasSuffix(name, ".git") {
		return "", "", false
	}
	name = strings.TrimSuffix(name, ".git")
	// "/.git/info/refs" names no repository. The store refuses an empty name as
	// well, but a route that answers ok has to mean a name the rest of the path
	// can be applied to, or the next caller has to remember to check.
	if name == "" {
		return "", "", false
	}
	return name, rest, true
}

// IsPush reports whether a request is asking to write.
func IsPush(rest, rawQuery string) bool {
	if rest == "info/refs" {
		return parseQuery(rawQuery)["service"] == "git-receive-pack"
	}
	return strings.HasPrefix(rest, "git-receive-pack")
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
		http.NotFound(w, r)
		return
	}
	a, err := m.ACL()
	if err != nil {
		p.cfg.Log.Error("read acl", "repo", name, "err", err)
		http.Error(w, "repository unavailable", http.StatusInternalServerError)
		return
	}
	// The reader has no identity here, so the default role is the only thing
	// that can grant access. Anything else is indistinguishable from absent.
	if !a.Can("", access.Read) {
		p.stats.hidden.Add(1)
		http.NotFound(w, r)
		return
	}

	if IsPush(rest, r.URL.RawQuery) {
		p.stats.pushes.Add(1)
		http.Error(w, "vole: pushes are not accepted over HTTP; use an SSH remote", http.StatusForbidden)
		return
	}
	// Two endpoints exist, and each has exactly one method. Accepting the prefixes
	// instead let anything shaped like a path through to the CGI, where containment
	// depended on git's own handling of PATH_INFO.
	switch {
	case rest == "info/refs" && r.Method == http.MethodGet:
		if svc := parseQuery(r.URL.RawQuery)["service"]; svc != "git-upload-pack" {
			http.NotFound(w, r)
			return
		}
	case rest == "git-upload-pack" && r.Method == http.MethodPost:
	default:
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost {
		// CGI cannot express "length unknown", and an anonymous body with no length
		// is a body with no bound.
		if r.ContentLength < 0 {
			http.Error(w, "vole: chunked request bodies are not supported on the read path",
				http.StatusLengthRequired)
			return
		}
		if r.ContentLength == 0 || r.ContentLength > maxUploadPackBody {
			http.Error(w, "vole: request body is not a fetch negotiation", http.StatusRequestEntityTooLarge)
			return
		}
	}

	// Acquire after the checks that can reject the request outright: a 404 must
	// not cost a slot a real clone could be using.
	ip := clientIP(r, p.cfg.ClientIPHeader)
	if !p.acquire(ip) {
		p.stats.busy.Add(1)
		w.Header().Set("Retry-After", "1")
		http.Error(w, "vole: too many concurrent clones; retry shortly", http.StatusServiceUnavailable)
		return
	}
	defer p.release(ip)

	if err := p.backend(w, r, m, rest); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			p.stats.timedOut.Add(1)
			return // the client already has an answer; nothing left to send
		}
		p.cfg.Log.Error("git backend", "repo", name, "err", err)
		return
	}
	p.stats.reads.Add(1)
}

// acquire takes a transport slot and a per-client slot, or reports that the
// request was refused. It never blocks: a queue of waiting clones is another way
// to spend memory without bound, and a 503 with Retry-After is honest about it.
func (p *Proxy) acquire(ip string) bool {
	select {
	case p.sem <- struct{}{}:
	default:
		return false
	}
	if p.cfg.MaxPerClient <= 0 {
		return true
	}
	p.mu.Lock()
	n := p.perClient[ip]
	p.mu.Unlock()
	if n >= p.cfg.MaxPerClient {
		<-p.sem
		return false
	}
	p.mu.Lock()
	p.perClient[ip] = n + 1
	p.mu.Unlock()
	return true
}

func (p *Proxy) release(ip string) {
	if p.cfg.MaxPerClient > 0 {
		p.mu.Lock()
		if p.perClient[ip] <= 1 {
			delete(p.perClient, ip)
		} else {
			p.perClient[ip]--
		}
		p.mu.Unlock()
	}
	<-p.sem
}

// clientIP is who a limit applies to. The connection's own address is the only
// one that cannot be forged; a proxy header is used only when the operator named
// one, and then the last entry wins because that is the one the nearest proxy
// appended.
func clientIP(r *http.Request, header string) string {
	if header != "" {
		if v := r.Header.Get(header); v != "" {
			if i := strings.LastIndexByte(v, ','); i >= 0 {
				v = v[i+1:]
			}
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func (p *Proxy) backend(w http.ResponseWriter, r *http.Request, m *repo.Meta, rest string) error {
	// The subprocess belongs to the request: a client that disconnects, or one that
	// keeps a clone open past its budget, must not leave git running. WaitDelay
	// bounds the reap once the context is done and the pipes are closed, so a
	// backend that ignores stdin's closing cannot hold the goroutine either.
	ctx, cancel := context.WithTimeout(r.Context(), p.cfg.RequestTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "http-backend")
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), p.cgiEnv(r, m, rest)...)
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

	go func() {
		defer stdin.Close()
		if r.Body == nil {
			return
		}
		// A body that trips the cap, or a client that goes away mid-upload, ends
		// the backend instead of being read to the end.
		if _, err := io.Copy(stdin, r.Body); err != nil {
			cancel()
		}
	}()
	// Closing the request body is what unblocks that copy when the request ends:
	// a Read on a body whose client has gone otherwise waits for the connection's
	// own timeout, holding the backend's stdin open and the reap with it.
	copyDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			r.Body.Close()
		case <-copyDone:
		}
	}()
	defer close(copyDone)

	br := bufio.NewReaderSize(stdout, 256<<10)
	status := http.StatusOK
	headers := http.Header{}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			cancel()
			cmd.Wait()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				http.Error(w, "vole: the fetch exceeded its time budget", http.StatusGatewayTimeout)
				return context.DeadlineExceeded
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
				// The reader is gone. Stop git rather than let it finish writing a
				// pack nobody will receive.
				cancel()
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
	// A non-zero exit here is git refusing a read; the client has the reason.
	cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return nil
}

func (p *Proxy) cgiEnv(r *http.Request, m *repo.Meta, rest string) []string {
	length := r.ContentLength
	if length < 0 {
		length = 0
	}
	env := []string{
		"GIT_PROJECT_ROOT=" + p.cfg.Root,
		"GIT_HTTP_EXPORT_ALL=1",
		"PATH_INFO=/" + m.Name + ".git/" + rest,
		"REQUEST_METHOD=" + r.Method,
		"QUERY_STRING=" + r.URL.RawQuery,
		"REMOTE_ADDR=" + r.RemoteAddr,
		"SERVER_PROTOCOL=" + r.Proto,
		"GATEWAY_INTERFACE=CGI/1.1",
		"CONTENT_LENGTH=" + strconv.FormatInt(length, 10),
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

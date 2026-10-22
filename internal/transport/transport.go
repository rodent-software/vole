// Package transport serves anonymous, read-only git over smart HTTP.
//
// Writes live on SSH, so this package has no push path at all: no chunked
// spooling, no push semaphore, no byte cap. Those existed only for POST bodies
// that carried packs. What remains is upload-pack behind a visibility check.
// Private repositories answer 404 rather than 403, because a 403 confirms that
// the repository exists.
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
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/repo"
)

type Config struct {
	// Root is the directory containing <name>.git bare repos.
	Root string
	// Open resolves a repo by name.
	Open func(name string) (*repo.Meta, error)
	Log  *slog.Logger
}

type Proxy struct {
	cfg   Config
	stats struct {
		reads  atomic.Int64
		hidden atomic.Int64
		pushes atomic.Int64
	}
}

func New(cfg Config) *Proxy {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Proxy{cfg: cfg}
}

func (p *Proxy) Stats() map[string]int64 {
	return map[string]int64{
		"reads":         p.stats.reads.Load(),
		"hidden":        p.stats.hidden.Load(),
		"push_attempts": p.stats.pushes.Load(),
	}
}

// Route parses /git/<name>.git/<rest>.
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
	if !a.Can("", acl.Read) {
		p.stats.hidden.Add(1)
		http.NotFound(w, r)
		return
	}

	if IsPush(rest, r.URL.RawQuery) {
		p.stats.pushes.Add(1)
		http.Error(w, "vole: pushes are not accepted over HTTP; use an SSH remote", http.StatusForbidden)
		return
	}
	if rest != "info/refs" && !strings.HasPrefix(rest, "git-upload-pack") {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// upload-pack request bodies are small (wants/haves). CGI cannot express
	// "length unknown", so refuse rather than buffer.
	if r.Method == http.MethodPost && r.ContentLength < 0 {
		http.Error(w, "vole: chunked request bodies are not supported on the read path",
			http.StatusLengthRequired)
		return
	}

	if err := p.backend(w, r, m, rest); err != nil {
		p.cfg.Log.Error("git backend", "repo", name, "err", err)
		return
	}
	p.stats.reads.Add(1)
}

func (p *Proxy) backend(w http.ResponseWriter, r *http.Request, m *repo.Meta, rest string) error {
	cmd := exec.Command("git", "http-backend")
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
		if r.Body != nil {
			io.Copy(stdin, r.Body)
		}
	}()

	br := bufio.NewReaderSize(stdout, 256<<10)
	status := http.StatusOK
	headers := http.Header{}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			cmd.Wait()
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
	// A non-zero exit here is git refusing a read; the client has the reason.
	cmd.Wait()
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

// Spike C: can we serve a repo's static site straight out of git trees, and
// how does it compare to serving the same content from a filesystem?
//
// Builds a 10k-file tree, then serves it four ways:
//
//	tree-nocache-1proc     one long-lived `git cat-file --batch`, no cache
//	tree-nocache-4proc     four cat-file processes over the same object store
//	tree-warmcache-4proc   four processes with an in-memory blob cache
//	filesystem-baseline    the same content exported to disk and served
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- git plumbing ----------

type catFile struct {
	cmd   *exec.Cmd
	in    *bufio.Writer
	out   *bufio.Reader
	mu    sync.Mutex
	pipe  io.WriteCloser
	calls int64
}

func newCatFile(dir string) (*catFile, error) {
	cmd := exec.Command("git", "cat-file", "--batch")
	cmd.Env = append(os.Environ(), "GIT_DIR="+dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &catFile{cmd: cmd, in: bufio.NewWriterSize(in, 64<<10), out: bufio.NewReaderSize(out, 256<<10), pipe: in}, nil
}

type object struct {
	oid  string
	typ  string
	data []byte
}

func (c *catFile) get(spec string) (*object, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.in.WriteString(spec + "\n"); err != nil {
		return nil, err
	}
	if err := c.in.Flush(); err != nil {
		return nil, err
	}
	header, err := c.out.ReadString('\n')
	if err != nil {
		return nil, err
	}
	f := strings.Fields(strings.TrimRight(header, "\n"))
	if len(f) == 2 && f[1] == "missing" {
		return nil, os.ErrNotExist
	}
	if len(f) != 3 {
		return nil, fmt.Errorf("bad cat-file header %q", header)
	}
	size, err := strconv.Atoi(f[2])
	if err != nil {
		return nil, err
	}
	buf := make([]byte, size+1) // trailing newline
	if _, err := io.ReadFull(c.out, buf); err != nil {
		return nil, err
	}
	c.calls++
	return &object{oid: f[0], typ: f[1], data: buf[:size]}, nil
}

// pool spreads reads over several cat-file processes.
type pool struct {
	cs []*catFile
	i  int
	mu sync.Mutex
}

func newPool(dir string, n int) (*pool, error) {
	p := &pool{}
	for i := 0; i < n; i++ {
		c, err := newCatFile(dir)
		if err != nil {
			return nil, err
		}
		p.cs = append(p.cs, c)
	}
	return p, nil
}

func (p *pool) get(spec string) (*object, error) {
	p.mu.Lock()
	c := p.cs[p.i%len(p.cs)]
	p.i++
	p.mu.Unlock()
	return c.get(spec)
}

// ---------- cache ----------

type cache struct {
	mu sync.RWMutex
	m  map[string]*object
	n  int64
}

func newCache() *cache { return &cache{m: map[string]*object{}} }

func (c *cache) get(k string) (*object, bool) {
	c.mu.RLock()
	o, ok := c.m[k]
	c.mu.RUnlock()
	return o, ok
}

func (c *cache) put(k string, o *object) {
	c.mu.Lock()
	if _, exists := c.m[k]; !exists {
		c.m[k] = o
		c.n += int64(len(o.data))
	}
	c.mu.Unlock()
}

// ---------- server ----------

type siteServer struct {
	p        *pool
	commit   string
	cache    *cache
	useCache bool
}

func contentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "application/javascript"
	case ".json":
		return "application/json"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".md":
		return "text/markdown; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func (s *siteServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	p = strings.TrimPrefix(p, "files/")
	if p == "" {
		http.NotFound(w, r)
		return
	}
	spec := s.commit + ":" + p
	var o *object
	if s.useCache {
		if hit, ok := s.cache.get(spec); ok {
			o = hit
		}
	}
	if o == nil {
		var err error
		o, err = s.p.get(spec)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if o.typ != "blob" {
			http.NotFound(w, r)
			return
		}
		if s.useCache {
			s.cache.put(spec, o)
		}
	}
	h := w.Header()
	h.Set("ETag", `"`+o.oid+`"`)
	h.Set("Content-Type", contentType(p))
	h.Set("Cache-Control", "public, max-age=60")
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, o.oid) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(o.data)))
	w.Write(o.data)
}

// ---------- fixture ----------

// fileContent keeps the fixture and the byte accounting in sync.
func fileContent(i int) string {
	body := strings.Repeat("<p>hello from a static site</p>\n", 60) // ~1.7 KiB
	return fmt.Sprintf("<!-- %d -->\n%s%d", i, body, i%7)
}

// buildTree creates `files` blobs named like dir-XX/file-YYY.html in one commit.
func buildTree(dir string, files int) (string, error) {
	os.RemoveAll(dir)
	if _, err := runCmd("", nil, "git", "init", "--bare", "-q", dir); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	for i := 0; i < files; i++ {
		content := fileContent(i)
		fmt.Fprintf(&buf, "blob\nmark :%d\ndata %d\n%s\n", i+1, len(content), content)
	}
	fmt.Fprintf(&buf, "commit refs/heads/main\ncommitter spike <spike@example.com> 1700000000 +0000\ndata 5\ninit\n")
	for i := 0; i < files; i++ {
		name := fmt.Sprintf("dir-%02d/file-%03d.html", i%100, i)
		fmt.Fprintf(&buf, "M 100644 :%d %s\n", i+1, name)
	}
	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Env = append(os.Environ(), "GIT_DIR="+dir)
	cmd.Stdin = &buf
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("fast-import: %w: %s", err, errb.String())
	}
	out, err := runCmd(dir, nil, "git", "rev-parse", "refs/heads/main")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func runCmd(dir string, env []string, args ...string) (string, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// ---------- load ----------

type sample struct {
	name      string
	ok        int64
	errs      int64
	latencies []int64
	elapsed   time.Duration
}

func (s *sample) report() map[string]any {
	sort.Slice(s.latencies, func(i, j int) bool { return s.latencies[i] < s.latencies[j] })
	p := func(q float64) float64 {
		if len(s.latencies) == 0 {
			return 0
		}
		i := int(q * float64(len(s.latencies)-1))
		return float64(s.latencies[i]) / 1e6
	}
	return map[string]any{
		"server":      s.name,
		"requests_ok": s.ok,
		"errors":      s.errs,
		"elapsed_s":   s.elapsed.Seconds(),
		"rps":         float64(s.ok) / s.elapsed.Seconds(),
		"p50_ms":      p(0.50),
		"p95_ms":      p(0.95),
		"p99_ms":      p(0.99),
		"max_ms":      p(1.0),
	}
}

func drive(handler http.Handler, paths []string, conc, total int) *sample {
	addr, _ := freePort()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		panic(err)
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	defer srv.Close()

	s := &sample{}
	jobs := make(chan string, 1024)
	var wg sync.WaitGroup
	var mu sync.Mutex
	s.name = ""
	start := time.Now()
	tr := &http.Transport{MaxIdleConnsPerHost: conc, DisableKeepAlives: false}
	client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				t0 := time.Now()
				resp, err := client.Get("http://" + addr + "/files/" + p)
				if err != nil {
					mu.Lock()
					s.errs++
					mu.Unlock()
					continue
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				d := time.Since(t0).Nanoseconds()
				mu.Lock()
				s.latencies = append(s.latencies, d)
				if resp.StatusCode == 200 {
					s.ok++
				} else {
					s.errs++
				}
				mu.Unlock()
			}
		}()
	}
	// Deliberately random order so we exercise the 10k-file tree, not one dir.
	step := 7919 // coprime with 10000
	for i := 0; i < total; i++ {
		idx := (i * step) % len(paths)
		jobs <- paths[idx]
	}
	close(jobs)
	wg.Wait()
	s.elapsed = time.Since(start)
	return s
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func freePort() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	return l.Addr().String(), nil
}

func main() {
	files := flag.Int("files", 10000, "files in the tree")
	conc := flag.Int("conc", 16, "concurrent clients")
	reqs := flag.Int("reqs", 4000, "total requests per configuration")
	flag.Parse()

	root, err := os.MkdirTemp("", "vole-spike-c-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)

	repo := filepath.Join(root, "site.git")
	start := time.Now()
	commit, err := buildTree(repo, *files)
	if err != nil {
		panic(err)
	}
	built := time.Since(start)

	paths := make([]string, *files)
	var totalBytes int64
	for i := 0; i < *files; i++ {
		paths[i] = fmt.Sprintf("dir-%02d/file-%03d.html", i%100, i)
		totalBytes += int64(len(fileContent(i)))
	}

	results := []map[string]any{{
		"scenario":      "fixture",
		"files":         *files,
		"total_mib":     float64(totalBytes) / (1 << 20),
		"build_ms":      built.Milliseconds(),
		"concurrency":   *conc,
		"requests_each": *reqs,
	}}

	// Correctness check: the bytes served must be the bytes committed.
	{
		pv, err := newPool(repo, 1)
		if err != nil {
			panic(err)
		}
		o, err := pv.get(commit + ":dir-00/file-000.html")
		ok := err == nil && o != nil && string(o.data) == fileContent(0)
		n := 0
		if o != nil {
			n = len(o.data)
		}
		results = append(results, map[string]any{
			"scenario":    "verify-tree-read",
			"bytes_match": ok,
			"bytes":       n,
			"err":         errString(err),
		})
	}

	// 1: one cat-file process, no cache
	{
		p1, err := newPool(repo, 1)
		if err != nil {
			panic(err)
		}
		s := drive(&siteServer{p: p1, commit: commit}, paths, *conc, *reqs)
		s.name = "tree-nocache-1proc"
		results = append(results, s.report())
	}

	// 2: four cat-file processes, no cache
	{
		p4, err := newPool(repo, 4)
		if err != nil {
			panic(err)
		}
		s := drive(&siteServer{p: p4, commit: commit}, paths, *conc, *reqs)
		s.name = "tree-nocache-4proc"
		results = append(results, s.report())
	}

	// 3: warm cache (first pass populates, second pass measured)
	{
		p4, err := newPool(repo, 4)
		if err != nil {
			panic(err)
		}
		c := newCache()
		srv := &siteServer{p: p4, commit: commit, cache: c, useCache: true}
		_ = drive(srv, paths, 4, *files) // populate
		s := drive(srv, paths, *conc, *reqs)
		s.name = "tree-warmcache-4proc"
		rep := s.report()
		rep["cache_bytes"] = c.n
		rep["cache_entries"] = len(c.m)
		rep["cache_mib"] = float64(c.n) / (1 << 20)
		results = append(results, rep)
	}

	// 4: filesystem baseline
	{
		exported := filepath.Join(root, "export")
		if _, err := runCmd("", nil, "sh", "-c", fmt.Sprintf(
			"mkdir -p %s && git --git-dir=%s archive %s | tar -x -C %s",
			exported, repo, commit, exported)); err != nil {
			panic(err)
		}
		fs := http.StripPrefix("/files/", http.FileServer(http.Dir(exported)))
		s := drive(fs, paths, *conc, *reqs)
		s.name = "filesystem-baseline"
		results = append(results, s.report())
	}

	out, _ := json.MarshalIndent(results, "", "  ")
	fmt.Println(string(out))
	os.WriteFile(filepath.Join(root, "results.json"), out, 0o644)
}

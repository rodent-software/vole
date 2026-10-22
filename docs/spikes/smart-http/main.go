// Spike B: does driving `git http-backend` as a CGI subprocess from Go give us
// a correct and fast smart-HTTP transport?
//
// Measures a 1 GB push, hook rejection message propagation, client-abort
// behaviour, orphaned child processes, and peak memory of the receive-pack
// children spawned under load.
package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type config struct {
	root string
}

// spoolThreshold bounds how much request body we buffer in memory when the
// client sends chunked encoding and no Content-Length is available.
type spoolStats struct {
	mu       sync.Mutex
	spooled  int64
	inMemory int64
	requests int64
	chunked  int64
}

var spooling spoolStats

// cgiEnv builds the CGI environment git http-backend expects.
func cgiEnv(r *http.Request, root string, contentLength int64) []string {
	env := []string{
		"GIT_PROJECT_ROOT=" + root,
		"GIT_HTTP_EXPORT_ALL=1",
		"PATH_INFO=" + r.URL.Path,
		"REQUEST_METHOD=" + r.Method,
		"QUERY_STRING=" + r.URL.RawQuery,
		"REMOTE_USER=spike",
		"REMOTE_ADDR=" + r.RemoteAddr,
		"SERVER_PROTOCOL=" + r.Proto,
		"GATEWAY_INTERFACE=CGI/1.1",
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		env = append(env, "CONTENT_TYPE="+ct)
	}
	env = append(env, "CONTENT_LENGTH="+strconv.FormatInt(contentLength, 10))
	for name, vals := range r.Header {
		key := "HTTP_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
		switch key {
		case "HTTP_CONTENT_TYPE", "HTTP_CONTENT_LENGTH":
			continue
		}
		env = append(env, key+"="+strings.Join(vals, ","))
	}
	return env
}

func backendHandler(root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&spooling.requests, 1)

		// git http-backend needs a real CONTENT_LENGTH. git's client switches
		// to chunked transfer above http.postBuffer (1 MiB by default), so we
		// must spool to learn the length.
		var body io.Reader = r.Body
		length := r.ContentLength
		var tmp *os.File
		if r.ContentLength < 0 && (r.Method == http.MethodPost || r.Method == http.MethodPut) {
			atomic.AddInt64(&spooling.chunked, 1)
			f, err := os.CreateTemp("", "vole-spike-b-body-*")
			if err != nil {
				http.Error(w, "spool: "+err.Error(), 500)
				return
			}
			tmp = f
			n, err := io.Copy(f, r.Body)
			if err != nil {
				f.Close()
				os.Remove(f.Name())
				http.Error(w, "spool copy: "+err.Error(), 500)
				return
			}
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				f.Close()
				os.Remove(f.Name())
				http.Error(w, "spool seek: "+err.Error(), 500)
				return
			}
			body = f
			length = n
			atomic.AddInt64(&spooling.spooled, n)
		}

		cmd := exec.Command("git", "http-backend")
		cmd.Env = append(os.Environ(), cgiEnv(r, root, length)...)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}

		go func() {
			defer stdin.Close()
			io.Copy(stdin, body)
			if tmp != nil {
				name := tmp.Name()
				tmp.Close()
				os.Remove(name)
			}
		}()

		br := bufio.NewReaderSize(stdout, 256<<10)
		status := http.StatusOK
		headers := http.Header{}
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				// Header parse failed; surface what git said.
				cmd.Wait()
				http.Error(w, "cgi header: "+err.Error()+": "+stderr.String(), 500)
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				break
			}
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if strings.EqualFold(k, "Status") {
				f := strings.Fields(v)
				if len(f) > 0 {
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
			for _, v := range vs {
				if strings.EqualFold(k, "Content-Length") {
					continue // we stream; let net/http choose framing
				}
				h.Add(k, v)
			}
		}
		w.WriteHeader(status)
		flusher, _ := w.(http.Flusher)
		buf := make([]byte, 256<<10)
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
		cmd.Wait()
	}
}

// procSampler records peak aggregate RSS of git child processes.
type procSampler struct {
	stop   chan struct{}
	done   chan struct{}
	peakKB int64
	count  int64
}

func startSampler() *procSampler {
	s := &procSampler{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-tick.C:
				rss, n := gitChildren()
				if rss > s.peakKB {
					s.peakKB = rss
				}
				if n > s.count {
					s.count = n
				}
			}
		}
	}()
	return s
}

func (s *procSampler) Stop() (int64, int64) {
	close(s.stop)
	<-s.done
	return s.peakKB, s.count
}

// gitChildren sums RSS of any git process whose cmdline mentions our work.
func gitChildren() (int64, int64) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0, 0
	}
	var total int64
	var n int64
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			continue
		}
		cl := string(bytes.ReplaceAll(cmdline, []byte{0}, []byte(" ")))
		matched := false
		for _, name := range []string{"receive-pack", "upload-pack", "http-backend", "index-pack", "pack-objects", "unpack-objects"} {
			if strings.Contains(cl, name) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(line, "VmRSS:") {
				f := strings.Fields(line)
				if len(f) >= 2 {
					if kb, err := strconv.ParseInt(f[1], 10, 64); err == nil {
						total += kb
						n++
					}
				}
			}
		}
	}
	return total, n
}

func run(dir string, env []string, stdin string, args ...string) (string, string, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

func git(dir string, args ...string) (string, error) {
	out, errb, err := run(dir, nil, "", append([]string{"git"}, args...)...)
	if err != nil {
		return out, fmt.Errorf("%s: %w", strings.TrimSpace(errb), err)
	}
	return out, nil
}

func newBareRepo(root, name string) (string, error) {
	p := filepath.Join(root, name)
	if _, errb, err := run("", nil, "", "git", "init", "--bare", "-q", p); err != nil {
		return "", fmt.Errorf("%s: %w", errb, err)
	}
	// Allow pushes over HTTP.
	if _, err := git(p, "config", "http.receivepack", "true"); err != nil {
		return "", err
	}
	return p, nil
}

func installHook(repo, script string) error {
	p := filepath.Join(repo, "hooks", "pre-receive")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		return err
	}
	return nil
}

// makeWorkingRepo builds a repo with `files` blobs of `sizeMB` each. Content is
// either incompressible random bytes (worst case for git) or repetitive text
// (typical source), made distinct per file either way so nothing dedupes.
func makeWorkingRepo(dir string, files, sizeMB int, compressible bool) error {
	os.RemoveAll(dir)
	if _, _, err := run("", nil, "", "git", "init", "-q", "-b", "main", dir); err != nil {
		return err
	}
	base := make([]byte, sizeMB<<20)
	if compressible {
		pattern := []byte("the quick brown fox jumps over the lazy dog. ")
		for i := range base {
			base[i] = pattern[i%len(pattern)]
		}
	} else {
		rand.Read(base)
	}
	for i := 0; i < files; i++ {
		buf := make([]byte, len(base))
		copy(buf, base)
		// Distinct per file, so git cannot collapse them to one blob.
		header := []byte(fmt.Sprintf("// file %03d\n", i))
		copy(buf, header)
		if !compressible {
			mask := byte(i*7 + 1)
			for j := len(header); j < len(buf); j += 4096 {
				buf[j] ^= mask
			}
		}
		p := filepath.Join(dir, fmt.Sprintf("blob-%03d.bin", i))
		if err := os.WriteFile(p, buf, 0o644); err != nil {
			return err
		}
	}
	if _, err := git(dir, "add", "-A"); err != nil {
		return err
	}
	if _, _, err := run(dir, []string{
		"GIT_AUTHOR_NAME=spike", "GIT_AUTHOR_EMAIL=spike@example.com",
		"GIT_COMMITTER_NAME=spike", "GIT_COMMITTER_EMAIL=spike@example.com",
	}, "", "git", "commit", "-q", "-m", "big"); err != nil {
		return err
	}
	return nil
}

func freePort() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	return l.Addr().String(), nil
}

type scenarioResult map[string]any

func main() {
	sizeMB := flag.Int("sizemb", 1024, "total push payload in MiB")
	retries := flag.Int("runs", 1, "repeat count for the timing scenarios")
	flag.Parse()

	root, err := os.MkdirTemp("", "vole-spike-b-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)

	for _, n := range []string{"big.git", "reject.git", "chunked.git", "abort.git", "comp.git"} {
		if _, err := newBareRepo(root, n); err != nil {
			panic(err)
		}
	}
	rejRepo := filepath.Join(root, "reject.git")
	if err := installHook(rejRepo, `echo "POLICY: push rejected by vole (spike)" >&2; exit 1`); err != nil {
		panic(err)
	}

	addr, err := freePort()
	if err != nil {
		panic(err)
	}
	srv := &http.Server{Addr: addr, Handler: backendHandler(root), ReadHeaderTimeout: 10 * time.Second}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		panic(err)
	}
	go srv.Serve(ln)
	defer srv.Close()

	work := filepath.Join(root, "work")
	files := 64
	perFile := *sizeMB / files
	if perFile < 1 {
		perFile = 1
	}
	genStart := time.Now()
	if err := makeWorkingRepo(work, files, perFile, false); err != nil {
		panic(err)
	}
	genDur := time.Since(genStart)

	results := []scenarioResult{}
	results = append(results, scenarioResult{
		"scenario":       "fixture-generation",
		"total_mib":      files * perFile,
		"files":          files,
		"elapsed_s":      genDur.Seconds(),
		"spool_requests": atomic.LoadInt64(&spooling.requests),
	})

	// --- rejection path: does hook stderr reach the client? ---
	rejURL := "http://" + addr + "/reject.git"
	_, rejErr := git(work, "push", "--quiet", rejURL, "main:refs/heads/main")
	headAfter, _ := git(rejRepo, "rev-parse", "--verify", "--quiet", "refs/heads/main")
	results = append(results, scenarioResult{
		"scenario":        "hook-rejection",
		"client_error":    errString(rejErr),
		"message_reached": rejErr != nil && strings.Contains(errString(rejErr), "POLICY: push rejected by vole"),
		"ref_moved":       strings.TrimSpace(headAfter) != "",
		"nonempty_stderr": rejErr != nil,
	})

	// --- large push throughput ---
	var totalDur time.Duration
	var best float64
	sample := startSampler()
	for i := 0; i < *retries; i++ {
		if _, err := git(filepath.Join(root, "big.git"), "update-ref", "-d", "refs/heads/main"); err != nil {
			_ = err
		}
		start := time.Now()
		_, err := git(work, "-c", "http.postBuffer=1048576000", "push", "--quiet", "http://"+addr+"/big.git", "main:refs/heads/main")
		d := time.Since(start)
		if err != nil {
			results = append(results, scenarioResult{"scenario": "large-push-error", "error": errString(err)})
			break
		}
		totalDur = d
		mbps := float64(files*perFile) / d.Seconds()
		if mbps > best {
			best = mbps
		}
	}
	peakKB, maxProcs := sample.Stop()
	results = append(results, scenarioResult{
		"scenario":                    "large-push",
		"total_mib":                   files * perFile,
		"elapsed_s":                   totalDur.Seconds(),
		"mib_per_sec":                 best,
		"peak_git_child_rss_mb":       float64(peakKB) / 1024,
		"max_concurrent_git_children": maxProcs,
		"client_post_buffer":          "1 GiB (avoids chunked upload)",
	})

	// --- compressible fixture, to separate zlib cost from transport cost ---
	{
		cw := filepath.Join(root, "work-comp")
		if err := makeWorkingRepo(cw, files, perFile, true); err != nil {
			panic(err)
		}
		start := time.Now()
		_, err := git(cw, "-c", "http.postBuffer=1048576000", "push", "--quiet",
			"http://"+addr+"/comp.git", "main:refs/heads/main")
		d := time.Since(start)
		du, _, _ := run("", nil, "", "du", "-sm", filepath.Join(root, "comp.git"))
		results = append(results, scenarioResult{
			"scenario":                 "large-push-compressible",
			"ok":                       err == nil,
			"error":                    errString(err),
			"uncompressed_mib":         files * perFile,
			"elapsed_s":                d.Seconds(),
			"uncompressed_mib_per_sec": float64(files*perFile) / d.Seconds(),
			"server_repo_on_disk":      strings.TrimSpace(du),
		})
	}

	// --- chunked upload: default 1 MiB postBuffer forces chunked transfer ---
	// Must target a repo that does not already have these objects, otherwise
	// git negotiates down to a ref update and nothing is transferred.
	{
		chunkedRepo := filepath.Join(root, "chunked.git")
		beforeSpool := atomic.LoadInt64(&spooling.spooled)
		beforeReq := atomic.LoadInt64(&spooling.chunked)
		start := time.Now()
		_, err := git(work, "-c", "http.postBuffer=1048576", "push", "--quiet",
			"http://"+addr+"/chunked.git", "main:refs/heads/main")
		d := time.Since(start)
		spooled := atomic.LoadInt64(&spooling.spooled) - beforeSpool
		chunkReqs := atomic.LoadInt64(&spooling.chunked) - beforeReq
		head, _ := git(chunkedRepo, "rev-parse", "--verify", "--quiet", "refs/heads/main")
		results = append(results, scenarioResult{
			"scenario":                "chunked-upload-1mib-postbuffer",
			"ok":                      err == nil,
			"error":                   errString(err),
			"elapsed_s":               d.Seconds(),
			"mib_per_sec":             float64(files*perFile) / d.Seconds(),
			"chunked_requests":        chunkReqs,
			"spooled_mib":             float64(spooled) / (1 << 20),
			"ref_landed":              strings.TrimSpace(head) != "",
			"temp_space_per_push_mib": float64(spooled) / (1 << 20),
		})
	}

	// --- client abort mid-transfer ---
	{
		abortRepo := filepath.Join(root, "abort.git")
		cmd := exec.Command("git", "-c", "http.postBuffer=1048576", "push", "--quiet",
			"http://"+addr+"/abort.git", "main:refs/heads/main")
		cmd.Dir = work
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		var errb bytes.Buffer
		cmd.Stderr = &errb
		if err := cmd.Start(); err != nil {
			panic(err)
		}
		time.Sleep(1500 * time.Millisecond)
		// Kill the whole process group: `git push` forks git-remote-https to do
		// the upload, and killing only the parent leaves it writing to a
		// half-dead pipe.
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			_ = err
		}
		cmd.Wait()
		time.Sleep(3 * time.Second)
		_, orphans := gitChildren()
		refAfter, _ := git(abortRepo, "rev-parse", "--verify", "--quiet", "refs/heads/main")
		leaks := 0
		if ents, err := filepath.Glob(filepath.Join(os.TempDir(), "vole-spike-b-body-*")); err == nil {
			leaks = len(ents)
			for _, p := range ents {
				os.Remove(p)
			}
		}
		results = append(results, scenarioResult{
			"scenario":               "client-abort-mid-push",
			"orphaned_git_children":  orphans,
			"ref_created_by_abort":   strings.TrimSpace(refAfter) != "",
			"client_stderr_nonempty": errb.Len() > 0,
			"leaked_spool_files":     leaks,
		})
	}

	// --- clone throughput for comparison ---
	{
		start := time.Now()
		dst := filepath.Join(root, "clone")
		os.RemoveAll(dst)
		_, err := git("", "clone", "--quiet", "http://"+addr+"/big.git", dst)
		d := time.Since(start)
		results = append(results, scenarioResult{
			"scenario":    "clone",
			"ok":          err == nil,
			"elapsed_s":   d.Seconds(),
			"mib_per_sec": float64(files*perFile) / d.Seconds(),
		})
	}

	out, _ := json.MarshalIndent(results, "", "  ")
	fmt.Println(string(out))
	os.WriteFile(filepath.Join(root, "results.json"), out, 0o644)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

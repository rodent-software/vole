//go:build load

package server_test

// A load harness for a real, running instance.
//
// It is behind the `load` build tag so `go test ./...` and the verify workflow
// never run it. Everything else follows the integration fixture: a server on a
// loopback port with a temporary data directory, so the numbers describe the
// same code an operator runs, not a mock.
//
// One scenario is enough to prove the harness end to end: an anonymous clone
// over HTTP. The other routes in #100 add their own step functions; the seeding,
// sampling, reporting and configuration here are what they share.
//
// Run it:
//
//	VOLE_LOAD_SCENARIO=clone VOLE_LOAD_CONCURRENCY=8 VOLE_LOAD_DURATION=30s \
//	  go test -tags load -run '^TestLoad$' -v ./server
//
// The knobs are environment variables rather than flags so the documented
// command has no `-args` in it. See docs/load-testing.md.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/metadata"
)

func TestLoad(t *testing.T) {
	scenario := envString("VOLE_LOAD_SCENARIO", "clone")
	concurrency := envInt("VOLE_LOAD_CONCURRENCY", 4)
	duration := envDuration("VOLE_LOAD_DURATION", 10*time.Second)
	if concurrency < 1 {
		t.Fatalf("VOLE_LOAD_CONCURRENCY=%d, want at least 1", concurrency)
	}
	if duration <= 0 {
		t.Fatalf("VOLE_LOAD_DURATION=%s, want a positive duration", duration)
	}

	f := newFixture(t)
	seedLoadRepo(t, f)
	// One read per repository builds its index before the run, so the first
	// reader does not pay for the whole metadata branch inside the measurement.
	f.get("/r/" + f.repo)

	switch scenario {
	case "clone":
		runCloneScenario(t, f, duration, concurrency)
	default:
		t.Fatalf("unknown VOLE_LOAD_SCENARIO %q (have: clone)", scenario)
	}
}

// seedLoadRepo gives the instance a repository with the shape a real one has:
// history, files at a few sizes, an issue and a change request with comments and
// an approval, and a release artifact.
func seedLoadRepo(t *testing.T, f *fixture) {
	t.Helper()
	f.publish(f.repo)

	files := map[string]string{
		"README.md": "# load test\n\nA repository with enough shape to measure.\n",
		"small.txt": strings.Repeat("small line\n", 100),
		"medium.js": strings.Repeat("export const value = 42;\n", 5000),
		"large.bin": strings.Repeat("x", 1<<20),
	}
	work := workRepo(t, files)
	for i := 0; i < 300; i++ {
		appendLine(t, filepath.Join(work, "service.go"), fmt.Sprintf("// revision %d\n", i))
		runGit(t, work, "add", "-A")
		runGit(t, work, "commit", "-qm", fmt.Sprintf("revision %d", i))
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/feature"); err != nil {
		t.Fatalf("push feature: %s", errs)
	}

	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	g := m.Git()
	now := time.Now().UTC()

	iss, err := metadata.NewIssue("Load test issue",
		strings.Repeat("A body with enough text to index. ", 40), "keenan",
		[]string{"p2", "testing"}, []string{"keenan"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss, "keenan"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		comment, err := metadata.NewIssueComment(fmt.Sprintf("Comment %d on the issue.\n", i), "keenan", now.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.AddIssueComment(g, iss.ID, comment, "keenan"); err != nil {
			t.Fatal(err)
		}
	}

	head, err := g.RevParse("refs/heads/feature")
	if err != nil || head == "" {
		t.Fatalf("resolve feature: %q, %v", head, err)
	}
	req, err := metadata.NewRequest("Load test change",
		strings.Repeat("Why this change. ", 40), "keenan", "main", head, now)
	if err != nil {
		t.Fatal(err)
	}
	req.Closes = []string{iss.ID}
	if err := metadata.CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		comment, err := metadata.NewRequestComment(fmt.Sprintf("Review note %d.\n", i), "keenan", now.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.AddRequestComment(g, req.ID, comment, "keenan"); err != nil {
			t.Fatal(err)
		}
	}
	// A second account approves: an author cannot approve their own change, and
	// the seeded record should look like one that can actually land.
	f.addWriter(t)
	approver := f.writerID
	if _, err := metadata.ApproveRequest(g, req.ID, approver, "main", head, now, approver); err != nil {
		t.Fatal(err)
	}

	// A release with one artifact in the LFS store, so the routes that download
	// one have something real to serve.
	artifact := []byte(strings.Repeat("artifact bytes\n", 100))
	oid, err := f.srv.LFS.PutBytes(f.repo, artifact)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.WriteAnnotatedTag("v1", head, "Load test release\n", "keenan", false); err != nil {
		t.Fatal(err)
	}
	if _, err := git.CommitFiles(g, metadata.Ref, func(files map[string][]byte) error {
		files[metadata.ReleasePath("v1", "load-artifact.txt")] =
			lfs.Pointer{OID: oid, Size: int64(len(artifact))}.Encode()
		return nil
	}, "release: v1", "keenan"); err != nil {
		t.Fatal(err)
	}
}

// runCloneScenario drives anonymous shallow clones over the HTTP transport. Each
// iteration probes `info/refs` first, so a refusal is reported as the status it
// was refused with, then clones the repository.
func runCloneScenario(t *testing.T, f *fixture, duration time.Duration, concurrency int) {
	t.Helper()
	base := f.httpURL(f.repo)
	infoRefs := base + "/info/refs?service=git-upload-pack"
	client := &http.Client{Timeout: 60 * time.Second}
	root := t.TempDir()

	results := newLoadResults()
	peaks := startSampler()
	deadline := time.Now().Add(duration)

	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			dir := filepath.Join(root, strconv.Itoa(worker))
			for time.Now().Before(deadline) {
				start := time.Now()
				status, err := probe(client, infoRefs)
				if err == nil {
					err = cloneShallow(base, dir)
				}
				results.record(time.Since(start), status, err)
			}
		}(i)
	}
	wg.Wait()
	sampled := peaks.stop()
	reportLoad(t, "clone", duration, concurrency, results, sampled)
}

// probe records the status of one HTTP request. It is the part of a clone that a
// server can refuse, so a load run reports it separately from the git process's
// exit status.
func probe(client *http.Client, url string) (string, error) {
	resp, err := client.Get(url)
	if err != nil {
		return "error", err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return strconv.Itoa(resp.StatusCode), nil
}

func cloneShallow(url, dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	cmd := exec.Command("git", "clone", "--quiet", "--depth", "1", url, dir)
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("clone: %v: %s", err, firstLine(string(out)))
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

// loadResults collects one latency sample per request and classifies the
// outcomes by HTTP status and by failure reason.
type loadResults struct {
	mu       sync.Mutex
	requests int
	latency  []time.Duration
	statuses map[string]int
	errors   map[string]int
}

func newLoadResults() *loadResults {
	return &loadResults{statuses: map[string]int{}, errors: map[string]int{}}
}

func (r *loadResults) record(latency time.Duration, status string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests++
	r.latency = append(r.latency, latency)
	r.statuses[status]++
	if err != nil {
		r.errors[firstLine(err.Error())]++
	}
}

func (r *loadResults) summary() (requests int, statuses, errors map[string]int, p50, p90, p99 time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	requests = r.requests
	statuses = map[string]int{}
	for k, v := range r.statuses {
		statuses[k] = v
	}
	errors = map[string]int{}
	for k, v := range r.errors {
		errors[k] = v
	}
	sorted := append([]time.Duration(nil), r.latency...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	p50 = percentile(sorted, 0.50)
	p90 = percentile(sorted, 0.90)
	p99 = percentile(sorted, 0.99)
	return requests, statuses, errors, p50, p90, p99
}

func percentile(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	i := int(p * float64(len(sorted)-1))
	if i >= len(sorted) {
		i = len(sorted) - 1
	}
	return sorted[i]
}

// processPeak is the largest sample of what the process held during the run.
type processPeak struct {
	RSSBytes    int64
	FDs         int
	Goroutines  int
	GitChildren int
}

type sampler struct {
	stopCh chan struct{}
	doneCh chan struct{}
	mu     sync.Mutex
	peak   processPeak
}

func startSampler() *sampler {
	s := &sampler{stopCh: make(chan struct{}), doneCh: make(chan struct{})}
	go func() {
		defer close(s.doneCh)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			s.sample()
			select {
			case <-s.stopCh:
				return
			case <-ticker.C:
			}
		}
	}()
	return s
}

func (s *sampler) sample() {
	cur := processPeak{Goroutines: runtime.NumGoroutine()}
	cur.RSSBytes = procRSS()
	cur.FDs = countDir("/proc/self/fd")
	cur.GitChildren = gitChildren()
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur.RSSBytes > s.peak.RSSBytes {
		s.peak.RSSBytes = cur.RSSBytes
	}
	if cur.FDs > s.peak.FDs {
		s.peak.FDs = cur.FDs
	}
	if cur.Goroutines > s.peak.Goroutines {
		s.peak.Goroutines = cur.Goroutines
	}
	if cur.GitChildren > s.peak.GitChildren {
		s.peak.GitChildren = cur.GitChildren
	}
}

func (s *sampler) stop() processPeak {
	close(s.stopCh)
	<-s.doneCh
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peak
}

// procRSS reads VmRSS from /proc/self/status. A kernel without procfs (or an
// operating system without /proc) reports zero rather than failing the run.
func procRSS() int64 {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return 0
		}
		return kb * 1024
	}
	return 0
}

func countDir(dir string) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	return len(entries)
}

// gitChildren counts the git processes the server has running: http-backend and
// the pack services it starts. The clone processes the harness itself starts are
// children of this process too, so they are excluded by name rather than counted
// as server load.
func gitChildren() int {
	self := os.Getpid()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		stat, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat"))
		if err != nil {
			continue
		}
		// pid (comm) state ppid ...
		s := string(stat)
		close := strings.LastIndexByte(s, ')')
		if close < 0 {
			continue
		}
		fields := strings.Fields(s[close+1:])
		if len(fields) < 2 {
			continue
		}
		ppid, _ := strconv.Atoi(fields[1])
		if ppid != self {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		cmd := strings.ReplaceAll(string(cmdline), "\x00", " ")
		if strings.Contains(cmd, "http-backend") || strings.Contains(cmd, "upload-pack") ||
			strings.Contains(cmd, "receive-pack") {
			n++
		}
	}
	return n
}

func reportLoad(t *testing.T, scenario string, duration time.Duration, concurrency int, results *loadResults, peak processPeak) {
	t.Helper()
	requests, statuses, errors, p50, p90, p99 := results.summary()
	rate := float64(requests) / duration.Seconds()
	t.Logf("%s: concurrency=%d duration=%s", scenario, concurrency, duration)
	t.Logf("  requests    %d (%.1f/s)", requests, rate)
	for _, status := range sortedKeys(statuses) {
		t.Logf("  status %-5s %d", status, statuses[status])
	}
	for _, reason := range sortedKeys(errors) {
		t.Logf("  failure     %d  %s", errors[reason], reason)
	}
	t.Logf("  latency     p50=%s p90=%s p99=%s", roundDur(p50), roundDur(p90), roundDur(p99))
	t.Logf("  peak        rss=%s fds=%d goroutines=%d git-children=%d",
		roundBytes(peak.RSSBytes), peak.FDs, peak.Goroutines, peak.GitChildren)
}

func sortedKeys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func roundDur(d time.Duration) time.Duration { return d.Round(time.Millisecond) }

func roundBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	k := float64(n) / unit
	for _, suffix := range []string{"KiB", "MiB", "GiB"} {
		if k < unit {
			return fmt.Sprintf("%.1f %s", k, suffix)
		}
		k /= unit
	}
	return fmt.Sprintf("%.1f TiB", k)
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(line); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func envString(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

func envInt(name string, def int) int {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envDuration(name string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}

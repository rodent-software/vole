//go:build load

package server_test

// A load harness for a real, running instance.
//
// It is behind the `load` build tag so `go test ./...` and the verify workflow
// never run it. Everything else follows the integration fixture: a server on a
// loopback port with a temporary data directory, so the numbers describe the
// same code an operator runs, not a mock.
//
// Run every route:
//
//	VOLE_LOAD_SCENARIO=all VOLE_LOAD_CONCURRENCY=4 VOLE_LOAD_DURATION=5s \
//	  go test -tags load -run '^TestLoad$' -v ./server
//
// Or one route, e.g. clones past the per-client limit:
//
//	VOLE_LOAD_SCENARIO=clone VOLE_LOAD_CONCURRENCY=24 VOLE_LOAD_DURATION=10s \
//	  go test -tags load -run '^TestLoad$' -v ./server
//
// The knobs are environment variables rather than flags so the documented
// command has no `-args` in it. See DEVELOPMENT.md#load-test-the-server.

import (
	"bytes"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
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

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

const (
	loadPagesDomain = "pages.test"
	// loadBlobLimit is the configured max_blob_bytes, so a file at the limit is
	// something a push could actually deliver.
	loadBlobLimit = 8 << 20
	// loadLargeCommits and loadLargeBlob make the second repository large enough
	// that a clone of it is a different measurement from a clone of the fixture.
	loadLargeCommits = 3000
	loadLargeBlob    = 16 << 20
)

// loadSeed is what the scenarios need to name a route.
type loadSeed struct {
	repo      string
	smallRepo string
	largeRepo string
	issueID   string
	changeID  string
}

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

	f := newFixtureWith(t, func(c *config.Config) {
		c.PagesDomain = loadPagesDomain
		c.PagesRef = "pages"
		c.MaxBlobBytes = loadBlobLimit
		// The clone scenario gives every worker its own forwarded address, so the
		// global git_http_max_concurrent is the limit that refuses, not the
		// per-client one. The fixture is loopback, so trusting the header is safe.
		c.GitHTTPClientIPHeader = "X-Forwarded-For"
	})
	seed := seedLoadRepo(t, f)

	// One read per repository builds its index before the run, so the first
	// reader does not pay for the whole metadata branch inside the measurement.
	f.get("/" + f.repo)
	f.get("/" + seed.largeRepo)
	scenarios := loadScenarios(t, f, seed)

	if scenario == "all" {
		for _, sc := range scenarios {
			runScenario(t, f, sc, duration, concurrency)
			t.Logf("")
		}
		return
	}
	for _, sc := range scenarios {
		if sc.name == scenario {
			runScenario(t, f, sc, duration, concurrency)
			return
		}
	}
	var names []string
	for _, sc := range scenarios {
		names = append(names, sc.name)
	}
	t.Fatalf("unknown VOLE_LOAD_SCENARIO %q (have: all, %s)", scenario, strings.Join(names, ", "))
}

type scenario struct {
	name string
	step loadStep
}

// loadStep is one request. The worker number exists so a step that needs a
// workspace (a clone target) gets its own instead of racing its peers.
type loadStep func(client *http.Client, worker int) (status string, err error)

func runScenario(t *testing.T, f *fixture, sc scenario, duration time.Duration, concurrency int) {
	t.Helper()
	client := &http.Client{Timeout: 120 * time.Second}
	results := newLoadResults()
	peaks := startSampler()
	deadline := time.Now().Add(duration)

	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for time.Now().Before(deadline) {
				start := time.Now()
				status, err := sc.step(client, worker)
				results.record(time.Since(start), status, err)
			}
		}(i)
	}
	wg.Wait()
	reportLoad(t, sc.name, duration, concurrency, results, peaks.stop())
}

// loadScenarios names every route #100 asks about. Each is one step a worker
// repeats until the deadline.
func loadScenarios(t *testing.T, f *fixture, seed loadSeed) []scenario {
	t.Helper()
	cloneDir := t.TempDir()
	repo := f.http.URL + "/" + seed.repo
	siteURL := f.http.URL + "/"
	cloneURL := f.httpURL(seed.smallRepo)
	largeCloneURL := f.httpURL(seed.largeRepo)

	return []scenario{
		{name: "clone", step: cloneStep(cloneURL, cloneDir)},
		{name: "clone-large", step: cloneStep(largeCloneURL, cloneDir)},
		{name: "blob-small", step: getStep(repo + "/blob/main/small.txt")},
		{name: "blob-limit", step: getStep(repo + "/blob/main/limit.bin")},
		{name: "raw-small", step: getStep(repo + "/raw/main/small.txt")},
		{name: "raw-limit", step: getStep(repo + "/raw/main/limit.bin")},
		{name: "raw-range", step: getStepWith(repo+"/raw/main/limit.bin", map[string]string{"Range": "bytes=0-65535"})},
		{name: "overview", step: getStep(repo)},
		{name: "tree", step: getStep(repo + "/tree/main")},
		{name: "commits", step: getStep(repo + "/commits/main")},
		{name: "compare", step: getStep(repo + "/compare/main...feature")},
		{name: "change", step: getStep(repo + "/changes/" + seed.changeID)},
		{name: "issue", step: getStep(repo + "/issues/" + seed.issueID)},
		{name: "activity", step: getStep(repo + "/activity")},
		{name: "instance-activity", step: getStep(f.http.URL + "/-/activity")},
		{name: "home", step: getStep(f.http.URL + "/")},
		{name: "search-code", step: getStep(repo + "/search?q=revision")},
		{name: "search-find", step: getStepWith(f.http.URL+"/-/search/palette?q=revision", map[string]string{"HX-Request": "true"})},
		{name: "artifact", step: getStep(repo + "/releases/v1/artifacts/load-artifact.txt")},
		{name: "artifact-range", step: getStepWith(repo+"/releases/v1/artifacts/load-artifact.txt", map[string]string{"Range": "bytes=0-1023"})},
		{name: "site", step: siteStep(siteURL, seed.repo+"."+loadPagesDomain)},
		{name: "comment", step: commentStep(t, f, f.writerID, repo+"/issues/"+seed.issueID)},
	}
}

// getStep is one anonymous GET, with the body drained so the server sees the
// whole response.
func getStep(url string) loadStep {
	return getStepWith(url, nil)
}

func getStepWith(url string, headers map[string]string) loadStep {
	return func(client *http.Client, worker int) (string, error) {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return "error", err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := client.Do(req)
		if err != nil {
			return "error", err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return strconv.Itoa(resp.StatusCode), nil
	}
}

// siteStep requests a hosted site page while still talking to the test listener,
// which is what a real request with a Host header does.
func siteStep(url, host string) loadStep {
	return func(client *http.Client, worker int) (string, error) {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return "error", err
		}
		req.Host = host
		resp, err := client.Do(req)
		if err != nil {
			return "error", err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return strconv.Itoa(resp.StatusCode), nil
	}
}

// commentStep is the only scenario that writes. Each request is one comment, and a
// comment is one commit on the metadata branch every write in the instance shares, so
// this is the scenario that measures what concurrency on that branch costs. The
// redirect after a successful post is not followed: the write is the measurement, and
// the page it lands on is the issue scenario.
func commentStep(t *testing.T, f *fixture, accountID, issuePath string) loadStep {
	t.Helper()
	sess, err := f.srv.Sessions.Create(accountID, nil, "load")
	if err != nil {
		t.Fatal(err)
	}
	cookie := "__Host-vole_session=" + sess.Token
	comment := &http.Client{
		Timeout:       120 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(client *http.Client, worker int) (string, error) {
		form := url.Values{"csrf": {sess.CSRF}, "body": {"load comment"}}
		req, err := http.NewRequest(http.MethodPost, issuePath+"/comments", strings.NewReader(form.Encode()))
		if err != nil {
			return "error", err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Cookie", cookie)
		resp, err := comment.Do(req)
		if err != nil {
			return "error", err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return strconv.Itoa(resp.StatusCode), nil
	}
}

// cloneStep probes `info/refs` and then clones. The probe is what a server can
// refuse (503 past the concurrency limit), so it is recorded as the step's
// status; the git process's own failure is recorded separately.
func cloneStep(repoURL, root string) loadStep {
	infoRefs := repoURL + "/info/refs?service=git-upload-pack"
	return func(client *http.Client, worker int) (string, error) {
		// A distinct forwarded address per worker keeps the per-client limit from
		// binding before the global one.
		forwarded := fmt.Sprintf("10.0.%d.%d", worker/250, worker%250+1)
		status, err := probe(client, infoRefs, forwarded)
		if err != nil {
			return status, err
		}
		if status != "200" {
			return status, nil
		}
		return status, cloneShallow(repoURL, filepath.Join(root, strconv.Itoa(worker)), forwarded)
	}
}

func probe(client *http.Client, url, forwarded string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "error", err
	}
	req.Header.Set("X-Forwarded-For", forwarded)
	resp, err := client.Do(req)
	if err != nil {
		return "error", err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return strconv.Itoa(resp.StatusCode), nil
}

func cloneShallow(url, dir, forwarded string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	cmd := exec.Command("git", "-c", "http.extraHeader=X-Forwarded-For: "+forwarded,
		"clone", "--quiet", "--depth", "1", url, dir)
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("clone: %v: %s", err, firstLine(string(out)))
	}
	return nil
}

// seedLoadRepo gives the instance the shape #100 measures: a small repository
// with history and files at both ends of max_blob_bytes, a data-only change with
// a large diff, a release artifact, a hosted site, and a second repository large
// enough that cloning it costs something.
func seedLoadRepo(t *testing.T, f *fixture) loadSeed {
	t.Helper()
	f.publish(f.repo)
	seed := loadSeed{repo: f.repo, smallRepo: "small", largeRepo: "large"}

	small := strings.Repeat("small line\n", 100)
	medium := strings.Repeat("export const value = 42;\n", 5000)
	big := make([]byte, loadBlobLimit)
	rand.New(rand.NewSource(42)).Read(big)
	files := map[string]string{
		"README.md": "# load test\n\nA repository with enough shape to measure.\n",
		"small.txt": small,
		"medium.js": medium,
		"limit.bin": string(big),
	}
	work := workRepo(t, files)
	for i := 0; i < 300; i++ {
		appendLine(t, filepath.Join(work, "service.go"), fmt.Sprintf("// revision %d\n", i))
		mustGit(t, work, "add", "-A")
		mustGit(t, work, "commit", "-qm", fmt.Sprintf("revision %d", i))
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/feature"); err != nil {
		t.Fatalf("push feature: %s", errs)
	}

	// A branch whose diff is large enough to be a different page from the small
	// one: 4000 changed lines, under the page's diff cap.
	mustGit(t, work, "checkout", "-q", "-b", "big-change")
	appendLine(t, filepath.Join(work, "diff.txt"), strings.Repeat("a changed line for the diff\n", 4000))
	mustGit(t, work, "add", "-A")
	mustGit(t, work, "commit", "-qm", "large diff")
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "big-change:refs/heads/big-change"); err != nil {
		t.Fatalf("push big-change: %s", errs)
	}
	mustGit(t, work, "checkout", "-q", "main")

	// A hosted site on the pages branch.
	pages := workRepo(t, map[string]string{
		"index.html":      "<!doctype html><h1>load test</h1><link rel=stylesheet href=style.css>\n",
		"style.css":       strings.Repeat("body { margin: 0 }\n", 100),
		"docs/index.html": "<p>docs</p>\n",
	})
	if _, errs, err := f.git(pages, "push", f.sshURL(f.repo), "main:refs/heads/pages"); err != nil {
		t.Fatalf("push pages: %s", errs)
	}

	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	g := m.Git()
	now := time.Now().UTC()
	head, err := g.RevParse("refs/heads/big-change")
	if err != nil || head == "" {
		t.Fatalf("resolve big-change: %q, %v", head, err)
	}

	iss, err := metadata.NewIssue("Load test issue",
		strings.Repeat("A body with enough text to index. ", 40), "keenan",
		[]string{"p2", "testing"}, []string{"keenan"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(g, iss, "keenan"); err != nil {
		t.Fatal(err)
	}
	seed.issueID = iss.ID
	for i := 0; i < 5; i++ {
		comment, err := metadata.NewIssueComment(fmt.Sprintf("Comment %d on the issue.\n", i), "keenan", now.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.AddIssueComment(g, iss.ID, comment, "keenan"); err != nil {
			t.Fatal(err)
		}
	}

	req, err := metadata.NewRequest("Load test change with a large diff",
		strings.Repeat("Why this change. ", 40), "keenan", "main", head, now)
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "big-change"
	req.Closes = []string{iss.ID}
	if err := metadata.CreateRequest(g, req, "keenan"); err != nil {
		t.Fatal(err)
	}
	seed.changeID = req.ID
	for i := 0; i < 5; i++ {
		comment, err := metadata.NewRequestComment(fmt.Sprintf("Review note %d.\n", i), "keenan", now.Add(time.Duration(i)*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if err := metadata.AddRequestComment(g, req.ID, comment, "keenan"); err != nil {
			t.Fatal(err)
		}
	}
	f.addWriter(t)
	if _, err := metadata.ApproveRequest(g, req.ID, f.writerID, "main", head, now, f.writerID); err != nil {
		t.Fatal(err)
	}

	// A release with one artifact in the LFS store, so the routes that download
	// one have something real to serve.
	artifact := []byte(strings.Repeat("artifact bytes\n", 10000))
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

	seedSmallRepo(t, f, seed.smallRepo)
	seedLargeRepo(t, f, seed.largeRepo)
	return seed
}

// seedSmallRepo is the other end of the clone measurement: a repository a clone
// finishes quickly, so the small and large numbers are different in the way the
// route's cost actually differs.
func seedSmallRepo(t *testing.T, f *fixture, name string) {
	t.Helper()
	m, err := f.srv.Repos.Create(name, repo.CreateOptions{Owner: f.ownerID, Description: "small load repository"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.Default = "read"
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	work := workRepo(t, map[string]string{
		"README.md": "# small\n",
		"main.go":   "package main\n\nfunc main() {}\n",
	})
	for i := 0; i < 50; i++ {
		appendLine(t, filepath.Join(work, "main.go"), fmt.Sprintf("// revision %d\n", i))
		mustGit(t, work, "add", "-A")
		mustGit(t, work, "commit", "-qm", fmt.Sprintf("revision %d", i))
	}
	if _, errs, err := f.git(work, "push", f.sshURL(name), "main:refs/heads/main"); err != nil {
		t.Fatalf("push small: %s", errs)
	}
	if err := f.srv.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
}

// seedLargeRepo writes a repository straight through fast-import: a few thousand
// commits and one incompressible blob, so its clone is a real transfer and the
// history walk is not trivial.
func seedLargeRepo(t *testing.T, f *fixture, name string) {
	t.Helper()
	m, err := f.srv.Repos.Create(name, repo.CreateOptions{Owner: f.ownerID, Description: "large load repository"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.Default = "read"
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	big := make([]byte, loadLargeBlob)
	rand.New(rand.NewSource(7)).Read(big)
	var stream bytes.Buffer
	fmt.Fprintf(&stream, "blob\nmark :1\ndata %d\n%s\n", len(big), big)
	readme := "large load repository\n"
	fmt.Fprintf(&stream, "blob\nmark :2\ndata %d\n%s\n", len(readme), readme)

	base := "package demo\n\n// revision 0\nfunc F() {}\n"
	fmt.Fprintf(&stream, "blob\nmark :3\ndata %d\n%s\n", len(base), base)
	fmt.Fprintf(&stream, "commit refs/heads/main\n")
	fmt.Fprintf(&stream, "committer Load <load@example.com> %d +0000\n", 1700000000)
	msg := "initial"
	fmt.Fprintf(&stream, "data %d\n%s\n", len(msg), msg)
	fmt.Fprintf(&stream, "M 100644 :1 big.bin\n")
	fmt.Fprintf(&stream, "M 100644 :2 README.md\n")
	fmt.Fprintf(&stream, "M 100644 :3 service.go\n")

	for i := 1; i < loadLargeCommits; i++ {
		content := fmt.Sprintf("package demo\n\n// revision %d\nfunc F() {}\n", i)
		mark := 10 + i
		fmt.Fprintf(&stream, "blob\nmark :%d\ndata %d\n%s\n", mark, len(content), content)
		fmt.Fprintf(&stream, "commit refs/heads/main\n")
		fmt.Fprintf(&stream, "committer Load <load@example.com> %d +0000\n", 1700000000+i)
		msg := fmt.Sprintf("revision %d", i)
		fmt.Fprintf(&stream, "data %d\n%s\n", len(msg), msg)
		fmt.Fprintf(&stream, "M 100644 :%d service.go\n", mark)
	}

	cmd := exec.Command("git", "fast-import", "--quiet")
	cmd.Dir = m.Dir
	cmd.Env = append(os.Environ(),
		"GIT_DIR="+m.Dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	cmd.Stdin = &stream
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fast-import large repo: %v: %s", err, firstLine(string(out)))
	}
	if err := f.srv.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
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

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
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

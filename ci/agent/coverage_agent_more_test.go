package agent

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/execute"
	"rodent.software/vole/ci/runs"
)

// TestAgentHelperProcess is re-executed as a child process by the command tests.
func TestAgentHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_AGENT_HELPER") != "1" {
		return
	}
	switch os.Getenv("AGENT_HELPER_MODE") {
	case "exit0":
		os.Exit(0)
	case "exit7":
		os.Exit(7)
	case "sleep":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(1)
}

func helperCommand(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestAgentHelperProcess$")
	cmd.Env = append(os.Environ(), "GO_WANT_AGENT_HELPER=1", "AGENT_HELPER_MODE="+mode)
	return cmd
}

type fakeSandbox struct {
	mode        string
	execScript  string
	copyErr     error
	stopJobSeen bool
	stopSeen    bool
	execs       int
}

func (s *fakeSandbox) Exec(ctx context.Context, script string) *exec.Cmd {
	s.execs++
	s.execScript = script
	return helperCommand(s.mode)
}
func (s *fakeSandbox) CopyOut(context.Context) error { return s.copyErr }
func (s *fakeSandbox) StopJob()                      { s.stopJobSeen = true }
func (s *fakeSandbox) Stop()                         { s.stopSeen = true }

func TestAgentSessionAndJobHelpers(t *testing.T) {
	s := &runnerSession{guests: []string{"linux/amd64"}, labels: []string{"fast"}, repos: []string{"demo"}, network: ci.NetworkBridge}
	line := s.describe("runner", 2)
	for _, want := range []string{"connected as runner", "taking linux/amd64 jobs", "asking for fast", "only in demo", "able to give a job the network", "running 2 jobs"} {
		if !strings.Contains(line, want) {
			t.Fatalf("describe = %q, missing %q", line, want)
		}
	}
	if got := (&runnerSession{}).describe("idle", 1); got != "connected as idle; waiting for work" {
		t.Fatalf("minimal describe = %q", got)
	}
	if err := checkRepoFilter(nil, runnerReply{Name: "who"}); err != nil {
		t.Fatalf("empty filter = %v", err)
	}
	if err := checkRepoFilter([]string{"demo"}, runnerReply{Name: "who", Repos: []string{"demo", "other"}}); err != nil {
		t.Fatalf("granted filter = %v", err)
	}
	if err := checkRepoFilter([]string{"other"}, runnerReply{Name: "who", Repos: []string{"demo"}}); err == nil || !strings.Contains(err.Error(), "allowed: demo") {
		t.Fatalf("bad filter = %v", err)
	}
	if err := checkRepoFilter([]string{"other"}, runnerReply{Name: "who"}); err == nil || !strings.Contains(err.Error(), "allowed: none") {
		t.Fatalf("empty grant filter = %v", err)
	}
	job := &runnerJob{ID: "run1", Attempt: 2}
	ev := stepEventFor(job, 1, runs.StatusRunning, runs.StepResult{Name: "build", Started: time.Unix(1, 0), LogOffset: 3})
	if ev.Attempt != 2 || ev.Number != 1 || ev.Status != runs.StatusRunning || ev.Name != "build" || ev.LogOffset != 3 {
		t.Fatalf("stepEventFor = %+v", ev)
	}
	setupEv := setupEventFor(job, runs.StatusSuccess, runs.StepResult{Name: runs.SetupStepName})
	if setupEv.Number != 0 || setupEv.Name != runs.SetupStepName {
		t.Fatalf("setupEventFor = %+v", setupEv)
	}
	job.Secrets = map[string]runnerSecret{"Z": {Version: 1, Value: "z"}, "A": {Version: 2, Value: "a"}}
	job.Credential = &runnerCredential{PrivateKey: "key"}
	if values := secretValues(job); len(values) != 3 || values[2] != "key" {
		t.Fatalf("secretValues = %v", values)
	}
	script, err := secretsScript(job.Secrets, ci.PlatformLinux)
	if err != nil || !strings.Contains(string(script), "A=") || !strings.Contains(string(script), "Z=") {
		t.Fatalf("secretsScript = %q, %v", script, err)
	}
	if _, err := secretsScript(job.Secrets, ci.PlatformWindows); err != nil {
		t.Fatalf("windows secretsScript = %v", err)
	}
	for name, tc := range map[string]struct {
		job *runnerJob
		ok  bool
	}{
		"annotated":   {&runnerJob{Tag: "v1", TagAnnotated: true}, true},
		"lightweight": {&runnerJob{Tag: "v1"}, false},
		"branch":      {&runnerJob{}, false},
	} {
		if err := checkReleaseJob(tc.job); (err == nil) != tc.ok {
			t.Errorf("checkReleaseJob %s = %v", name, err)
		}
	}
	box := &fakeSandbox{mode: "exit0"}
	stopSandbox(nil)
	stopSandbox(box)
	if !box.stopJobSeen || !box.stopSeen {
		t.Fatalf("stopSandbox did not stop both: %+v", box)
	}

	// Cache mounts and their release; an empty cache is the no-op path.
	sess := &runnerSession{}
	mounts, release := sess.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/main", Image: "alpine", ImageSHA: "sha"})
	if mounts != nil {
		t.Fatalf("empty cache mounts = %v", mounts)
	}
	release()
	cache := t.TempDir()
	sess = &runnerSession{cacheRoot: cache, cacheReuse: true}
	mounts, release = sess.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/main", Image: "alpine", ImageSHA: "sha"})
	if len(mounts) != 1 || mounts[0].Host == "" || mounts[0].Path != "/cache" {
		t.Fatalf("cache mounts = %+v", mounts)
	}
	if _, err := os.Stat(mounts[0].Host); err != nil {
		t.Fatalf("cache namespace missing: %v", err)
	}
	release()
	sess.cacheReuse = false
	mounts, release = sess.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/contrib/x/y", Image: "alpine", ImageSHA: "sha"})
	if len(mounts) != 1 {
		t.Fatalf("no-cache mounts = %+v", mounts)
	}
	release()
	// A cache root that is a file fails gracefully.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess.cacheRoot = file
	mounts, release = sess.cacheFor(&runnerJob{Repo: "demo", Ref: "refs/heads/main", Image: "alpine", ImageSHA: "sha"})
	if mounts != nil {
		t.Fatalf("bad cache root mounts = %+v", mounts)
	}
	release()

	// trimJobCache exits when its context is cancelled.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	trimJobCache(ctx, cache, 1)
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func (b *safeBuffer) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.b.Reset()
}

func TestRunCommandExitCancelAndTimeout(t *testing.T) {
	// Success and a non-zero exit.
	for _, tc := range []struct {
		mode string
		code int
	}{
		{"exit0", 0},
		{"exit7", 7},
	} {
		s := &runnerSession{}
		var out safeBuffer
		code, lost, canceled := s.runCommand(context.Background(), helperCommand(tc.mode), "run1", time.Hour, nil, &out)
		if code != tc.code || lost || canceled {
			t.Fatalf("runCommand(%s) = %d %v %v out=%q", tc.mode, code, lost, canceled, out.String())
		}
	}
	// A command that cannot start reports an error.
	var out safeBuffer
	s := &runnerSession{}
	if code, lost, canceled := s.runCommand(context.Background(), exec.Command(filepath.Join(t.TempDir(), "missing")), "run1", time.Hour, nil, &out); code != 1 || lost || canceled || !strings.Contains(out.String(), "cannot start") {
		t.Fatalf("missing command = %d %v %v %q", code, lost, canceled, out.String())
	}
	// A timeout calls onTimeout and kills the command.
	s = &runnerSession{}
	out.Reset()
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	stopped := false
	code, lost, canceled := s.runCommand(ctx, helperCommand("sleep"), "run1", time.Hour, func() { stopped = true }, &out)
	if code != 1 || lost || canceled || !stopped {
		t.Fatalf("timeout = %d %v %v stopped=%v", code, lost, canceled, stopped)
	}
	// A cancellation requested by a heartbeat kills the command and reports canceled.
	reqs := make(chan runnerRequest, 4)
	s = captureSession(t, reqs, runnerReply{Op: "heartbeat", OK: true, Cancel: "root"})
	out.Reset()
	code, lost, canceled = s.runCommand(context.Background(), helperCommand("sleep"), "run1", 3*time.Second, nil, &out)
	if code != 1 || lost || !canceled || !strings.Contains(out.String(), "canceled by root") {
		t.Fatalf("cancel = %d %v %v out=%q", code, lost, canceled, out.String())
	}
	// A lost heartbeat ends the command with lost=true.
	s = &runnerSession{in: nil}
	reqR, reqW := io.Pipe()
	repR, repW := io.Pipe()
	_ = reqR.Close()
	_ = reqW.Close()
	_ = repW.Close()
	t.Cleanup(func() { _ = repR.Close() })
	// Build a working session that answers the heartbeat with an error.
	s = captureSession(t, make(chan runnerRequest, 4), runnerReply{Op: "heartbeat", OK: false})
	out.Reset()
	cmd := helperCommand("sleep")
	code, lost, canceled = s.runCommand(context.Background(), cmd, "run1", 3*time.Second, nil, &out)
	if code != 1 || !lost || canceled {
		t.Fatalf("lost = %d %v %v out=%q", code, lost, canceled, out.String())
	}
	if cmd.ProcessState == nil {
		t.Fatal("a lost lease left the command running")
	}
	// Large disk reserve on a real directory triggers the disk guard.
	s = &runnerSession{diskRoot: t.TempDir(), diskReserve: 1 << 60}
	out.Reset()
	code, lost, canceled = s.runCommand(context.Background(), helperCommand("sleep"), "run1", time.Hour, nil, &out)
	if code != 1 || lost || canceled || !strings.Contains(out.String(), "below its") {
		t.Fatalf("disk guard = %d %v %v out=%q", code, lost, canceled, out.String())
	}
}

func TestExecStepAndStopSandbox(t *testing.T) {
	reqs := make(chan runnerRequest, 4)
	s := captureSession(t, reqs, runnerReply{Op: "heartbeat", OK: true})
	box := &fakeSandbox{mode: "exit0"}
	var out bytes.Buffer
	code, lost, canceled := s.execStep("run1", box, runnerStep{Run: "echo hi"}, 5*time.Second, time.Hour, &out)
	if code != 0 || lost || canceled || box.execScript != "echo hi" {
		t.Fatalf("execStep success = %d %v %v script=%q", code, lost, canceled, box.execScript)
	}
	reqs = make(chan runnerRequest, 4)
	s = captureSession(t, reqs, runnerReply{Op: "heartbeat", OK: true})
	box = &fakeSandbox{mode: "exit7"}
	out.Reset()
	code, lost, canceled = s.execStep("run1", box, runnerStep{Run: "fail"}, 5*time.Second, time.Hour, &out)
	if code != 7 || lost || canceled {
		t.Fatalf("execStep failure = %d %v %v", code, lost, canceled)
	}
	// A step timeout is reported as a failure with a line in the log.
	box = &fakeSandbox{mode: "sleep"}
	out.Reset()
	s = &runnerSession{}
	code, lost, canceled = s.execStep("run1", box, runnerStep{Run: "sleep"}, 80*time.Millisecond, time.Hour, &out)
	if code != 1 || lost || canceled || !strings.Contains(out.String(), "step timed out") {
		t.Fatalf("execStep timeout = %d %v %v out=%q", code, lost, canceled, out.String())
	}
}

func TestPublishFunctionsErrorPaths(t *testing.T) {
	work := t.TempDir()
	job := &runnerJob{ID: "01M6YY97B5V966TVRED4QA2643", Repo: "demo", Branch: "main", SHA: "abcdef0123456789", Tag: "v1.0.0", TagAnnotated: true}
	var log bytes.Buffer
	if got, err := publishArtifacts("ssh://git@example.invalid", work, job, &log); err != nil || got.All != nil || got.Release != nil {
		t.Fatalf("no artifacts = %+v %v", got, err)
	}
	job.Artifacts = []string{"missing/*"}
	if _, err := publishArtifacts("ssh://git@example.invalid", work, job, &log); err == nil {
		t.Fatal("missing artifact pattern accepted")
	}
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	job.Artifacts = []string{"a.txt"}
	job.ReleaseArtifacts = []string{"a.txt"}
	if _, err := publishArtifacts("not-a-url", work, job, &log); err == nil {
		t.Fatal("bad remote artifact upload accepted")
	}
	if _, err := publishCoverage("ssh://git@example.invalid", work, &runnerJob{}, &log); err != nil {
		t.Fatalf("no coverage = %v", err)
	}
	if _, err := publishCoverage("ssh://git@example.invalid", work, &runnerJob{CoveragePath: "coverage.out"}, &log); err == nil {
		t.Fatal("coverage without format accepted")
	}
	if _, err := publishCoverage("ssh://git@example.invalid", work, &runnerJob{CoveragePath: "missing.out", CoverageFormat: "go"}, &log); err == nil {
		t.Fatal("missing coverage file accepted")
	}
	if err := os.Mkdir(filepath.Join(work, "covdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := publishCoverage("ssh://git@example.invalid", work, &runnerJob{CoveragePath: "covdir", CoverageFormat: "go"}, &log); err == nil {
		t.Fatal("directory coverage accepted")
	}
	if err := os.WriteFile(filepath.Join(work, "empty.out"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := publishCoverage("ssh://git@example.invalid", work, &runnerJob{CoveragePath: "empty.out", CoverageFormat: "go"}, &log); err == nil {
		t.Fatal("empty coverage accepted")
	}
	if err := os.WriteFile(filepath.Join(work, "cov.out"), []byte("mode: set\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := publishCoverage("not-a-url", work, &runnerJob{CoveragePath: "cov.out", CoverageFormat: "go"}, &log); err == nil {
		t.Fatal("bad remote coverage upload accepted")
	}
	if err := publishSite("ssh://git@example.invalid", checkout{}, &runnerJob{}, &log); err != nil {
		t.Fatalf("no site = %v", err)
	}
	if err := publishSite("not-a-url", checkout{}, &runnerJob{Branch: "main", Pages: &runnerPages{Path: "site"}}, &log); err == nil {
		t.Fatal("bad remote site upload accepted")
	}
	if err := publishReleases("not-a-url", checkout{}, job, []runnerArtifact{{Name: "a.txt"}}, &log); err == nil {
		t.Fatal("bad remote release upload accepted")
	}
	// A checkout whose cache cannot be locked reports the lock failure.
	badCache := filepath.Join(work, "cache-file")
	if err := os.WriteFile(badCache, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := publishReleases("ssh://git@example.invalid", checkout{Cache: badCache}, job, []runnerArtifact{{Name: "a.txt"}}, &log); err == nil {
		t.Fatal("unlockable release cache accepted")
	}
}

var _ = errors.Is
var _ = execute.Nothing

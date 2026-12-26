package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/logs"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/id"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/internal/coverage"
)

type runsWebFixture struct {
	*webFixture
	runsStore *runs.Store
	logsStore *logs.Store
	lfsStore  *lfs.Store
}

func newRunsWebFixture(t *testing.T) *runsWebFixture {
	t.Helper()
	f := newWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	seedCommit(t, f, m)
	runsStore, err := runs.Open(filepath.Join(f.root, "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { runsStore.Close() })
	logsStore := logs.New(filepath.Join(f.root, "logs"))
	lfsStore := lfs.New(filepath.Join(f.root, "lfs"), 1<<20)
	f.web.Runs = runsStore
	f.web.Logs = logsStore
	f.web.LFS = lfsStore
	return &runsWebFixture{webFixture: f, runsStore: runsStore, logsStore: logsStore, lfsStore: lfsStore}
}

func fakeSHA(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])[:40]
}

type runSeedOptions struct {
	status       string
	withLog      bool
	withArtifact bool
	withCoverage bool
}

func (f *runsWebFixture) seedRun(t *testing.T, opts runSeedOptions) *runs.Run {
	t.Helper()
	now := time.Now().UTC()
	runID, err := id.New(now)
	if err != nil {
		t.Fatal(err)
	}
	r := runs.Run{
		ID: runID, Repo: "demo", Ref: "refs/heads/main", Branch: "main",
		SHA: fakeSHA(runID), Workflow: ".vole/workflows/verify.yaml",
		WorkflowSHA: "wf-sha", WorkflowName: "Verify", Job: "verify", JobName: "verify",
		StepsSHA: "steps-sha",
		Steps: []runs.Step{
			{Name: "build", Run: "echo build", Timeout: "1m0s"},
			{Name: "test", Run: "true", Timeout: "1m0s"},
		},
		Trigger: "push", TriggerAction: "pushed", Created: now,
	}
	if opts.withCoverage {
		r.CoveragePath = "coverage.out"
		r.CoverageFormat = coverage.FormatGo
	}
	if _, err := f.runsStore.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := f.runsStore.Lease(runs.LeaseRequest{Owner: "alice", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil || leased.ID != runID {
		t.Fatalf("lease seeded run = %+v, %v", leased, err)
	}
	if opts.status == "" {
		opts.status = runs.StatusSuccess
	}
	exit := 0
	failure := ""
	if opts.status == runs.StatusFailed {
		exit = 1
	}
	if opts.status == runs.StatusError {
		failure = runs.FailureSetup
	}
	logText := "setup output\nbuild output\ntest output\n"
	setupSize := len("setup output\n")
	buildSize := len("build output\n")
	testSize := len("test output\n")
	if !opts.withLog {
		logText = ""
	}
	if opts.withLog {
		if _, err := f.logsStore.Append("demo", runID, 1, 0, []byte(logText)); err != nil {
			t.Fatal(err)
		}
	}
	record := runs.Record{
		RunID: runID, Attempt: 1, Repo: leased.Repo, Ref: leased.Ref, SHA: leased.SHA,
		Workflow: leased.Workflow, WorkflowSHA: leased.WorkflowSHA, Job: leased.Job, StepsSHA: leased.StepsSHA,
		Exit: exit, Finished: now.Add(time.Minute), Signer: "alice",
		OS: "linux", Arch: "amd64", Image: "alpine", Runtime: "kvm",
		Failure: failure,
		LogSize: int64(len(logText)),
	}
	if failure != "" {
		record.FailureMessage = "could not start the machine"
		record.Setup = &runs.StepResult{Name: runs.SetupStepName, Started: now.Add(time.Second), Finished: now.Add(4 * time.Second), Exit: 1, LogOffset: 0, LogSize: int64(setupSize)}
	} else if opts.withLog {
		record.Setup = &runs.StepResult{Name: runs.SetupStepName, Started: now.Add(time.Second), Finished: now.Add(4 * time.Second), Exit: 0, LogOffset: 0, LogSize: int64(setupSize)}
		record.Steps = []runs.StepResult{
			{Name: "build", Started: now.Add(5 * time.Second), Finished: now.Add(20 * time.Second), Exit: 0, LogOffset: int64(setupSize), LogSize: int64(buildSize)},
			{Name: "test", Started: now.Add(21 * time.Second), Finished: now.Add(40 * time.Second), Exit: exit, LogOffset: int64(setupSize + buildSize), LogSize: int64(testSize)},
		}
	}
	var cov *runs.CoverageResult
	if opts.withArtifact {
		oid, err := f.lfsStore.PutBytes("demo", []byte("artifact bytes"))
		if err != nil {
			t.Fatal(err)
		}
		record.Artifacts = []runs.Artifact{{Name: "report.txt", OID: oid, Size: int64(len("artifact bytes"))}}
	}
	if opts.withCoverage {
		report := []byte("mode: set\npackage\n")
		oid, err := f.lfsStore.PutBytes("demo", report)
		if err != nil {
			t.Fatal(err)
		}
		record.Coverage = &runs.CoverageRef{Path: "coverage.out", Format: coverage.FormatGo, OID: oid, Size: int64(len(report))}
		cov = &runs.CoverageResult{Report: &coverage.Report{
			Format: coverage.FormatGo, LinesTotal: 4, LinesCovered: 3,
			Files: []coverage.File{{Path: "pkg/a.go", LinesTotal: 4, LinesCovered: 3, Ranges: []coverage.Range{{Start: 1, End: 3, Covered: true}, {Start: 4, End: 4, Covered: false}}}},
		}}
	}
	if ok, err := f.runsStore.RecordAttemptWithCoverage(runID, "alice", record, cov, now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("record attempt = %v, %v", ok, err)
	}
	got, err := f.runsStore.Get(runID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (f *runsWebFixture) seedQueuedRun(t *testing.T) *runs.Run {
	t.Helper()
	now := time.Now().UTC()
	runID, _ := id.New(now)
	r := runs.Run{ID: runID, Repo: "demo", Ref: "refs/heads/main", Branch: "main", SHA: fakeSHA(runID),
		Workflow: ".vole/workflows/verify.yaml", WorkflowSHA: "wf-sha", WorkflowName: "Verify",
		Job: "verify", JobName: "verify", StepsSHA: "steps-sha",
		Steps:   []runs.Step{{Name: "build", Run: "true", Timeout: "1m0s"}, {Name: "test", Run: "true", Timeout: "1m0s"}},
		Trigger: "change_request", TriggerAction: "opened", Created: now}
	if _, err := f.runsStore.Enqueue(r, nil); err != nil {
		t.Fatal(err)
	}
	got, err := f.runsStore.Get(runID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func (f *runsWebFixture) seedRunningRun(t *testing.T) (*runs.Run, string) {
	t.Helper()
	queued := f.seedQueuedRun(t)
	now := time.Now().UTC()
	leased, err := f.runsStore.Lease(runs.LeaseRequest{Owner: "alice", Repos: []string{"demo"}, TTL: time.Minute}, now)
	if err != nil || leased == nil || leased.ID != queued.ID {
		t.Fatalf("lease running run = %+v, %v", leased, err)
	}
	logText := "setup live\nbuild live"
	if _, err := f.logsStore.Append("demo", leased.ID, 1, 0, []byte(logText)); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.runsStore.RecordLogSize(leased.ID, "alice", 1, int64(len(logText)), now); err != nil || !ok {
		t.Fatalf("record log size = %v, %v", ok, err)
	}
	for _, ev := range []runs.StepEvent{
		{Attempt: 1, Number: 0, Name: runs.SetupStepName, Status: runs.StatusSuccess, Started: now, Finished: now.Add(time.Second), LogOffset: 0, LogSize: int64(len("setup live\n"))},
		{Attempt: 1, Number: 1, Name: "build", Status: runs.StatusRunning, Started: now.Add(2 * time.Second), LogOffset: int64(len("setup live\n"))},
	} {
		if ok, err := f.runsStore.RecordStepEvent(leased.ID, "alice", ev, now); err != nil || !ok {
			t.Fatalf("record step event = %v, %v", ok, err)
		}
	}
	got, err := f.runsStore.Get(leased.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got, logText
}

func TestRunsPagesAndLiveFragments(t *testing.T) {
	f := newRunsWebFixture(t)
	success := f.seedRun(t, runSeedOptions{status: runs.StatusSuccess, withLog: true, withArtifact: true, withCoverage: true})
	failed := f.seedRun(t, runSeedOptions{status: runs.StatusFailed, withLog: true})
	errored := f.seedRun(t, runSeedOptions{status: runs.StatusError, withLog: true})
	running, _ := f.seedRunningRun(t)
	queued := f.seedQueuedRun(t)

	rw := f.do(t, "", f.web.RunsPage, "GET", "/demo/runs", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), success.ID) || !strings.Contains(rw.Body.String(), failed.ID) {
		t.Fatalf("RunsPage = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.RunsPage, "GET", "/demo/runs?state=success&page=1", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "Succeeded") {
		t.Fatalf("filtered RunsPage = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.RunsLive, "GET", "/demo/runs/live?state=failed", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), failed.ID) {
		t.Fatalf("RunsLive = %d", rw.Code)
	}
	// Missing repositories and a web without a queue are 404.
	rw = f.do(t, "", f.web.RunsPage, "GET", "/missing/runs", nil, map[string]string{"name": "missing"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("missing repo RunsPage = %d", rw.Code)
	}
	restoreRuns := swap(&f.web.Runs, nil)
	rw = httptest.NewRecorder()
	f.web.RunsPage(rw, httptest.NewRequest("GET", "/demo/runs", nil))
	if rw.Code != http.StatusNotFound {
		restoreRuns()
		t.Fatalf("no-queue RunsPage = %d", rw.Code)
	}
	rw = httptest.NewRecorder()
	f.web.RunsLive(rw, httptest.NewRequest("GET", "/demo/runs/live", nil))
	if rw.Code != http.StatusNotFound {
		restoreRuns()
		t.Fatalf("no-queue RunsLive = %d", rw.Code)
	}
	restoreRuns()

	// Run pages for each state.
	for _, run := range []*runs.Run{success, failed, errored, queued, running} {
		rw = f.do(t, "", f.web.RunPage, "GET", "/demo/runs/"+run.ID, nil, map[string]string{"name": "demo", "id": run.ID})
		if rw.Code != http.StatusOK {
			t.Fatalf("RunPage %s = %d: %s", run.Status, rw.Code, rw.Body.String())
		}
	}
	rw = f.do(t, "", f.web.RunPage, "GET", "/demo/runs/missing", nil, map[string]string{"name": "demo", "id": "01M6YY97B5V966TVRED4QA9999"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("missing RunPage = %d", rw.Code)
	}
	restoreRuns = swap(&f.web.Runs, nil)
	rw = httptest.NewRecorder()
	f.web.RunPage(rw, httptest.NewRequest("GET", "/demo/runs/"+success.ID, nil))
	if rw.Code != http.StatusNotFound {
		restoreRuns()
		t.Fatalf("no-queue RunPage = %d", rw.Code)
	}
	restoreRuns()

	// RunLive version endpoint and htmx fragment variants.
	rw = f.do(t, "", f.web.RunLive, "GET", "/demo/runs/"+running.ID+"/live", nil, map[string]string{"name": "demo", "id": running.ID})
	if rw.Code != http.StatusOK || strings.TrimSpace(rw.Body.String()) == "" {
		t.Fatalf("RunLive version = %d %q", rw.Code, rw.Body.String())
	}
	rw = f.do(t, "", f.web.RunLive, "GET", "/demo/runs/"+running.ID+"/live", nil, map[string]string{"name": "demo", "id": running.ID})
	if rw.Code != http.StatusOK {
		t.Fatal(rw.Code)
	}
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	view := f.web.runViewFor(httptest.NewRequest("GET", "/demo/runs/"+running.ID, nil), m, running)
	liveReq := httptest.NewRequest("GET", fmt.Sprintf("/demo/runs/%s/live?version=%s&logs=%s&attempt=%d", running.ID, view.LiveVersion, view.LogsVersion, view.LogAttempt), nil)
	liveReq.Header.Set("HX-Request", "true")
	liveReq.SetPathValue("name", "demo")
	liveReq.SetPathValue("id", running.ID)
	rw = httptest.NewRecorder()
	f.web.RunLive(rw, liveReq)
	if rw.Code != http.StatusNoContent {
		t.Fatalf("RunLive unchanged = %d", rw.Code)
	}
	for _, target := range []string{
		"/demo/runs/" + running.ID + "/live?version=old&logs=old&attempt=1",
		"/demo/runs/" + running.ID + "/live?version=old&logs=old&attempt=9",
	} {
		r := httptest.NewRequest("GET", target, nil)
		r.Header.Set("HX-Request", "true")
		r.SetPathValue("name", "demo")
		r.SetPathValue("id", running.ID)
		rw = httptest.NewRecorder()
		f.web.RunLive(rw, r)
		if rw.Code != http.StatusOK {
			t.Fatalf("RunLive changed %s = %d", target, rw.Code)
		}
	}
	restoreRuns = swap(&f.web.Runs, nil)
	rw = httptest.NewRecorder()
	f.web.RunLive(rw, httptest.NewRequest("GET", "/demo/runs/"+running.ID+"/live", nil))
	if rw.Code != http.StatusNotFound {
		restoreRuns()
		t.Fatalf("no-queue RunLive = %d", rw.Code)
	}
	restoreRuns()
	rw = f.do(t, "", f.web.RunLive, "GET", "/demo/runs/missing/live", nil, map[string]string{"name": "demo", "id": "01M6YY97B5V966TVRED4QA9999"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("missing RunLive = %d", rw.Code)
	}
}

func TestRunLogServing(t *testing.T) {
	f := newRunsWebFixture(t)
	run := f.seedRun(t, runSeedOptions{status: runs.StatusSuccess, withLog: true})
	target := "/demo/runs/" + run.ID + "/log"
	values := map[string]string{"name": "demo", "id": run.ID}

	rw := f.do(t, "", f.web.RunLog, "GET", target, nil, values)
	if rw.Code != http.StatusOK || rw.Body.String() != "setup output\nbuild output\ntest output\n" {
		t.Fatalf("RunLog whole = %d %q", rw.Code, rw.Body.String())
	}
	if rw.Header().Get("X-Content-Type-Options") != "nosniff" || rw.Header().Get("X-Log-Final") != "1" {
		t.Fatalf("RunLog headers = %v", rw.Header())
	}
	rw = f.do(t, "", f.web.RunLog, "GET", target+"?step=1", nil, values)
	if rw.Code != http.StatusOK || rw.Body.String() != "build output\n" || rw.Header().Get("X-Step-Final") != "1" {
		t.Fatalf("RunLog step = %d %q %v", rw.Code, rw.Body.String(), rw.Header())
	}
	rw = f.do(t, "", f.web.RunLog, "GET", target+"?setup=1", nil, values)
	if rw.Code != http.StatusOK || rw.Body.String() != "setup output\n" {
		t.Fatalf("RunLog setup = %d %q", rw.Code, rw.Body.String())
	}
	rw = f.do(t, "", f.web.RunLog, "GET", target+"?after=13", nil, values)
	if rw.Code != http.StatusOK || rw.Body.String() != "build output\ntest output\n" || rw.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("RunLog after = %d %q %v", rw.Code, rw.Body.String(), rw.Header())
	}
	rw = f.do(t, "", f.web.RunLog, "GET", target+"?after=999", nil, values)
	if rw.Code != http.StatusOK || rw.Body.String() != "" {
		t.Fatalf("RunLog after past end = %d %q", rw.Code, rw.Body.String())
	}
	rw = f.do(t, "", f.web.RunLog, "GET", target+"?step=1&after=0", nil, values)
	if rw.Code != http.StatusOK || rw.Body.String() != "build output\n" {
		t.Fatalf("RunLog step after clamp = %d %q", rw.Code, rw.Body.String())
	}
	rw = f.do(t, "", f.web.RunLog, "GET", target+"?step=1&after=999", nil, values)
	if rw.Code != http.StatusOK || rw.Body.String() != "" {
		t.Fatalf("RunLog step after end = %d %q", rw.Code, rw.Body.String())
	}
	rw = f.do(t, "", f.web.RunLog, "GET", target+"?download=1", nil, values)
	if rw.Code != http.StatusOK || !strings.Contains(rw.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("RunLog download = %d %q", rw.Code, rw.Header().Get("Content-Disposition"))
	}
	// Range requests are handled by ServeContent.
	r := httptest.NewRequest("GET", target, nil)
	r.Header.Set("Range", "bytes=0-4")
	r.SetPathValue("name", "demo")
	r.SetPathValue("id", run.ID)
	rw = httptest.NewRecorder()
	f.web.RunLog(rw, r)
	if rw.Code != http.StatusPartialContent || rw.Body.String() != "setup" {
		t.Fatalf("RunLog range = %d %q", rw.Code, rw.Body.String())
	}
	for _, query := range []string{"?attempt=x", "?attempt=0", "?step=x", "?step=0", "?step=9", "?setup=1&step=1", "?after=-1"} {
		rw = f.do(t, "", f.web.RunLog, "GET", target+query, nil, values)
		if rw.Code != http.StatusBadRequest && rw.Code != http.StatusNotFound {
			t.Fatalf("RunLog bad query %s = %d", query, rw.Code)
		}
	}
	rw = f.do(t, "", f.web.RunLog, "GET", target+"?attempt=2", nil, values)
	if rw.Code != http.StatusNotFound {
		t.Fatalf("RunLog missing attempt = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.RunLog, "GET", target+"?attempt=2&after=0", nil, values)
	if rw.Code != http.StatusOK || rw.Header().Get("X-Log-Final") != "1" {
		t.Fatalf("RunLog missing attempt after final = %d %v", rw.Code, rw.Header())
	}

	// A finished run with no archived log yields the final empty tail only when
	// asked for an offset; a plain view is a 404.
	noLog := f.seedRun(t, runSeedOptions{status: runs.StatusSuccess, withLog: false})
	qvalues := map[string]string{"name": "demo", "id": noLog.ID}
	rw = f.do(t, "", f.web.RunLog, "GET", "/demo/runs/"+noLog.ID+"/log", nil, qvalues)
	if rw.Code != http.StatusNotFound {
		t.Fatalf("no-log RunLog = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.RunLog, "GET", "/demo/runs/"+noLog.ID+"/log?after=0", nil, qvalues)
	if rw.Code != http.StatusOK || rw.Body.String() != "" || rw.Header().Get("X-Log-Final") != "1" {
		t.Fatalf("no-log RunLog after = %d %q %v", rw.Code, rw.Body.String(), rw.Header())
	}

	// Live run with step events: one running step exposes the current tail.
	running, liveText := f.seedRunningRun(t)
	liveValues := map[string]string{"name": "demo", "id": running.ID}
	rw = f.do(t, "", f.web.RunLog, "GET", "/demo/runs/"+running.ID+"/log?step=1", nil, liveValues)
	if rw.Code != http.StatusOK || rw.Body.String() != "build live" {
		t.Fatalf("live RunLog step = %d %q (text=%q)", rw.Code, rw.Body.String(), liveText)
	}
	rw = f.do(t, "", f.web.RunLog, "GET", "/demo/runs/"+running.ID+"/log?setup=1", nil, liveValues)
	if rw.Code != http.StatusOK || rw.Body.String() != "setup live\n" {
		t.Fatalf("live RunLog setup = %d %q", rw.Code, rw.Body.String())
	}
	rw = f.do(t, "", f.web.RunLog, "GET", "/demo/runs/"+running.ID+"/log?step=2", nil, liveValues)
	if rw.Code != http.StatusNotFound {
		t.Fatalf("live RunLog missing step = %d", rw.Code)
	}
	// Error paths.
	rw = f.do(t, "", f.web.RunLog, "GET", "/demo/runs/missing/log", nil, map[string]string{"name": "demo", "id": "01M6YY97B5V966TVRED4QA9999"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("missing run RunLog = %d", rw.Code)
	}
	restoreLogs := swap(&f.web.Logs, nil)
	rw = f.do(t, "", f.web.RunLog, "GET", target, nil, values)
	if rw.Code != http.StatusNotFound {
		restoreLogs()
		t.Fatalf("no-log-store RunLog = %d", rw.Code)
	}
	restoreLogs()
	restoreRuns := swap(&f.web.Runs, nil)
	rw = f.do(t, "", f.web.RunLog, "GET", target, nil, values)
	if rw.Code != http.StatusNotFound {
		restoreRuns()
		t.Fatalf("no-run-store RunLog = %d", rw.Code)
	}
	restoreRuns()
}

func TestRunArtifactsAndCoverageServing(t *testing.T) {
	f := newRunsWebFixture(t)
	run := f.seedRun(t, runSeedOptions{status: runs.StatusSuccess, withLog: true, withArtifact: true, withCoverage: true})
	values := map[string]string{"name": "demo", "id": run.ID, "path": "report.txt"}
	rw := f.do(t, "", f.web.RunArtifact, "GET", "/demo/runs/"+run.ID+"/artifacts/report.txt", nil, values)
	if rw.Code != http.StatusOK || rw.Body.String() != "artifact bytes" || !strings.Contains(rw.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("RunArtifact = %d %q %v", rw.Code, rw.Body.String(), rw.Header())
	}
	rw = f.do(t, "", f.web.RunArtifact, "GET", "/demo/runs/"+run.ID+"/artifacts/missing", nil, map[string]string{"name": "demo", "id": run.ID, "path": "missing"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("missing RunArtifact = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.RunArtifact, "GET", "/demo/runs/missing/artifacts/report.txt", nil, map[string]string{"name": "demo", "id": "01M6YY97B5V966TVRED4QA9999", "path": "report.txt"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("missing run RunArtifact = %d", rw.Code)
	}
	// An artifact whose bytes are absent from the store is a 404.
	missingStore := lfs.New(filepath.Join(t.TempDir(), "empty"), 1<<20)
	restoreLFS := swap(&f.web.LFS, missingStore)
	rw = f.do(t, "", f.web.RunArtifact, "GET", "/demo/runs/"+run.ID+"/artifacts/report.txt", nil, values)
	if rw.Code != http.StatusNotFound {
		restoreLFS()
		t.Fatalf("missing bytes RunArtifact = %d", rw.Code)
	}
	restoreLFS()
	restoreLFS = swap(&f.web.LFS, nil)
	rw = f.do(t, "", f.web.RunArtifact, "GET", "/demo/runs/"+run.ID+"/artifacts/report.txt", nil, values)
	if rw.Code != http.StatusNotFound {
		restoreLFS()
		t.Fatalf("no-LFS RunArtifact = %d", rw.Code)
	}
	restoreLFS()
	restoreRuns := swap(&f.web.Runs, nil)
	rw = f.do(t, "", f.web.RunArtifact, "GET", "/demo/runs/"+run.ID+"/artifacts/report.txt", nil, values)
	if rw.Code != http.StatusNotFound {
		restoreRuns()
		t.Fatalf("no-queue RunArtifact = %d", rw.Code)
	}
	restoreRuns()

	covValues := map[string]string{"name": "demo", "id": run.ID}
	rw = f.do(t, "", f.web.RunCoverage, "GET", "/demo/runs/"+run.ID+"/coverage", nil, covValues)
	if rw.Code != http.StatusOK || rw.Body.String() != "mode: set\npackage\n" || !strings.Contains(rw.Header().Get("Content-Disposition"), "coverage.out") {
		t.Fatalf("RunCoverage = %d %q %v", rw.Code, rw.Body.String(), rw.Header())
	}
	noCov := f.seedRun(t, runSeedOptions{status: runs.StatusSuccess, withLog: true})
	rw = f.do(t, "", f.web.RunCoverage, "GET", "/demo/runs/"+noCov.ID+"/coverage", nil, map[string]string{"name": "demo", "id": noCov.ID})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("missing RunCoverage = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.RunCoverage, "GET", "/demo/runs/missing/coverage", nil, map[string]string{"name": "demo", "id": "01M6YY97B5V966TVRED4QA9999"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("missing run RunCoverage = %d", rw.Code)
	}
	restoreLFS = swap(&f.web.LFS, missingStore)
	rw = f.do(t, "", f.web.RunCoverage, "GET", "/demo/runs/"+run.ID+"/coverage", nil, covValues)
	if rw.Code != http.StatusNotFound {
		restoreLFS()
		t.Fatalf("missing bytes RunCoverage = %d", rw.Code)
	}
	restoreLFS()
	restoreLFS = swap(&f.web.LFS, nil)
	rw = f.do(t, "", f.web.RunCoverage, "GET", "/demo/runs/"+run.ID+"/coverage", nil, covValues)
	if rw.Code != http.StatusNotFound {
		restoreLFS()
		t.Fatalf("no-LFS RunCoverage = %d", rw.Code)
	}
	restoreLFS()
	restoreRuns = swap(&f.web.Runs, nil)
	rw = f.do(t, "", f.web.RunCoverage, "GET", "/demo/runs/"+run.ID+"/coverage", nil, covValues)
	if rw.Code != http.StatusNotFound {
		restoreRuns()
		t.Fatalf("no-queue RunCoverage = %d", rw.Code)
	}
	restoreRuns()
}

func TestRunViewAndVersionHelpers(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	run := &runs.Run{ID: "01M6YY97B5V966TVRED4QA2643", Repo: "demo", Status: runs.StatusSuccess, Attempts: 2, Started: now, Finished: now.Add(time.Minute),
		Steps: []runs.Step{{Name: "build"}, {Name: "test"}}}
	_ = run
}

// Keep fmt imported for failure diagnostics when extending these fixtures.
var _ = fmt.Sprintf

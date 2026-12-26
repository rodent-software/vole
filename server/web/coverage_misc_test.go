package web

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/metadata"
)

func newTestRequest(method, target string) *http.Request {
	return httptest.NewRequest(method, target, nil)
}

func TestWorkflowDispatchHandlers(t *testing.T) {
	f := newRunsWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	workflow := `version: 1
on:
  workflow-dispatch:
    inputs:
      reason:
        description: Why
        type: string
        required: true
        default: hello
      count:
        type: number
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`
	plain := `version: 1
on:
  push:
    branches: ["main"]
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`
	if _, err := git.CommitFiles(m.Git(), "refs/heads/main", func(files map[string][]byte) error {
		files[".vole/workflows/manual.yaml"] = []byte(workflow)
		files[".vole/workflows/plain.yaml"] = []byte(plain)
		files[".vole/images/verify.yaml"] = []byte("name: verify\nbootstrap: ubuntu-24.04.5-amd64\nbuild:\n  steps:\n    - run: \"true\"\n")
		return nil
	}, "add workflows", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	// Anonymous and non-maintainers get 404; missing workflow gets 404, a
	// workflow without dispatch gets 400.
	for _, who := range []string{"", "bob"} {
		rw := f.do(t, who, f.web.WorkflowDispatchPage, "GET", "/demo/actions?workflow=.vole/workflows/manual.yaml", nil, map[string]string{"name": "demo"})
		if rw.Code != http.StatusNotFound {
			t.Fatalf("%q dispatch page = %d", who, rw.Code)
		}
	}
	rw := f.do(t, "alice", f.web.WorkflowDispatchPage, "GET", "/demo/actions?workflow=.vole/workflows/missing.yaml", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusNotFound {
		body := rw.Body.String()
		if len(body) > 300 {
			body = body[:300]
		}
		t.Fatalf("missing workflow page = %d: %s", rw.Code, body)
	}
	rw = f.do(t, "alice", f.web.WorkflowDispatchPage, "GET", "/demo/actions?workflow=.vole/workflows/plain.yaml", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("plain workflow page = %d", rw.Code)
	}
	rw = f.do(t, "alice", f.web.WorkflowDispatchPage, "GET", "/demo/actions?workflow=.vole/workflows/manual.yaml&ref=main", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "manual.yaml") {
		t.Fatalf("dispatch page = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.WorkflowDispatchPage, "GET", "/missing/actions?workflow=x", nil, map[string]string{"name": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("missing repo dispatch page = %d", rw.Code)
	}

	// Submit dispatch: guard without a configured sink, error, then success.
	if rw := f.do(t, "", f.web.WorkflowDispatch, "POST", "/demo/actions", url.Values{"workflow": {".vole/workflows/manual.yaml"}, "ref": {"main"}, "reason": {"because"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("anonymous dispatch = %d", rw.Code)
	}
	if rw := f.do(t, "bob", f.web.WorkflowDispatch, "POST", "/demo/actions", url.Values{"workflow": {".vole/workflows/manual.yaml"}, "ref": {"main"}, "reason": {"because"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
		t.Fatalf("bob dispatch = %d", rw.Code)
	}
	rw = f.do(t, "alice", f.web.WorkflowDispatch, "POST", "/demo/actions", url.Values{"workflow": {".vole/workflows/manual.yaml"}, "ref": {"main"}, "reason": {"because"}}, map[string]string{"name": "demo"})
	if rw.Code != http.StatusInternalServerError {
		t.Fatalf("unconfigured dispatch = %d", rw.Code)
	}
	f.web.DispatchWorkflow = func(repo, workflow, ref string, inputs map[string]string, actor string) (int, error) {
		if repo != "demo" || workflow != ".vole/workflows/manual.yaml" || ref != "main" || inputs["reason"] != "because" || inputs["ignored"] != "x" || actor != "alice" {
			t.Errorf("dispatch args = %s %s %s %v %s", repo, workflow, ref, inputs, actor)
		}
		return 0, errors.New("cannot dispatch")
	}
	rw = f.do(t, "alice", f.web.WorkflowDispatch, "POST", "/demo/actions", url.Values{"workflow": {".vole/workflows/manual.yaml"}, "ref": {"main"}, "reason": {"because"}, "ignored": {"x"}}, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "cannot dispatch") {
		t.Fatalf("dispatch error = %d: %s", rw.Code, rw.Body)
	}
	f.web.DispatchWorkflow = func(repo, workflow, ref string, inputs map[string]string, actor string) (int, error) {
		return 42, nil
	}
	rw = f.do(t, "alice", f.web.WorkflowDispatch, "POST", "/demo/actions", url.Values{"workflow": {".vole/workflows/manual.yaml"}, "ref": {"main"}, "reason": {"because"}}, map[string]string{"name": "demo"})
	if rw.Code != http.StatusSeeOther || rw.Header().Get("Location") != "/demo/runs" {
		t.Fatalf("dispatch success = %d %q", rw.Code, rw.Header().Get("Location"))
	}
}

func TestRunActionsHandlers(t *testing.T) {
	f := newRunsWebFixture(t)
	finished := f.seedRun(t, runSeedOptions{status: runs.StatusSuccess, withLog: true})
	running, _ := f.seedRunningRun(t)
	queued := f.seedQueuedRun(t)
	values := func(id string) map[string]string { return map[string]string{"name": "demo", "id": id} }

	if rw := f.do(t, "", f.web.CancelRun, "POST", "/demo/runs/"+queued.ID+"/cancel", nil, values(queued.ID)); rw.Code != http.StatusSeeOther {
		t.Fatalf("anonymous cancel = %d", rw.Code)
	}
	if rw := f.do(t, "bob", f.web.CancelRun, "POST", "/demo/runs/"+queued.ID+"/cancel", nil, values(queued.ID)); rw.Code != http.StatusForbidden {
		t.Fatalf("bob cancel = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.CancelRun, "POST", "/demo/runs/missing/cancel", nil, values("01M6YY97B5V966TVRED4QA9999")); rw.Code != http.StatusNotFound {
		t.Fatalf("missing cancel = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.CancelRun, "POST", "/demo/runs/"+finished.ID+"/cancel", nil, values(finished.ID)); rw.Code != http.StatusBadRequest {
		t.Fatalf("finished cancel = %d", rw.Code)
	}
	rw := f.do(t, "alice", f.web.CancelRun, "POST", "/demo/runs/"+queued.ID+"/cancel", nil, values(queued.ID))
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("queued cancel = %d: %s", rw.Code, rw.Body)
	}
	got, _ := f.runsStore.Get(queued.ID)
	if got.Status != runs.StatusCanceled {
		t.Fatalf("queued status after cancel = %q", got.Status)
	}
	rw = f.do(t, "alice", f.web.CancelRun, "POST", "/demo/runs/"+running.ID+"/cancel", nil, values(running.ID))
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("running cancel = %d: %s", rw.Code, rw.Body)
	}
	got, _ = f.runsStore.Get(running.ID)
	if !got.CancelRequested {
		t.Fatal("running cancel did not request stop")
	}
	if rw := f.do(t, "alice", f.web.CancelRun, "POST", "/demo/runs/"+running.ID+"/cancel", nil, values(running.ID)); rw.Code != http.StatusBadRequest && rw.Code != http.StatusSeeOther {
		t.Fatalf("second running cancel = %d", rw.Code)
	}

	if rw := f.do(t, "", f.web.Rerun, "POST", "/demo/runs/"+finished.ID+"/rerun", nil, values(finished.ID)); rw.Code != http.StatusSeeOther {
		t.Fatalf("anonymous rerun = %d", rw.Code)
	}
	if rw := f.do(t, "bob", f.web.Rerun, "POST", "/demo/runs/"+finished.ID+"/rerun", nil, values(finished.ID)); rw.Code != http.StatusForbidden {
		t.Fatalf("bob rerun = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.Rerun, "POST", "/demo/runs/missing/rerun", nil, values("01M6YY97B5V966TVRED4QA9999")); rw.Code != http.StatusNotFound {
		t.Fatalf("missing rerun = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.Rerun, "POST", "/demo/runs/"+running.ID+"/rerun", nil, values(running.ID)); rw.Code != http.StatusBadRequest {
		t.Fatalf("running rerun = %d", rw.Code)
	}
	rw = f.do(t, "alice", f.web.Rerun, "POST", "/demo/runs/"+finished.ID+"/rerun", nil, values(finished.ID))
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("finished rerun = %d: %s", rw.Code, rw.Body)
	}
	got, _ = f.runsStore.Get(finished.ID)
	if got.Status != runs.StatusQueued {
		t.Fatalf("finished status after rerun = %q", got.Status)
	}
	// No queue configured is a 404 before any run lookup.
	fr := adminWebFixture(t)
	fr.web.Runs = nil
	rw = fr.do(t, "alice", fr.web.CancelRun, "POST", "/demo/runs/x/cancel", nil, map[string]string{"name": "demo", "id": "x"})
	if rw.Code != http.StatusNotFound {
		t.Fatalf("no-queue cancel = %d", rw.Code)
	}
}

func TestRunnerStatusAndQueueView(t *testing.T) {
	if s, q, p := (&Web{}).runnerStatus(); s != nil || q != nil || p != nil {
		t.Fatalf("nil queue runnerStatus = %v %v %v", s, q, p)
	}
	f := newRunsWebFixture(t)
	f.web.Cfg.MaxJobsPerRepo = 3
	now := time.Now().UTC()
	seededQueued := f.seedQueuedRun(t)
	if err := f.runsStore.TouchSession("s1", "ci-runner", runs.SessionCapabilities{
		Labels: []string{"linux-kvm", "fast"}, Guests: []string{"linux/amd64"},
		RepoFilter: []string{"demo"}, Network: "bridge", Version: "1.2.3",
		Host: "box", HostPlatform: "linux/amd64",
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.runsStore.SessionWorking("s1", "demo", seededQueued.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := f.runsStore.TouchSession("s2", "ci-runner", runs.SessionCapabilities{HostPlatform: "darwin/arm64"}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.runsStore.TouchSession("s3", "gone-runner", runs.SessionCapabilities{}, now); err != nil {
		t.Fatal(err)
	}
	if err := f.runsStore.SessionWorking("s3", "missing-repo", "", now); err != nil {
		t.Fatal(err)
	}
	sessions, queue, problems := f.web.runnerStatus()
	if len(problems) > 0 {
		t.Fatalf("runnerStatus problems = %v", problems)
	}
	if len(queue) != 1 || queue[0].Name != "demo" || queue[0].Queued != 1 || queue[0].Cap != 3 {
		t.Fatalf("queue = %+v", queue)
	}
	foundBusy := false
	for _, s := range sessions {
		if s.Account == "gone-runner" {
			t.Fatalf("stale deleted repo session was shown: %+v", s)
		}
		if s.Repo == "demo" && s.RunID == seededQueued.ID {
			foundBusy = true
			if s.Labels != "linux-kvm, fast" || s.Guests != "linux/amd64" || s.Network != "bridge" || s.Version != "1.2.3" || s.Host != "box (linux/amd64)" || s.Repos != "demo" || s.Idle {
				t.Fatalf("busy session = %+v", s)
			}
		}
	}
	if !foundBusy {
		t.Fatalf("busy session not found: %+v", sessions)
	}
	// No repos store still returns sessions from the queue store, without queue rows.
	restoreRepos := swap(&f.web.Repos, nil)
	sessions, queue, problems = f.web.runnerStatus()
	restoreRepos()
	if len(problems) > 0 || len(queue) != 0 {
		t.Fatalf("no-repos runnerStatus = %v %v %v", sessions, queue, problems)
	}
	for _, s := range sessions {
		if s.Repo != "" {
			t.Fatalf("no-repos status kept a repo session: %+v", s)
		}
	}
}

func TestCodeSearchHandler(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	_ = head
	if _, err := git.CommitFiles(m.Git(), "refs/heads/main", func(files map[string][]byte) error {
		files["searchme.txt"] = []byte("alpha\nbeta needle\ngamma needle\n")
		return nil
	}, "search files", "alice"); err != nil {
		t.Fatal(err)
	}
	rw := f.do(t, "", f.web.CodeSearch, "GET", "/demo/search?q=needle", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "searchme.txt") || !strings.Contains(rw.Body.String(), "2") {
		t.Fatalf("CodeSearch = %d: %s", rw.Code, rw.Body)
	}
	rw = f.do(t, "", f.web.CodeSearch, "GET", "/demo/search?q=needle&ref=main", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK {
		t.Fatalf("CodeSearch ref = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.CodeSearch, "GET", "/demo/search?q=", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK {
		t.Fatalf("empty CodeSearch = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.CodeSearch, "GET", "/demo/search?q="+strings.Repeat("x", 201), nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusBadRequest || !strings.Contains(rw.Body.String(), "limited") {
		t.Fatalf("long CodeSearch = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.CodeSearch, "GET", "/demo/search?q=needle&ref=missing", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK {
		t.Fatalf("missing ref CodeSearch = %d", rw.Code)
	}
	rw = f.do(t, "", f.web.CodeSearch, "GET", "/demo/search?q=no-such-string", nil, map[string]string{"name": "demo"})
	if rw.Code != http.StatusOK {
		t.Fatalf("no-hit CodeSearch = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.CodeSearch, "GET", "/missing/search?q=x", nil, map[string]string{"name": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("missing repo CodeSearch = %d", rw.Code)
	}
}

func TestChangeStatusAndMemo(t *testing.T) {
	t.Parallel()
	if branchName("") != "its base branch" || branchName("main") != "main" {
		t.Fatal("branchName mismatch")
	}
	cases := []struct {
		name   string
		status changeStatus
		key    string
	}{
		{"merged", changeStatusFor("merged", "main", 0, 1, changeChecks{}, "", ""), "merged"},
		{"closed", changeStatusFor("closed", "", 0, 1, changeChecks{}, "", ""), "closed"},
		{"held", changeStatusFor("open", "main", 0, 1, changeChecks{}, "contrib/alice/x", ""), "waiting"},
		{"failed", changeStatusFor("open", "main", 0, 1, changeChecks{Failed: true}, "", ""), "failed"},
		{"broken", changeStatusFor("open", "main", 0, 1, changeChecks{Broken: true}, "", ""), "waiting"},
		{"pending", changeStatusFor("open", "main", 0, 1, changeChecks{Pending: true}, "", ""), "waiting"},
		{"review", changeStatusFor("open", "main", 0, 1, changeChecks{}, "", ""), "review"},
		{"conflict", changeStatusFor("open", "main", 1, 1, changeChecks{}, "", "main"), "conflict"},
		{"ready required", changeStatusFor("open", "main", 1, 1, changeChecks{}, "", ""), "ready"},
		{"ready no requirement", changeStatusFor("open", "main", 0, 0, changeChecks{}, "", ""), "ready"},
	}
	for _, tc := range cases {
		if tc.status.Key != tc.key {
			t.Errorf("%s status = %+v, want key %q", tc.name, tc.status, tc.key)
		}
	}
	if closes := closesField("1, #2\n3\t4  #5"); len(closes) != 5 {
		t.Fatalf("closesField = %v", closes)
	}

	f := newRunsWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	// Change checks come from the run queue; no queue means no checks.
	if got := f.web.changeChecks(m, []requestRow{{Head: "abc"}}); len(got) != 0 {
		t.Fatalf("no-queue changeChecks = %v", got)
	}
	now := time.Now().UTC()
	if _, err := f.runsStore.Enqueue(runs.Run{ID: "01M6YY97B5V966TVRED4QA2643", Repo: "demo", Ref: "refs/heads/main", Branch: "main", SHA: "abc", Workflow: "ci", Job: "one", StepsSHA: "s", Created: now}, nil); err != nil {
		t.Fatal(err)
	}
	checks := f.web.changeChecks(m, []requestRow{{Head: "abc"}, {Head: ""}, {Head: "abc"}})
	if !checks["abc"].Pending {
		t.Fatalf("pending changeChecks = %+v", checks)
	}
	// heldContributorHeads sees contributor branches waiting for CI approval.
	head, err := git.CommitFiles(m.Git(), "refs/heads/main", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Held\n")
		return nil
	}, "held", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Git().UpdateRef("refs/heads/contrib/alice/feature", head); err != nil {
		t.Fatal(err)
	}
	held := f.web.heldContributorHeads(m)
	if held[head] != "contrib/alice/feature" {
		t.Fatalf("heldContributorHeads = %v", held)
	}
	if err := f.runsStore.AllowCI("demo", "refs/heads/contrib/alice/feature", head, "root", now); err != nil {
		t.Fatal(err)
	}
	if held := f.web.heldContributorHeads(m); len(held) != 0 {
		t.Fatalf("allowed heldContributorHeads = %v", held)
	}
	// A row that is ready reports a conflicting base.
	baseHead, err := git.CommitFiles(m.Git(), "refs/heads/main", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Main side\n")
		return nil
	}, "main side", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Git().UpdateRef("refs/heads/conflict", head); err != nil {
		t.Fatal(err)
	}
	conflictHead, err := git.CommitFiles(m.Git(), "refs/heads/conflict", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Conflict side\n")
		return nil
	}, "conflict side", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.web.changeConflictBase(m, requestRow{Base: "main", Head: conflictHead}); got != "main" {
		t.Fatalf("changeConflictBase = %q (main=%s)", got, baseHead)
	}
	if got := f.web.changeConflictBase(m, requestRow{}); got != "" {
		t.Fatalf("empty changeConflictBase = %q", got)
	}
	f.web.decorateChangeStatuses(m, []requestRow{{State: "open", Base: "main", Head: conflictHead, Author: "alice"}})

	// Memo: GET/HEAD share one read, POST gets none; nil memo falls through.
	r := withMemo(newTestRequest("GET", "/demo"))
	if memoOf(r) == nil {
		t.Fatal("GET request has no memo")
	}
	if memoOf(withMemo(newTestRequest("POST", "/demo"))) != nil {
		t.Fatal("POST request got a memo")
	}
	memo := memoOf(r)
	repo1, err := f.web.repo(memo, "demo")
	if err != nil {
		t.Fatal(err)
	}
	repo2, _ := f.web.repo(memo, "demo")
	if repo1 != repo2 {
		t.Fatal("repo memo did not cache")
	}
	if _, err := f.web.repo(nil, "demo"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.web.repo(memo, "missing"); err == nil {
		t.Fatal("missing repo opened")
	}
	if _, err := f.web.metadataHead(nil, m); err != nil {
		t.Fatal(err)
	}
	if _, err := f.web.metadataHead(memo, m); err != nil {
		t.Fatal(err)
	}
	if _, err := f.web.metadataHead(memo, m); err != nil {
		t.Fatal(err)
	}
	if err := f.web.ensureIndex(nil, m); err != nil {
		t.Fatal(err)
	}
	if err := f.web.ensureIndex(memo, m); err != nil {
		t.Fatal(err)
	}
	if _, err := f.web.requestsAt(nil, m); err != nil {
		t.Fatal(err)
	}
	reqs, err := f.web.requestsAt(memo, m)
	if err != nil {
		t.Fatal(err)
	}
	reqs2, _ := f.web.requestsAt(memo, m)
	if len(reqs) != len(reqs2) {
		t.Fatal("requestsAt memo mismatch")
	}
	issueID := loadIssueID(t, m)
	if _, err := f.web.issueAt(nil, m, issueID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.web.issueAt(memo, m, issueID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.web.issueAt(memo, m, "missing"); err == nil {
		t.Fatal("missing issueAt succeeded")
	}
	if _, err := f.web.requestAt(memo, m, "missing"); err == nil {
		t.Fatal("missing requestAt succeeded")
	}
	if _, err := f.web.requestAt(nil, m, "missing"); err == nil {
		t.Fatal("missing nil-memo requestAt succeeded")
	}
	// request/issue at with no index uses git directly.
	restoreIndex := swap(&f.web.Index, nil)
	if _, err := f.web.issueAt(memo, m, issueID); err != nil {
		restoreIndex()
		t.Fatal(err)
	}
	if _, err := f.web.requestAt(memo, m, "missing"); err == nil {
		restoreIndex()
		t.Fatal("no-index missing requestAt succeeded")
	}
	restoreIndex()
	// sha helper use for future rows.
	sum := sha256.Sum256([]byte(head))
	_ = hex.EncodeToString(sum[:])[:40]
	_ = access.Read
	_ = metadata.Ref
}

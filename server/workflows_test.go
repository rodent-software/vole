package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/ci/runs"
)

func TestRunPageLinksWorkflowAndProvidesRunActions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		".vole/workflows/ci.yaml": `version: 1
name: Verify main
description: Build and test every push.
on:
  push:
    branches: [main]
jobs:
  test:
    name: Unit tests
    description: Runs the test suite.
    image: alpine:3.22
    steps:
      - name: build
        run: go build ./...
`,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	pushed := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Job == "test" && r.WorkflowName != ""
	})
	if pushed.WorkflowName != "Verify main" || pushed.WorkflowDescription != "Build and test every push." ||
		pushed.JobName != "Unit tests" || pushed.JobDescription != "Runs the test suite." {
		t.Fatalf("pinned display metadata = %+v", pushed)
	}
	code, body := f.get("/r/" + f.repo + "/runs/" + pushed.ID)
	if code != 200 {
		t.Fatalf("pushed run page = %d", code)
	}
	for _, want := range []string{"Run · Unit tests", "Verify main", "Build and test every push.", "Runs the test suite."} {
		if !strings.Contains(body, want) {
			t.Fatalf("run page does not show %q:\n%s", want, body)
		}
	}
	workflowURL := "/r/" + f.repo + "/blob/" + pushed.SHA + "/.vole/workflows/ci.yaml"
	if !strings.Contains(body, `href="`+workflowURL+`"`) {
		t.Fatalf("run page does not link the workflow definition at %s:\n%s", workflowURL, body)
	}
	if code, _ := f.get("/r/" + f.repo + "/workflows"); code != http.StatusNotFound {
		t.Fatalf("the removed workflows page = %d, want 404", code)
	}

	enqueue := func(id, status string) {
		run := runs.Run{
			ID: id, Repo: f.repo, Ref: "refs/heads/main", Branch: "main",
			SHA: strings.Repeat("a", 40), Workflow: ".vole/workflows/ci.yaml",
			WorkflowSHA: "bbbb", Job: "test", Status: status, Created: time.Now().UTC(),
			Network:  "bridge",
			Steps:    []runs.Step{{Name: "build", Run: "go build ./...", Timeout: "1m0s"}},
			Services: []runs.Service{{ID: "db", Image: "postgres:17"}},
		}
		if status == runs.StatusSuccess {
			run.Finished = time.Now().UTC()
			run.Attempts = 1
		}
		if _, err := f.srv.Runs.Enqueue(run, []string{"linux"}); err != nil {
			t.Fatal(err)
		}
	}
	enqueue("01M5R8XR12EZ5WYJDM0F1928D1", runs.StatusQueued)

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/r/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Cancel queued run") || strings.Contains(body, ">Rerun<") {
		t.Fatalf("queued run actions = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "db") || !strings.Contains(body, "postgres:17") {
		t.Fatalf("queued run page does not show its services:\n%s", body)
	}

	resp, _ = f.browserPost(t, "/r/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1/cancel", cookie,
		url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 303 {
		t.Fatalf("cancel = %d", resp.StatusCode)
	}
	run, err := f.srv.Runs.Get("01M5R8XR12EZ5WYJDM0F1928D1")
	if err != nil || run.Status != runs.StatusCanceled {
		t.Fatalf("canceled run = %+v, %v", run, err)
	}
	if resp, body := f.browserGet(t, "/r/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1", cookie); resp.StatusCode != 200 || !strings.Contains(body, "Rerun") {
		t.Fatalf("canceled run page = %d:\n%s", resp.StatusCode, body)
	}

	resp, _ = f.browserPost(t, "/r/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1/rerun", cookie,
		url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 303 {
		t.Fatalf("rerun = %d", resp.StatusCode)
	}
	if resp.Header.Get("Location") != "/r/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1" {
		t.Fatalf("rerun location = %q", resp.Header.Get("Location"))
	}
	next, err := f.srv.Runs.Get("01M5R8XR12EZ5WYJDM0F1928D1")
	if err != nil || next.Status != runs.StatusQueued || next.Job != "test" || next.Workflow != ".vole/workflows/ci.yaml" {
		t.Fatalf("rerun = %+v, %v", next, err)
	}
	labels, err := f.srv.Runs.Labels(next.ID)
	if err != nil || strings.Join(labels, ",") != "linux" {
		t.Fatalf("rerun labels = %v, %v", labels, err)
	}

	resp, _ = f.browserPost(t, "/r/"+f.repo+"/runs/"+next.ID+"/rerun", cookie,
		url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 400 {
		t.Fatalf("rerun queued = %d, want 400", resp.StatusCode)
	}
	resp, _ = f.browserPost(t, "/r/"+f.repo+"/runs/"+next.ID+"/cancel", cookie, url.Values{})
	if resp.StatusCode != 403 {
		t.Fatalf("cancel without CSRF = %d, want 403", resp.StatusCode)
	}
}

// A running run is stopped from the page by asking its runner. The page says who
// asked while the runner is still working, and says the run was stopped rather than
// failed once the attempt comes back.
func TestStoppingARunningRunFromTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	const id = "01M5R8XR12EZ5WYJDM0F1928D2"
	now := time.Now().UTC()
	run := runs.Run{
		ID: id, Repo: f.repo, Ref: "refs/heads/main", Branch: "main",
		SHA: strings.Repeat("a", 40), Workflow: ".vole/workflows/ci.yaml",
		WorkflowSHA: strings.Repeat("b", 40), StepsSHA: strings.Repeat("c", 40),
		Job: "test", Status: runs.StatusQueued, Created: now,
		Steps: []runs.Step{{Name: "build", Run: "go build ./...", Timeout: "1m0s"}},
	}
	if _, err := f.srv.Runs.Enqueue(run, nil); err != nil {
		t.Fatal(err)
	}
	leased, err := f.srv.Runs.Lease(runs.LeaseRequest{
		Owner: f.ownerID, Repos: []string{f.repo}, TTL: time.Hour,
	}, now)
	if err != nil || leased == nil {
		t.Fatalf("lease = %+v, %v", leased, err)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/r/"+f.repo+"/runs/"+id, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Stop running run") {
		t.Fatalf("running run page = %d:\n%s", resp.StatusCode, body)
	}

	resp, _ = f.browserPost(t, "/r/"+f.repo+"/runs/"+id+"/cancel", cookie,
		url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 303 {
		t.Fatalf("stop running run = %d", resp.StatusCode)
	}
	got, err := f.srv.Runs.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != runs.StatusRunning || !got.CancelRequested || got.CancelActor != f.ownerID {
		t.Fatalf("run after the request = %+v", got)
	}

	// The page says the stop is on its way, and does not offer the button again.
	resp, body = f.browserGet(t, "/r/"+f.repo+"/runs/"+id, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Stopping") ||
		!strings.Contains(body, f.ownerID) || strings.Contains(body, "Stop running run") {
		t.Fatalf("page while stopping = %d:\n%s", resp.StatusCode, body)
	}

	// The runner stops and reports. The exit code is nonzero because the process was
	// killed, and the page still says the run was canceled rather than failed.
	if ok, err := f.srv.Runs.Finish(id, f.ownerID, 1, now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("finish = %t, %v", ok, err)
	}
	resp, body = f.browserGet(t, "/r/"+f.repo+"/runs/"+id, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "canceled") ||
		!strings.Contains(body, "Stopped while running") || !strings.Contains(body, f.ownerID) {
		t.Fatalf("page after the stop = %d:\n%s", resp.StatusCode, body)
	}
}

package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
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
    image: paca://forge.example.com/paca/images/alpine:3.22
    platform: linux
    architecture: amd64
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
	code, body := f.get("/" + f.repo + "/runs/" + pushed.ID)
	if code != 200 {
		t.Fatalf("pushed run page = %d", code)
	}
	for _, want := range []string{"Run · Unit tests", "Verify main", "Build and test every push.", "Runs the test suite."} {
		if !strings.Contains(body, want) {
			t.Fatalf("run page does not show %q:\n%s", want, body)
		}
	}
	workflowURL := "/" + f.repo + "/blob/" + pushed.SHA + "/.vole/workflows/ci.yaml"
	if !strings.Contains(body, `href="`+workflowURL+`"`) {
		t.Fatalf("run page does not link the workflow definition at %s:\n%s", workflowURL, body)
	}
	if code, _ := f.get("/" + f.repo + "/workflows"); code != http.StatusNotFound {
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
	resp, body := f.browserGet(t, "/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Cancel run") || strings.Contains(body, ">Rerun<") {
		t.Fatalf("queued run actions = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "db") || !strings.Contains(body, "postgres:17") {
		t.Fatalf("queued run page does not show its services:\n%s", body)
	}

	resp, _ = f.browserPost(t, "/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1/cancel", cookie,
		url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 303 {
		t.Fatalf("cancel = %d", resp.StatusCode)
	}
	run, err := f.srv.Runs.Get("01M5R8XR12EZ5WYJDM0F1928D1")
	if err != nil || run.Status != runs.StatusCanceled {
		t.Fatalf("canceled run = %+v, %v", run, err)
	}
	if resp, body := f.browserGet(t, "/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1", cookie); resp.StatusCode != 200 || !strings.Contains(body, "Rerun") {
		t.Fatalf("canceled run page = %d:\n%s", resp.StatusCode, body)
	}

	resp, _ = f.browserPost(t, "/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1/rerun", cookie,
		url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 303 {
		t.Fatalf("rerun = %d", resp.StatusCode)
	}
	if resp.Header.Get("Location") != "/"+f.repo+"/runs/01M5R8XR12EZ5WYJDM0F1928D1" {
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

	resp, _ = f.browserPost(t, "/"+f.repo+"/runs/"+next.ID+"/rerun", cookie,
		url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 400 {
		t.Fatalf("rerun queued = %d, want 400", resp.StatusCode)
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/runs/"+next.ID+"/cancel", cookie, url.Values{})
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
	resp, body := f.browserGet(t, "/"+f.repo+"/runs/"+id, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Stop run") {
		t.Fatalf("running run page = %d:\n%s", resp.StatusCode, body)
	}

	resp, _ = f.browserPost(t, "/"+f.repo+"/runs/"+id+"/cancel", cookie,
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
	resp, body = f.browserGet(t, "/"+f.repo+"/runs/"+id, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Stopping") ||
		!strings.Contains(body, f.ownerID) || strings.Contains(body, "Stop run") {
		t.Fatalf("page while stopping = %d:\n%s", resp.StatusCode, body)
	}

	// The runner stops and reports. The exit code is nonzero because the process was
	// killed, and the page still says the run was canceled rather than failed.
	if ok, err := f.srv.Runs.Finish(id, f.ownerID, 1, now.Add(time.Minute)); err != nil || !ok {
		t.Fatalf("finish = %t, %v", ok, err)
	}
	resp, body = f.browserGet(t, "/"+f.repo+"/runs/"+id, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "canceled") ||
		!strings.Contains(body, "Stopped while running") || !strings.Contains(body, f.ownerID) {
		t.Fatalf("page after the stop = %d:\n%s", resp.StatusCode, body)
	}
}

// Run status is live, not a snapshot: the overview's recent runs and the runs tab
// are regions their own polls replace in place, and a refocus asks for the same
// rows immediately. The runs tab shows one clock per job, so a queued job's wait
// is not drawn beside a run time that does not exist yet.
func TestRunListsRefreshInPlace(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	now := time.Now().UTC()
	queued := runs.Run{
		ID: "01M5R8XR12EZ5WYJDM0F1928D1", Repo: f.repo, Ref: "refs/heads/main",
		Branch: "main", SHA: strings.Repeat("a", 40), Workflow: ".vole/workflows/ci.yaml",
		WorkflowSHA: "bbbb", Job: "test", Status: runs.StatusQueued, Created: now,
		Network: "bridge",
		Steps:   []runs.Step{{Name: "build", Run: "go build ./...", Timeout: "1m0s"}},
	}
	if _, err := f.srv.Runs.Enqueue(queued, []string{"linux"}); err != nil {
		t.Fatal(err)
	}

	_, overview := f.get("/" + f.repo)
	for _, want := range []string{
		`id="overview-runs"`, `data-live`, `hx-get="/` + f.repo + `/overview/runs"`,
		`hx-trigger="every 30s, vole-refresh from:body"`, `id="overview-runs-body"`,
	} {
		if !strings.Contains(overview, want) {
			t.Fatalf("the overview's recent runs are not a live region (%q missing):\n%s", want, overview)
		}
	}
	resp, fragment := f.htmxGet(t, "/"+f.repo+"/overview/runs", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(fragment, "<!doctype html>") {
		t.Fatalf("overview runs fragment = %d:\n%s", resp.StatusCode, fragment)
	}
	for _, want := range []string{`class="status queued"`, "waiting", "data-clock-from"} {
		if !strings.Contains(fragment, want) {
			t.Fatalf("the overview poll does not answer with the live rows (%q missing):\n%s", want, fragment)
		}
	}

	_, runsPage := f.get("/" + f.repo + "/runs")
	for _, want := range []string{
		`id="runs-live"`, `data-live`, `hx-get="/` + f.repo + `/runs/live"`,
		`hx-trigger="every 30s, vole-refresh from:body"`, `id="runs-list"`, `<th>Time</th>`,
	} {
		if !strings.Contains(runsPage, want) {
			t.Fatalf("the runs tab is not a live region (%q missing):\n%s", want, runsPage)
		}
	}
	if strings.Contains(runsPage, "<th>Duration</th>") || strings.Contains(runsPage, "<th>Queued</th>") {
		t.Fatalf("the runs tab still shows a queue time and a run time side by side:\n%s", runsPage)
	}

	resp, list := f.htmxGet(t, "/"+f.repo+"/runs/live", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(list, "<!doctype html>") {
		t.Fatalf("runs live fragment = %d:\n%s", resp.StatusCode, list)
	}
	for _, want := range []string{`class="chips"`, `class="status queued"`, "waiting"} {
		if !strings.Contains(list, want) {
			t.Fatalf("the runs poll does not answer with the list (%q missing):\n%s", want, list)
		}
	}

	// The filter travels with the poll: a reader on the running tab is not
	// handed the queued job when a tick comes in.
	resp, filtered := f.htmxGet(t, "/"+f.repo+"/runs/live?state=running", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(filtered, `class="status queued"`) ||
		!strings.Contains(filtered, "No running runs.") {
		t.Fatalf("the filtered runs poll = %d:\n%s", resp.StatusCode, filtered)
	}
}

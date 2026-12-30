package web

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/repo"
)

// TestRunsListRendersEveryRow guards the list against a template that names a field
// the run no longer has. html/template stops at the first execution error and keeps
// what it already wrote, so a bad column used to leave a page that looked complete
// up to the first run and silently hid every run after it.
//
// The real template set is used, with an empty repository store so the header's
// nav falls back to its defaults. A map stands in for the page view because the
// shell reads fields this test does not care about; a missing key renders as zero
// where a missing struct field would fail.
func TestRunsListRendersEveryRow(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)

	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	data := map[string]any{
		"Page": Page{RepoName: "demo"},
		"Name": "demo", "State": "", "Total": 148,
		"Queued": 3, "Running": 2, "Success": 140, "Failed": 2, "ErrorCount": 1, "Canceled": 0,
		"CanAdmin": false, "CloneURL": "https://example.test/demo.git", "SSHURL": "ssh://git@example.test/demo.git", "Site": "",
		"Runs": []*runs.Run{
			{ID: "first", Job: "build", JobName: "Build", Workflow: "ci.yaml", WorkflowName: "Verify", Branch: "main", SHA: "1111111111", Trigger: "push", TriggerAction: "pushed", Status: runs.StatusSuccess, Attempts: 1, Created: now, Started: now, Finished: now.Add(time.Second), HasLog: true},
			{ID: "second", Job: "verify", JobName: "verify", Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main", SHA: "2222222222", Trigger: "change_request", TriggerAction: "opened", Status: runs.StatusSuccess, Attempts: 1, Created: now, Started: now, Finished: now.Add(time.Second)},
		},
		"Pager": newPager(148, listPageSize, 2, func(n int) string {
			return fmt.Sprintf("/demo/runs?page=%d", n)
		}),
		"LiveURL": "/demo/runs/live?page=2",
	}

	var out strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&out, "runs", data); err != nil {
		t.Fatalf("runs template: %v", err)
	}
	body := out.String()
	for _, id := range []string{"first", "second"} {
		if !strings.Contains(body, "/runs/"+id) {
			t.Fatalf("the runs list dropped %s:\n%s", id, body)
		}
	}
	if !strings.Contains(body, `/runs/first/log`) {
		t.Fatal("a run with a log should link to it")
	}
	if strings.Contains(body, `/runs/second/log`) {
		t.Fatal("a run without a log should not link to one")
	}
	for _, want := range []string{"pushed to main", "opened change", "Verify"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the runs list does not show what started the run (%q):\n%s", want, body)
		}
	}
	for _, want := range []string{
		"Workflow runs for this repository",
		`All <span class="chip-count">148</span>`,
		`Queued <span class="chip-count">3</span>`,
		`Running <span class="chip-count">2</span>`,
		`Succeeded <span class="chip-count">140</span>`,
		`Failed <span class="chip-count">2</span>`,
		`Canceled <span class="chip-count">0</span>`,
		`Could not run <span class="chip-count">1</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the runs page does not show %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `verify</a> <span class="muted">verify</span>`) {
		t.Fatalf("the runs list repeats the job and workflow names:\n%s", body)
	}
	if !strings.Contains(body, "Showing 26–50 of 148") || !strings.Contains(body, "page 2 of 6") {
		t.Fatalf("the runs list did not render its pager:\n%s", body)
	}
	// The list is a live region: the poll refreshes the rows and the counts in
	// place, and the status and its one clock are the shared run row.
	for _, want := range []string{
		`id="runs-live"`, `data-live`, `hx-get="/demo/runs/live?page=2"`,
		`hx-trigger="every 30s, vole-refresh from:body"`, `id="runs-list"`, `<th>Time</th>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the runs list is not a live region (%q missing):\n%s", want, body)
		}
	}
	if strings.Contains(body, "<th>Duration</th>") || strings.Contains(body, "<th>Queued</th>") {
		t.Fatalf("the runs list still draws two clocks for one job:\n%s", body)
	}
}

// A count is not a message. The chrome draws Page.Error under the repository
// header, and the runs page carries a count of runs that could not run beside
// its other counts. A view field named Error shadows the embedded string and
// turns the count into a red banner on a page with nothing wrong with it, so
// this renders the real view: a map stands in for the page in the tests above,
// and a missing key renders as no banner whatever the view is called.
func TestTheRunsPageDoesNotDrawARunCountAsAFlash(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)

	view := runsListView{
		Page:       Page{Title: "demo · runs", RepoName: "demo"},
		Name:       "demo",
		Total:      447,
		Success:    382,
		Failed:     23,
		Canceled:   30,
		ErrorCount: 12,
	}

	var out strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&out, "runs", view); err != nil {
		t.Fatalf("runs template: %v", err)
	}
	body := out.String()
	if strings.Contains(body, `class="flash bad"`) {
		t.Fatalf("the runs page drew a flash for a run count:\n%s", body)
	}
	if !strings.Contains(body, `Could not run <span class="chip-count">12</span>`) {
		t.Fatalf("the chips do not count the runs that could not run:\n%s", body)
	}
}

// A run that never started is not a run that failed. The list and the run page both
// have to say which one it was, and the run page has to carry the runner's own
// reason: reading the log to discover that the machine, not the commit, broke is the
// thing this status exists to stop.
func TestARunThatNeverStartedSaysWhy(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)

	now := time.Date(2026, 11, 9, 2, 0, 0, 0, time.UTC)
	run := &runs.Run{
		ID: "01M6YY97B5V966TVRED4QA2643", Repo: "demo",
		Job: "verify", JobName: "verify", Workflow: "verify.yaml", WorkflowName: "verify",
		Branch: "main", SHA: "e6f0d8b947d985c8615e1172aef06cee8fd3729e",
		Status: runs.StatusError, Attempts: 2, Created: now, Started: now,
		Finished:       now.Add(time.Second),
		Failure:        runs.FailureSetup,
		FailureMessage: `building image-file "verify" exited 125`,
	}
	base := map[string]any{
		"Page": Page{RepoName: "demo"}, "Name": "demo",
		"CanAdmin": false, "CloneURL": "https://example.test/demo.git",
		"SSHURL": "ssh://git@example.test/demo.git", "Site": "",
	}

	list := map[string]any{}
	for k, v := range base {
		list[k] = v
	}
	list["State"] = ""
	list["Total"], list["Success"], list["Failed"], list["ErrorCount"] = 1, 0, 0, 1
	list["Runs"] = []*runs.Run{run}
	list["Pager"] = newPager(1, listPageSize, 1, func(n int) string { return "/demo/runs" })

	var listOut strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&listOut, "runs", list); err != nil {
		t.Fatalf("runs template: %v", err)
	}
	if body := listOut.String(); !strings.Contains(body, "could not run") {
		t.Fatalf("the list does not say the run never started:\n%s", body)
	}

	page := map[string]any{}
	for k, v := range base {
		page[k] = v
	}
	page["Run"] = run
	page["Duration"], page["Wait"] = time.Second, time.Second
	page["Steps"] = []runStepView{
		{Setup: true, Name: runs.SetupStepName, Status: "failed", Label: "could not set up",
			Duration: time.Second, LogURL: "/demo/runs/" + run.ID + "/log?attempt=2&setup=1"},
		{Number: 1, Name: "format", Status: "canceled", Label: "not run"},
	}
	page["Logs"] = []runs.LogRef{{Attempt: 2, Size: 96}}
	page["LogAttempt"] = 2
	page["HasLog"], page["Live"] = true, false

	var out strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&out, "run", page); err != nil {
		t.Fatalf("run template: %v", err)
	}
	body := out.String()
	for _, want := range []string{
		"could not run",
		`building image-file &#34;verify&#34; exited 125`,
		"never started",
		"The commit is not what failed",
		runs.SetupStepName,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the run page does not say %q:\n%s", want, body)
		}
	}
	// The clock card is a clock. The runner's reason belongs in the setup step that
	// stopped, where a reader looks for what the machine did, not beside the duration.
	start := strings.Index(body, `class="run-summary"`)
	end := strings.Index(body, `<h2 class="with-more">`)
	if start < 0 || end < start {
		t.Fatalf("the page has no summary or log section:\n%s", body)
	}
	if summary := body[start:end]; strings.Contains(summary, "building image-file") {
		t.Fatalf("the duration card still carries the runner's failure:\n%s", summary)
	}
	if !strings.Contains(body, `class="status error"`) {
		t.Fatal("a run that never started is not drawn as an error")
	}
}

// The setup step is the runner's own work, stored as step 0. It comes first in the
// page's list so a reader can see how long the machine took, and it opens its own
// byte range rather than consuming a workflow step's number.
func TestRunStepsCarriesTheSetupStep(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	run := &runs.Run{
		ID: "r", Repo: "demo", Attempts: 1, Status: runs.StatusSuccess,
		Steps: []runs.Step{{Name: "build"}},
	}
	rec := &runs.Record{
		Attempt: 1,
		Setup: &runs.StepResult{
			Name: runs.SetupStepName, Started: now, Finished: now.Add(2 * time.Second),
			LogOffset: 0, LogSize: 30,
		},
		Steps: []runs.StepResult{{
			Name: "build", Started: now.Add(2 * time.Second), Finished: now.Add(5 * time.Second),
			LogOffset: 30, LogSize: 20,
		}},
	}
	steps := runSteps(run, rec, nil, "demo")
	if len(steps) != 2 {
		t.Fatalf("runSteps = %+v, want setup and one step", steps)
	}
	setup, build := steps[0], steps[1]
	if !setup.Setup || setup.Name != runs.SetupStepName || setup.Duration != 2*time.Second {
		t.Fatalf("setup row = %+v", setup)
	}
	if setup.LogURL != "/demo/runs/r/log?attempt=1&setup=1" {
		t.Fatalf("setup log URL = %q", setup.LogURL)
	}
	if build.Setup || build.Number != 1 || build.Name != "build" || build.Duration != 3*time.Second {
		t.Fatalf("first workflow step = %+v", build)
	}
	if build.LogURL != "/demo/runs/r/log?attempt=1&step=1" {
		t.Fatalf("workflow step log URL = %q", build.LogURL)
	}
	// A successful run opens on its first workflow step, not on the image build
	// that preceded it. A failed setup is still the row a reader should land on.
	if got := defaultStepLogURL(steps, "demo", run.ID, 1, true); got != build.LogURL {
		t.Fatalf("default log URL = %q, want the first workflow step", got)
	}
	failed := steps
	failed[0].Status, failed[0].Label = "failed", "could not set up"
	if got := defaultStepLogURL(failed, "demo", run.ID, 1, true); got != setup.LogURL {
		t.Fatalf("default log URL = %q, want the failed setup", got)
	}
}

// The timing line says what each time is. A duration beside an age with no words
// between them reads as two unexplained numbers, and only a waiting or running
// duration should carry the live clock that app.js advances.

// The run page's own summary should keep moving too: a queued or running job is
// exactly the case where a reader is watching the clock. A finished duration is
// fixed, so it should not carry a live marker.
func TestRunPageLetsLiveTimersTick(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)
	now := time.Now().UTC()
	render := func(t *testing.T, run *runs.Run) string {
		t.Helper()
		page := map[string]any{
			"Page": Page{RepoName: "demo"}, "Name": "demo",
			"CanAdmin": false, "CloneURL": "https://example.test/demo.git",
			"SSHURL": "ssh://git@example.test/demo.git", "Site": "",
			"Run": run, "Duration": run.Duration(), "Wait": run.Wait(),
			"Steps": []runStepView{}, "Logs": []runs.LogRef{{Attempt: 1, Size: 1}},
			"LogAttempt": 1, "HasLog": true, "Live": run.Status == runs.StatusRunning,
			"Refresh":     run.Status == runs.StatusRunning || run.Status == runs.StatusQueued,
			"LiveURL":     "/demo/runs/" + run.ID + "/live",
			"LiveVersion": "version-1",
			"LogsVersion": "logs-1",
		}
		var out strings.Builder
		if err := w.Tmpl.ExecuteTemplate(&out, "run", page); err != nil {
			t.Fatalf("run template: %v", err)
		}
		return out.String()
	}

	created := now.Add(-2 * time.Hour)
	started := now.Add(-3 * time.Minute)
	finished := now.Add(-time.Minute)

	t.Run("queued", func(t *testing.T) {
		body := render(t, &runs.Run{
			ID: "queued", Repo: "demo", Job: "verify", JobName: "verify",
			Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main",
			Status: runs.StatusQueued, Attempts: 1, Created: now.Add(-5 * time.Minute),
		})
		if !strings.Contains(body, fmt.Sprintf(`data-clock-from="%d"`, now.Add(-5*time.Minute).Unix())) {
			t.Fatalf("the queued run page does not carry a live clock:\n%s", body)
		}
		// A queued page has no step to tail, so its poll is the only thing that
		// notices the runner picking the job up.
		if !strings.Contains(body, `data-live-url="/demo/runs/queued/live"`) {
			t.Fatalf("the queued run page does not carry its live poll:\n%s", body)
		}
	})

	t.Run("running", func(t *testing.T) {
		body := render(t, &runs.Run{
			ID: "running", Repo: "demo", Job: "verify", JobName: "verify",
			Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main",
			Status: runs.StatusRunning, Attempts: 1, Created: created, Started: started,
		})
		if !strings.Contains(body, fmt.Sprintf(`data-clock-from="%d"`, started.Unix())) {
			t.Fatalf("the running run page does not carry a live duration:\n%s", body)
		}
		if strings.Contains(body, fmt.Sprintf(`data-clock-from="%d"`, created.Unix())) {
			t.Fatalf("the finished queue wait is still drawn as live:\n%s", body)
		}
		if !strings.Contains(body, `running<span class="live-only"> now</span>`) {
			t.Fatalf("the running run page does not say it is running now while it is live:\n%s", body)
		}
		if !strings.Contains(body, "data-live-run") {
			t.Fatalf("the running run page does not keep itself current:\n%s", body)
		}
		for _, want := range []string{
			`data-live-url="/demo/runs/running/live"`,
			`data-live-version="version-1"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("the running run page does not carry its live poll (%q):\n%s", want, body)
			}
		}
	})

	t.Run("retrying", func(t *testing.T) {
		body := render(t, &runs.Run{
			ID: "retrying", Repo: "demo", Job: "notify", JobName: "notify",
			Workflow: "notify.yaml", WorkflowName: "notify", Branch: "main",
			Status: runs.StatusQueued, Attempts: 1, Created: created, Started: started,
			Finished: now, RetryMaxAttempts: 3, RetryBackoff: 30 * time.Second,
			NextAttemptAt: now.Add(30 * time.Second),
		})
		for _, want := range []string{
			"attempt 1 failed; retrying at",
			"retries: up to 3 attempts, backoff 30s",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("the retrying run page does not contain %q:\n%s", want, body)
			}
		}
		if strings.Contains(body, "running<span class=\"live-only\"> now</span>") {
			t.Fatalf("a queued retry is drawn as running:\n%s", body)
		}
	})

	t.Run("finished", func(t *testing.T) {
		body := render(t, &runs.Run{
			ID: "finished", Repo: "demo", Job: "verify", JobName: "verify",
			Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main",
			Status: runs.StatusSuccess, Attempts: 1, Created: created, Started: started, Finished: finished,
		})
		if strings.Contains(body, "data-clock-from") {
			t.Fatalf("a finished run still carries a live clock:\n%s", body)
		}
		if strings.Contains(body, "data-live-run") {
			t.Fatalf("a finished run page still polls for a status that cannot change:\n%s", body)
		}
		if strings.Contains(body, "data-live-url") || strings.Contains(body, "data-live-version") {
			t.Fatalf("a finished run page still carries a live poll:\n%s", body)
		}
		if !strings.Contains(body, fmt.Sprintf(`data-since="%d"`, finished.Unix())) {
			t.Fatalf("the finished age does not carry a live marker:\n%s", body)
		}
	})
}

// A queued run has no log yet, but it does have a plan. The page draws the step
// rows it is waiting on, so the runner picking the job up is a state change on
// rows the page already has rather than a card appearing under the reader.
func TestQueuedRunShowsTheStepsItWaitsFor(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)
	now := time.Now().UTC()
	run := &runs.Run{
		ID: "r", Repo: "demo", Job: "verify", JobName: "verify",
		Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main",
		Status: runs.StatusQueued, Attempts: 1, Created: now,
	}
	page := map[string]any{
		"Page": Page{RepoName: "demo"}, "Name": "demo", "Run": run,
		"Duration": run.Duration(), "Wait": run.Wait(),
		"Steps": []runStepView{
			{Number: 1, Name: "build", Status: "queued", Label: "queued"},
			{Number: 2, Name: "test", Status: "queued", Label: "queued"},
		},
		"Logs": []runs.LogRef{}, "LogAttempt": 0, "HasLog": false,
		"Live": false, "Refresh": true,
		"LiveURL": "/demo/runs/r/live", "LiveVersion": "v1", "LogsVersion": "l1",
	}
	var out strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&out, "run", page); err != nil {
		t.Fatalf("run template: %v", err)
	}
	body := out.String()
	for _, want := range []string{
		`<details class="run-log" id="step-1"`,
		`<details class="run-log" id="step-2"`,
		`id="step-1-state"`,
		`id="step-1-body"`,
		`id="run-log-download"`,
		"Waiting for a runner.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the queued run page does not contain %q:\n%s", want, body)
		}
	}
	// Nothing to download and nothing to open yet: the row is the plan, not a log.
	for _, unwanted := range []string{"Download full log", ` data-live-step-log`} {
		if strings.Contains(body, unwanted) {
			t.Errorf("the queued run page already has %q:\n%s", unwanted, body)
		}
	}
}

// A finished run stacks each step as a collapsible log. The step a reader should
// land on opens and loads itself, and every other step loads its own byte range
// the first time it is opened.
func TestFinishedRunUsesStepAccordion(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)
	now := time.Now().UTC()
	steps := []runStepView{
		{Number: 1, Name: "format", Status: "success", Label: "ok", Duration: time.Second, LogURL: "/demo/runs/r/log?attempt=1&step=1"},
		{Number: 2, Name: "test", Status: "failed", Label: "exit 1", Duration: 2 * time.Second, LogURL: "/demo/runs/r/log?attempt=1&step=2"},
		{Number: 3, Name: "deploy", Status: "canceled", Label: "not run"},
	}
	run := &runs.Run{
		ID: "r", Repo: "demo", Job: "verify", JobName: "verify",
		Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main",
		Status: runs.StatusFailed, Attempts: 1, Created: now, Started: now, Finished: now.Add(3 * time.Second),
		Platform: "linux", Architecture: "amd64",
		OS: "linux", Arch: "amd64", Image: "verify", Runtime: "paca", Network: "bridge",
	}
	page := map[string]any{
		"Page": Page{RepoName: "demo"}, "Name": "demo",
		"CanAdmin": false, "CloneURL": "https://example.test/demo.git",
		"SSHURL": "ssh://git@example.test/demo.git", "Site": "",
		"Run": run, "Duration": run.Duration(), "Wait": run.Wait(),
		"Steps": steps, "DefaultLogURL": steps[1].LogURL,
		"Logs":       []runs.LogRef{{Attempt: 1, Size: 96}},
		"LogAttempt": 1, "HasLog": true, "Live": false,
	}
	var out strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&out, "run", page); err != nil {
		t.Fatalf("run template: %v", err)
	}
	body := out.String()
	if !strings.Contains(body, "via paca") {
		t.Errorf("the environment card does not name the runtime:\n%s", body)
	}
	if !strings.Contains(body, "linux/amd64") || !strings.Contains(body, "built on linux/amd64") {
		t.Errorf("the environment card does not name the requested and actual guest:\n%s", body)
	}
	if strings.Contains(body, "network bridge") {
		t.Errorf("the environment card still names the network:\n%s", body)
	}
	for _, want := range []string{
		`class="run-log run-step-log"`,
		`hx-target="find pre"`,
		`hx-swap="textContent"`,
		fmt.Sprintf(`hx-get="%s"`, strings.ReplaceAll(steps[1].LogURL, "&", "&amp;")),
		`hx-trigger="load once"`,
		`hx-trigger="toggle once"`,
		"Not run.",
		"test",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the finished run accordion does not contain %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, fmt.Sprintf(`hx-get="%s" hx-trigger="load once" hx-target="find pre" hx-swap="textContent" open>`, strings.ReplaceAll(steps[1].LogURL, "&", "&amp;"))) {
		t.Errorf("the failure step is not the one opened on load:\n%s", body)
	}
	if strings.Contains(body, "run-log-steps") || strings.Contains(body, "data-log-step") {
		t.Errorf("the finished run still draws steps as tabs:\n%s", body)
	}
}

// The run summary keeps the clocks and platform visible and puts the source and
// pinned execution provenance into disclosures that start collapsed. Each
// provenance field gets its own labelled row, so long image references and
// digests are not buried in one paragraph, and a run that never started reports
// its queue wait as finished rather than "so far".
func TestRunSummarySeparatesMetricsFromProvenance(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)
	now := time.Now().UTC()
	run := &runs.Run{
		ID: "r", Repo: "demo", Job: "agent", JobName: "Run the agent",
		Workflow: ".vole/workflows/agent.yaml", WorkflowName: "Agent",
		Branch: "main", SHA: "e57bdb5d1234567890abcdef1234567890abcdef",
		Status: runs.StatusCanceled, Attempts: 1, Created: now.Add(-5 * time.Second), Finished: now,
		Platform: "linux", Architecture: "amd64", OS: "linux", Arch: "amd64", Runtime: "paca",
		ImageRepo: "lemmings", ImagePath: ".vole/images/agent.yaml", ImageRef: "099beff",
		ImageSHA:    "535865",
		LibraryRepo: "lemmings", LibraryPath: ".vole/jobs/agent.yaml", LibraryRef: "099beff",
		LibraryWorkflowSHA: "aca1b8", LibraryWorkflowDigest: "5930c1", LibraryDigest: "e5875f",
		SecretSources:    map[string]string{"DEPLOY_KEY": "PROD_DEPLOY_KEY"},
		Bot:              "rodent-coder",
		ConcurrencyGroup: "entity=abc;workflow=.vole/workflows/agent.yaml",
		ConcurrencyScope: "workflow", ConcurrencyPolicy: "latest",
	}
	page := map[string]any{
		"Page": Page{RepoName: "demo"}, "Name": "demo",
		"CanAdmin": false, "CloneURL": "https://example.test/demo.git",
		"SSHURL": "ssh://git@example.test/demo.git", "Site": "",
		"Run": run, "Duration": run.Duration(), "Wait": run.Wait(),
		"Steps": []runStepView{}, "Logs": []runs.LogRef{},
		"LogAttempt": 1, "HasLog": false, "Live": false,
	}
	var out strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&out, "run", page); err != nil {
		t.Fatalf("run template: %v", err)
	}
	body := out.String()
	for _, want := range []string{
		`class="run-metrics"`,
		`<summary class="run-detail-heading">`,
		`<details class="run-detail-section" id="run-detail-source">`,
		`<details class="run-detail-section" id="run-detail-execution">`,
		`<span>Source</span>`,
		`<span>Execution</span>`,
		`<dt class="run-detail-label">Image</dt>`,
		`<dt class="run-detail-label">Digest</dt>`,
		`<dt class="run-detail-label">Job definition</dt>`,
		`<dt class="run-detail-label">Blob</dt>`,
		`<dt class="run-detail-label">Files</dt>`,
		`<dt class="run-detail-label">Secrets</dt>`,
		"lemmings:.vole/images/agent.yaml@099beff",
		"DEPLOY_KEY", "PROD_DEPLOY_KEY",
		"while queued",
		"acted as <strong>rodent-coder</strong>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the grouped run summary does not contain %q:\n%s", want, body)
		}
	}
	start := strings.Index(body, `class="run-summary"`)
	end := strings.Index(body, `<h2 class="with-more">`)
	if start < 0 || end < start {
		t.Fatalf("the page has no summary or log section:\n%s", body)
	}
	if summary := body[start:end]; strings.Contains(summary, "so far") {
		t.Fatalf("a finished queue wait is still drawn as live:\n%s", summary)
	}
	if strings.Contains(body, `<details class="run-detail-section" open`) {
		t.Fatalf("a provenance section is open by default:\n%s", body)
	}
	if got := strings.Count(body, `<details class="run-detail-section" id="run-detail-`); got != 2 {
		t.Fatalf("expected collapsed Source and Execution disclosures, got %d:\n%s", got, body)
	}
}

// A live poll swaps the summary in place, so the provenance disclosures need
// stable ids and app.js must carry their open state across the swap.
func TestRunDetailsPreserveOpenStateAcrossLiveSwap(t *testing.T) {
	t.Parallel()
	app, err := fs.ReadFile(staticFS, "static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	source := string(app)
	for _, want := range []string{
		"details.run-log[id], details.run-detail-section[id]",
		"htmx:beforeSwap",
		"htmx:afterSettle",
	} {
		if !strings.Contains(source, want) {
			t.Errorf("app.js does not preserve run detail open state (%q)", want)
		}
	}
}

// A record written before runs captured per-step ranges has nothing to put in the
// accordion. The page still has the attempt log, so it shows that one pane rather
// than a stack of empty steps.
func TestFinishedRunWithoutStepRangesFallsBackToFullLog(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)
	now := time.Now().UTC()
	run := &runs.Run{
		ID: "r", Repo: "demo", Job: "verify", JobName: "verify",
		Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main",
		Status: runs.StatusSuccess, Attempts: 1, Created: now, Started: now, Finished: now,
	}
	page := map[string]any{
		"Page": Page{RepoName: "demo"}, "Name": "demo",
		"CanAdmin": false, "CloneURL": "https://example.test/demo.git",
		"SSHURL": "ssh://git@example.test/demo.git", "Site": "",
		"Run": run, "Duration": run.Duration(), "Wait": run.Wait(),
		"Steps":      []runStepView{{Number: 1, Name: "say hello", Status: "canceled", Label: "not run"}},
		"FullLogURL": "/demo/runs/r/log?attempt=1",
		"Logs":       []runs.LogRef{{Attempt: 1, Size: 96}},
		"LogAttempt": 1, "HasLog": true, "Live": false,
	}
	var out strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&out, "run", page); err != nil {
		t.Fatalf("run template: %v", err)
	}
	body := out.String()
	for _, want := range []string{
		`hx-get="/demo/runs/r/log?attempt=1"`,
		`hx-trigger="load once"`,
		"Job output",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the fallback log pane does not contain %q:\n%s", want, body)
		}
	}
}

// A running attempt tails the running step's own accordion entry. There is no
// separate job-output pane repeating every step, and the running step must not
// also be fetched by htmx.
func TestLiveRunTailsTheRunningStep(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)
	now := time.Now().UTC()
	started := now.Add(-2 * time.Second)
	steps := []runStepView{
		{Number: 1, Name: "build", Status: runs.StatusRunning, Label: "running",
			Duration: 2 * time.Second, Started: started, LogOffset: 148,
			LogURL: "/demo/runs/r/log?attempt=1&step=1"},
		{Number: 2, Name: "test", Status: "pending", Label: "waiting"},
	}
	run := &runs.Run{
		ID: "r", Repo: "demo", Job: "verify", JobName: "verify",
		Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main",
		Status: runs.StatusRunning, Attempts: 1, Created: now, Started: started,
	}
	page := map[string]any{
		"Page": Page{RepoName: "demo"}, "Name": "demo",
		"CanAdmin": false, "CloneURL": "https://example.test/demo.git",
		"SSHURL": "ssh://git@example.test/demo.git", "Site": "",
		"Run": run, "Duration": run.Duration(), "Wait": run.Wait(),
		"Steps": steps, "DefaultLogURL": steps[0].LogURL,
		"Logs": []runs.LogRef{}, "LogAttempt": 1, "HasLog": true, "Live": true,
		"Refresh": true, "LiveURL": "/demo/runs/r/live", "LiveVersion": "version-1",
		"LogsVersion": "logs-1",
	}
	var out strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&out, "run", page); err != nil {
		t.Fatalf("run template: %v", err)
	}
	body := out.String()
	for _, want := range []string{
		"data-live-run",
		`data-live-url="/demo/runs/r/live"`,
		`data-live-version="version-1"`,
		"data-live-step-log",
		`data-log-url="/demo/runs/r/log?attempt=1&amp;step=1"`,
		`data-log-offset="148"`,
		`class="run-log run-step-log" id="step-1"`,
		fmt.Sprintf(`data-clock-from="%d"`, started.Unix()),
		"Waiting for this step.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the live run page does not contain %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{
		"data-log-stream",
		"Job output",
		`hx-get="/demo/runs/r/log?attempt=1&amp;step=1"`,
		"run-log-steps",
		"data-log-step",
	} {
		if strings.Contains(body, unwanted) {
			t.Errorf("the live run page still contains %q:\n%s", unwanted, body)
		}
	}
}

// A live step's range starts partway into the attempt log, and the page's tail
// counter has to start there: the log endpoint reads ?after= as an absolute
// offset, so a viewer that starts at zero replays the step's opening bytes.
func TestRunStepsKeepsTheLiveStepOffset(t *testing.T) {
	t.Parallel()
	run := &runs.Run{
		ID: "r", Repo: "demo", Attempts: 1, Status: runs.StatusRunning,
		Steps: []runs.Step{{Name: "build"}},
	}
	steps := runSteps(run, nil, []runs.StepEvent{{
		Attempt: 1, Number: 1, Name: "build", Status: runs.StatusRunning, LogOffset: 321,
	}}, "demo")
	if len(steps) != 1 {
		t.Fatalf("runSteps = %+v, want one step", steps)
	}
	if steps[0].LogOffset != 321 {
		t.Fatalf("live step offset = %d, want the event's 321", steps[0].LogOffset)
	}
	if steps[0].LogURL != "/demo/runs/r/log?attempt=1&step=1" {
		t.Fatalf("live step log URL = %q", steps[0].LogURL)
	}
}

// The poll compares the version the page was drawn from with the run's current
// one. It has to move when a reload would draw something different, and stay put
// when only the clock moved, or the fix for the reload loop would be a page that
// quietly stopped following the run.
func TestRunLiveVersionFollowsTheRunNotTheClock(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	run := runs.Run{ID: "r", Repo: "demo", Status: runs.StatusRunning, Attempts: 1, Started: now}
	running := func() []runStepView {
		return []runStepView{{
			Number: 1, Name: "build", Status: runs.StatusRunning, Label: "running",
			Started: now, LogURL: "/demo/runs/r/log?attempt=1&step=1", LogOffset: 10,
		}}
	}
	log := []runs.LogRef{{Attempt: 1, Size: 10}}
	base := runLiveVersion(&run, running(), log)

	ticking := running()
	ticking[0].Duration = 41 * time.Second
	if got := runLiveVersion(&run, ticking, log); got != base {
		t.Fatal("a duration the page ticks changed the version; the page would keep reloading")
	}

	finishedStep := running()
	finishedStep[0].Status, finishedStep[0].Label = runs.StatusSuccess, "ok"
	if got := runLiveVersion(&run, finishedStep, log); got == base {
		t.Fatal("a finished step did not change the version; the page would not follow it")
	}

	nextStep := append(running(), runStepView{Number: 2, Name: "test", Status: "pending", Label: "waiting"})
	if got := runLiveVersion(&run, nextStep, log); got == base {
		t.Fatal("a new step row did not change the version")
	}

	withEnv := run
	withEnv.OS, withEnv.Arch, withEnv.Runtime = "linux", "amd64", "paca"
	if got := runLiveVersion(&withEnv, running(), log); got == base {
		t.Fatal("the runner reporting its environment did not change the version")
	}

	stopping := run
	stopping.CancelRequested = true
	if got := runLiveVersion(&stopping, running(), log); got == base {
		t.Fatal("a stop request did not change the version")
	}

	done := run
	done.Status = runs.StatusSuccess
	if got := runLiveVersion(&done, running(), log); got == base {
		t.Fatal("the run ending did not change the version")
	}

	// The log bar names an attempt, not its size. A size moves while a step
	// streams, and reloading for it would be the refresh loop again.
	if got := runLiveVersion(&run, running(), []runs.LogRef{{Attempt: 1, Size: 10}}); got != base {
		t.Fatal("a growing log size changed the version")
	}
	if got := runLiveVersion(&run, running(), []runs.LogRef{{Attempt: 1}, {Attempt: 2}}); got == base {
		t.Fatal("a second attempt did not change the version")
	}
}

// The timing line under a job is one clock, not two. Which number it is follows
// the phase: a queued job's wait, a running job's run time, and a finished job's
// total. Only a waiting or running value carries the live clock app.js advances.
func TestRunTimesShowOneClock(t *testing.T) {
	w := newTestWeb(t)
	now := time.Now().UTC()
	created := now.Add(-2 * time.Hour)
	started := now.Add(-3 * time.Minute)
	finished := now.Add(-time.Minute)

	cases := []struct {
		name    string
		run     runs.Run
		want    []string
		notWant []string
	}{
		{
			name:    "queued",
			run:     runs.Run{Created: now.Add(-5 * time.Minute)},
			want:    []string{"waiting", fmt.Sprintf(`data-clock-from="%d"`, now.Add(-5*time.Minute).Unix())},
			notWant: []string{"data-since", "running", "took", "waited"},
		},
		{
			name:    "running",
			run:     runs.Run{Created: created, Started: started},
			want:    []string{"running", fmt.Sprintf(`data-clock-from="%d"`, started.Unix())},
			notWant: []string{"data-since", "waiting", "took", "waited"},
		},
		{
			name:    "finished",
			run:     runs.Run{Created: created, Started: started, Finished: finished},
			want:    []string{"total 1h 59m"},
			notWant: []string{"data-clock-from", "data-since", "waiting", "running", "waited", "took"},
		},
		{
			name:    "canceled while queued",
			run:     runs.Run{Created: created, Finished: finished},
			want:    []string{"waited"},
			notWant: []string{"data-clock-from", "data-since", "waiting", "running", "took", "total"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if err := w.Tmpl.ExecuteTemplate(&out, "run_times", &tc.run); err != nil {
				t.Fatalf("run_times template: %v", err)
			}
			body := out.String()
			if got := strings.Count(body, `class="side-time"`); got != 1 {
				t.Errorf("the timing line shows %d clocks, want 1:\n%s", got, body)
			}
			for _, want := range tc.want {
				if !strings.Contains(body, want) {
					t.Errorf("the timing line does not contain %q:\n%s", want, body)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(body, notWant) {
					t.Errorf("the timing line contains %q:\n%s", notWant, body)
				}
			}
		})
	}
}

func TestRunStatusLabelNamesTheOneStoredValueThatNeedsWords(t *testing.T) {
	t.Parallel()
	if got := runStatusLabel(runs.StatusError); got != "could not run" {
		t.Fatalf("runStatusLabel(error) = %q", got)
	}
	for _, status := range []string{runs.StatusQueued, runs.StatusRunning, runs.StatusSuccess, runs.StatusFailed, runs.StatusCanceled} {
		if got := runStatusLabel(status); got != status {
			t.Fatalf("runStatusLabel(%q) = %q, want the stored value", status, got)
		}
	}
}

// The head and summary are swapped by htmx. The page must carry one poll for
// them, and the logs and artifacts must be separate elements so a status-only
// answer does not replace an open step's output.
func TestRunPagePollsTheHeadAndSummary(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)
	now := time.Now().UTC()
	run := &runs.Run{
		ID: "r", Repo: "demo", Job: "verify", JobName: "verify",
		Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main",
		Status: runs.StatusRunning, Attempts: 1, Created: now, Started: now,
	}
	page := map[string]any{
		"Page": Page{RepoName: "demo"}, "Name": "demo",
		"CanAdmin": false, "CloneURL": "https://example.test/demo.git",
		"SSHURL": "ssh://git@example.test/demo.git", "Site": "",
		"Run": run, "Duration": run.Duration(), "Wait": run.Wait(),
		"Steps": []runStepView{}, "Logs": []runs.LogRef{},
		"LogAttempt": 1, "HasLog": true, "Live": true, "Refresh": true,
		"LiveURL": "/demo/runs/r/live", "LiveVersion": "v1", "LogsVersion": "l1",
	}
	var out strings.Builder
	if err := w.Tmpl.ExecuteTemplate(&out, "run", page); err != nil {
		t.Fatalf("run template: %v", err)
	}
	body := out.String()
	for _, want := range []string{
		`id="run-live-body"`,
		`hx-get="/demo/runs/r/live?version=v1&amp;logs=l1&amp;attempt=1"`,
		`hx-trigger="every 3s, vole-refresh from:body"`,
		`hx-target="this"`,
		`hx-swap="outerHTML"`,
		`hx-sync="this:replace"`,
		`id="run-logs"`,
		`id="run-artifacts"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the live run page does not contain %q:\n%s", want, body)
		}
	}
}

// The htmx answer is the head and summary, not the document. A logs version that
// moved brings the logs answer and the artifacts out of band. Summary-only work
// leaves the reader's steps alone; a logs answer patches the rows the page has
// rather than rebuilding them, and only a new attempt replaces the section.
func TestRunLiveFragmentSwapsOnlyMovedSections(t *testing.T) {
	w := newTestWeb(t)
	w.Repos = repo.New(t.TempDir(), "vole-under-test", nil)
	now := time.Now().UTC()
	run := &runs.Run{
		ID: "r", Repo: "demo", Job: "verify", JobName: "verify",
		Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main",
		Status: runs.StatusRunning, Attempts: 1, Created: now, Started: now,
	}
	page := map[string]any{
		"Page": Page{RepoName: "demo"}, "Name": "demo", "Run": run,
		"Duration": run.Duration(), "Wait": run.Wait(),
		"Steps": []runStepView{
			{Number: 1, Name: "build", Status: "success", Label: "ok",
				Duration: time.Second, LogOffset: 10,
				LogURL: "/demo/runs/r/log?attempt=1&step=1"},
			{Number: 2, Name: "test", Status: runs.StatusRunning, Label: "running",
				Started: now, LogOffset: 30,
				LogURL: "/demo/runs/r/log?attempt=1&step=2"},
		},
		"Logs": []runs.LogRef{}, "DefaultLogURL": "/demo/runs/r/log?attempt=1&step=2",
		"LogAttempt": 1, "HasLog": true, "Live": true, "Refresh": true,
		"LiveURL": "/demo/runs/r/live", "LiveVersion": "v2", "LogsVersion": "l2",
	}
	render := func(t *testing.T, swapLogs, replaceLogs bool) string {
		t.Helper()
		page["SwapLogs"], page["ReplaceLogs"] = swapLogs, replaceLogs
		var out strings.Builder
		if err := w.Tmpl.ExecuteTemplate(&out, "run_live", page); err != nil {
			t.Fatalf("run_live template: %v", err)
		}
		return out.String()
	}

	body := render(t, false, false)
	for _, want := range []string{
		`id="run-live-body"`,
		`hx-get="/demo/runs/r/live?version=v2&amp;logs=l2&amp;attempt=1"`,
		`id="run-artifacts" hx-swap-oob="outerHTML"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the summary answer does not contain %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `id="run-logs" hx-swap-oob`) {
		t.Errorf("a summary-only answer replaced the reader's logs:\n%s", body)
	}
	if strings.Contains(body, "<!doctype html>") || strings.Contains(body, `class="topbar"`) {
		t.Errorf("the live answer returned the whole document:\n%s", body)
	}

	// A moved logs version patches what the reader is looking at: the state of
	// each row, the download link, and the pane of the step that is running now.
	// No step row is rebuilt, so an open step keeps its output and its place.
	body = render(t, true, false)
	for _, want := range []string{
		`<span class="run-step-state" id="step-1-state" hx-swap-oob="outerHTML">`,
		`<span class="run-step-state" id="step-2-state" hx-swap-oob="outerHTML">`,
		`<div class="run-log-body" id="step-2-body" hx-swap-oob="outerHTML">`,
		`data-live-step-log`,
		`data-log-url="/demo/runs/r/log?attempt=1&amp;step=2"`,
		`id="run-log-download" hx-swap-oob="outerHTML"`,
		`id="run-artifacts" hx-swap-oob="outerHTML"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the logs patch does not contain %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{
		`id="run-logs" hx-swap-oob`,
		`<details class="run-log`,
		`id="step-1-body"`,
		`hx-get="/demo/runs/r/log?attempt=1&amp;step=1"`,
	} {
		if strings.Contains(body, unwanted) {
			t.Errorf("the logs patch rebuilt a row (%q):\n%s", unwanted, body)
		}
	}

	// A client whose rows came from another attempt cannot be patched: its rows
	// and ranges are not this log's, so it gets the section itself.
	body = render(t, true, true)
	for _, want := range []string{
		`id="run-logs" hx-swap-oob="outerHTML"`,
		`<details class="run-log run-step-log" id="step-1"`,
		`id="run-artifacts" hx-swap-oob="outerHTML"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the replacement answer does not contain %q:\n%s", want, body)
		}
	}
}

// The logs version covers the attempt bar and the step rows, not the summary
// facts. A stop request or the runner reporting its environment must not make
// the page refetch an open step's output, while a step moving must.
func TestRunLogsVersionIgnoresSummaryOnlyChanges(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	run := runs.Run{ID: "r", Repo: "demo", Status: runs.StatusRunning, Attempts: 1, Started: now}
	steps := []runStepView{
		{Number: 1, Name: "build", Status: runs.StatusRunning, Label: "running",
			Started: now, LogURL: "/demo/runs/r/log?attempt=1&step=1", LogOffset: 10},
		{Number: 2, Name: "test", Status: "pending", Label: "waiting"},
	}
	logs := []runs.LogRef{{Attempt: 1}}
	base := runLogsVersion(&run, steps, logs, 1, true, "")

	ticking := append([]runStepView(nil), steps...)
	ticking[0].Duration = 41 * time.Second
	if got := runLogsVersion(&run, ticking, logs, 1, true, ""); got != base {
		t.Fatal("a running step's clock changed the logs version")
	}

	stopping := run
	stopping.CancelRequested = true
	if got := runLogsVersion(&stopping, steps, logs, 1, true, ""); got != base {
		t.Fatal("a stop request touched the reader's steps")
	}

	withEnv := run
	withEnv.OS, withEnv.Arch, withEnv.Runtime = "linux", "amd64", "paca"
	if got := runLogsVersion(&withEnv, steps, logs, 1, true, ""); got != base {
		t.Fatal("the runner reporting its environment touched the reader's steps")
	}

	moved := append([]runStepView(nil), steps...)
	moved[0].Status, moved[0].Label = runs.StatusSuccess, "ok"
	if got := runLogsVersion(&run, moved, logs, 1, true, ""); got == base {
		t.Fatal("a finished step did not change the logs version")
	}

	secondAttempt := append(logs, runs.LogRef{Attempt: 2})
	if got := runLogsVersion(&run, steps, secondAttempt, 2, true, ""); got == base {
		t.Fatal("a new attempt did not change the logs version")
	}
}

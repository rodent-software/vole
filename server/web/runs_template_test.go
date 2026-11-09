package web

import (
	"fmt"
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
		"Name": "demo", "State": "", "Total": 148, "Success": 148,
		"CanAdmin": false, "CloneURL": "https://example.test/demo.git", "SSHURL": "ssh://git@example.test/demo.git", "Site": "",
		"Runs": []*runs.Run{
			{ID: "first", Job: "build", JobName: "Build", Workflow: "ci.yaml", WorkflowName: "Verify", Branch: "main", SHA: "1111111111", Trigger: "push", TriggerAction: "pushed", Status: runs.StatusSuccess, Attempts: 1, Created: now, Started: now, Finished: now.Add(time.Second), HasLog: true},
			{ID: "second", Job: "verify", JobName: "verify", Workflow: "verify.yaml", WorkflowName: "verify", Branch: "main", SHA: "2222222222", Trigger: "change_request", TriggerAction: "opened", Status: runs.StatusSuccess, Attempts: 1, Created: now, Started: now, Finished: now.Add(time.Second)},
		},
		"Pager": newPager(148, listPageSize, 2, func(n int) string {
			return fmt.Sprintf("/demo/runs?page=%d", n)
		}),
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
	if strings.Contains(body, `verify</a> <span class="muted">verify</span>`) {
		t.Fatalf("the runs list repeats the job and workflow names:\n%s", body)
	}
	if !strings.Contains(body, "Showing 26–50 of 148") || !strings.Contains(body, "page 2 of 6") {
		t.Fatalf("the runs list did not render its pager:\n%s", body)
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
	list["Total"], list["Success"], list["Failed"], list["Error"] = 1, 0, 0, 1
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
	page["Steps"] = []runStepView{{Number: 1, Name: "format", Status: "canceled", Label: "not run"}}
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
		"the commit is not what failed",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the run page does not say %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `class="status failed"`) {
		t.Fatal("a run that never started is drawn as a failed run")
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

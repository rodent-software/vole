package web

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/forge/repo"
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
			return fmt.Sprintf("/r/demo/runs?page=%d", n)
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

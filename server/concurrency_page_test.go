package server_test

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
)

func TestRunPageShowsConcurrencyAndSupersededBy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	now := time.Now().UTC()
	run := runs.Run{
		ID: "01M5R8XR12EZ5WYJDM0F1928D9", Repo: f.repo, Ref: "refs/heads/main", Branch: "main",
		SHA: strings.Repeat("a", 40), Workflow: ".vole/workflows/ci.yaml", WorkflowSHA: "bbbb",
		Job: "deploy", Status: runs.StatusCanceled, Created: now, Finished: now.Add(time.Second),
		Steps:                       []runs.Step{{Name: "deploy", Run: "true", Timeout: "1m0s"}},
		ConcurrencyGroup:            "workflow=.vole/workflows/ci.yaml;branch=main",
		ConcurrencyPolicy:           "latest",
		ConcurrencyCancelInProgress: true,
		SupersededBy:                "01M5R8XR12EZ5WYJDM0F1928DA",
		CancelActor:                 "concurrency:01M5R8XR12EZ5WYJDM0F1928DA",
	}
	if _, err := f.srv.Runs.Enqueue(run, nil); err != nil {
		t.Fatal(err)
	}
	code, body := f.get("/" + f.repo + "/runs/" + run.ID)
	if code != 200 {
		t.Fatalf("run page = %d", code)
	}
	for _, want := range []string{
		"concurrency <code>workflow=.vole/workflows/ci.yaml;branch=main</code>",
		"Superseded by",
		`href="/` + f.repo + `/runs/` + run.SupersededBy + `"`,
		run.SupersededBy,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("run page does not show %q:\n%s", want, body)
		}
	}
}

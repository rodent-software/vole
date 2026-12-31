package server_test

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/config"
)

func TestIssueAndCommentTriggersQueueRuns(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work, _ := f.cloneWithChange(t, workflowFile(`version: 1
on:
  issue:
  comment:
jobs:
  notify:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: cat "$VOLE_EVENT_PATH"
`), "ci")
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	if _, errs, err := f.cli(work, "issue", "new", "--title", "Trigger me", "-m", "Issue body"); err != nil {
		t.Fatalf("issue new: %v\n%s", err, errs)
	}
	opened := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "issue" && r.TriggerAction == "opened"
	})
	if opened.EventPayload == "" || !json.Valid([]byte(opened.EventPayload)) {
		t.Fatalf("issue payload = %q", opened.EventPayload)
	}
	if !strings.Contains(opened.EventPayload, `"title":"Trigger me"`) ||
		!strings.Contains(opened.EventPayload, `"body":"Issue body`) {
		t.Fatalf("issue payload does not carry the issue:\n%s", opened.EventPayload)
	}

	if _, errs, err := f.cli(work, "issue", "comment", "#1", "-m", "A comment"); err != nil {
		t.Fatalf("issue comment: %v\n%s", err, errs)
	}
	comment := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "comment" && r.TriggerAction == "created"
	})
	if !strings.Contains(comment.EventPayload, `"body":"A comment`) ||
		!strings.Contains(comment.EventPayload, `"comment_on":"issue"`) {
		t.Fatalf("comment payload:\n%s", comment.EventPayload)
	}
}

func TestChangeRequestCommentTriggerCarriesReviewContext(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	main := workRepo(t, workflowFile(`version: 1
on:
  comment:
    types: [created]
    mentioned: [rodent-reviewer]
    replied-to: [rodent-reviewer]
    author:
      role: maintainer
jobs:
  review:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: cat "$VOLE_EVENT_PATH"
`))
	if _, errs, err := f.git(main, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}

	feature, _ := f.cloneWithChange(t, map[string]string{"feature.txt": "a change\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("push feature: %s", errs)
	}
	out, errs, err := f.cli(feature, "change", "new", "--title", "A feature", "--base", "main", "--head", "feature", "-m", "body")
	if err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}
	changeID := strings.Fields(out)[0]
	if _, errs, err := f.cli(feature, "change", "comment", changeID, "-m", "@rodent-reviewer please take another look."); err != nil {
		t.Fatalf("change comment: %v\n%s", err, errs)
	}
	comment := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "comment" && r.TriggerAction == "created" &&
			strings.Contains(r.EventPayload, `"comment_on":"request"`)
	})
	var payload struct {
		BaseSHA      string   `json:"base_sha"`
		HeadSHA      string   `json:"head_sha"`
		ChangedFiles []string `json:"changed_files"`
		Comment      struct {
			Mentions []string `json:"mentions"`
		} `json:"comment"`
	}
	if err := json.Unmarshal([]byte(comment.EventPayload), &payload); err != nil {
		t.Fatalf("payload: %v\n%s", err, comment.EventPayload)
	}
	if payload.BaseSHA == "" || payload.HeadSHA == "" || payload.BaseSHA == payload.HeadSHA {
		t.Fatalf("base/head = %q/%q\n%s", payload.BaseSHA, payload.HeadSHA, comment.EventPayload)
	}
	if len(payload.Comment.Mentions) != 1 || payload.Comment.Mentions[0] != "rodent-reviewer" {
		t.Fatalf("mentions = %v", payload.Comment.Mentions)
	}
	found := false
	for _, path := range payload.ChangedFiles {
		if path == "feature.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("changed files = %v", payload.ChangedFiles)
	}
}

func TestChangeRequestTriggerCarriesBaseAndChangedFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	main := workRepo(t, workflowFile(`version: 1
on:
  change-request:
jobs:
  describe:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo "$VOLE_EVENT_ACTION"
`))
	if _, errs, err := f.git(main, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}

	feature, _ := f.cloneWithChange(t, map[string]string{"feature.txt": "a change\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("push feature: %s", errs)
	}
	if _, errs, err := f.cli(feature, "change", "new", "--title", "A feature", "--base", "main", "--head", "feature", "-m", "body"); err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}

	run := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "change_request" && r.TriggerAction == "opened"
	})
	if run.Branch != "main" {
		t.Fatalf("event run branch = %q, want the base", run.Branch)
	}
	var payload struct {
		BaseSHA      string   `json:"base_sha"`
		HeadSHA      string   `json:"head_sha"`
		ChangedFiles []string `json:"changed_files"`
	}
	if err := json.Unmarshal([]byte(run.EventPayload), &payload); err != nil {
		t.Fatalf("payload: %v\n%s", err, run.EventPayload)
	}
	if payload.BaseSHA == "" || payload.HeadSHA == "" || payload.BaseSHA == payload.HeadSHA {
		t.Fatalf("base/head = %q/%q", payload.BaseSHA, payload.HeadSHA)
	}
	found := false
	for _, path := range payload.ChangedFiles {
		if path == "feature.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("changed files = %v", payload.ChangedFiles)
	}
}

func TestFindingCommentTriggerCarriesKindAndQueuesRun(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	main := workRepo(t, workflowFile(`version: 1
on:
  comment:
    types: [created]
    kinds: [finding]
jobs:
  respond:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: cat "$VOLE_EVENT_PATH"
`))
	if _, errs, err := f.git(main, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"feature.txt": "a change\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("push feature: %s", errs)
	}
	out, errs, err := f.cli(feature, "change", "new", "--title", "A feature", "--base", "main", "--head", "feature", "-m", "body")
	if err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}
	changeID := strings.Fields(out)[0]
	if _, errs, err := f.cli(feature, "change", "comment", changeID, "-m", "Please fix this.", "--kind", "finding"); err != nil {
		t.Fatalf("change comment: %v\n%s", err, errs)
	}
	run := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "comment" && r.TriggerAction == "created"
	})
	if !strings.Contains(run.EventPayload, `"kind":"finding"`) {
		t.Fatalf("comment payload does not carry the finding kind:\n%s", run.EventPayload)
	}
}

func TestBatchReviewFindingsEachEmitCommentEvent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	main := workRepo(t, workflowFile(`version: 1
on:
  comment:
    types: [created]
    kinds: [finding]
jobs:
  respond:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: cat "$VOLE_EVENT_PATH"
`))
	if _, errs, err := f.git(main, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"feature.txt": "a change\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("push feature: %s", errs)
	}
	out, errs, err := f.cli(feature, "change", "new", "--title", "A feature", "--base", "main", "--head", "feature", "-m", "body")
	if err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}
	changeID := strings.Fields(out)[0]
	payload := `{"summary":"Summary","comments":[` +
		`{"body":"First finding","kind":"finding","path":"feature.txt","line":1},` +
		`{"body":"Second finding","kind":"finding","path":"feature.txt","line":1}]}`
	file := filepath.Join(t.TempDir(), "review.json")
	if err := os.WriteFile(file, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := f.cli(feature, "change", "comment", changeID, "--batch", "-F", file); err != nil {
		t.Fatalf("change comment --batch: %v\n%s", err, errs)
	}
	for _, body := range []string{"First finding", "Second finding"} {
		run := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
			return r.Trigger == "comment" && r.TriggerAction == "created" && strings.Contains(r.EventPayload, body)
		})
		if !strings.Contains(run.EventPayload, `"kind":"finding"`) {
			t.Fatalf("comment payload for %q does not carry the finding kind:\n%s", body, run.EventPayload)
		}
	}
}

// A newer event for the same change retires the queued runs of the event it replaced.
// The jobs are the same work on the same base commit, so leaving both sets queued is
// pure queue delay.
func TestANewerChangeRequestEventCancelsTheOlderQueuedSet(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	main := workRepo(t, workflowFile(`version: 1
on:
  change-request:
jobs:
  describe:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo "$VOLE_EVENT_ACTION"
`))
	if _, errs, err := f.git(main, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"feature.txt": "a change\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("push feature: %s", errs)
	}
	other, _ := f.cloneWithChange(t, map[string]string{"other.txt": "another change\n"}, "other")
	if _, errs, err := f.git(other, "push", f.sshURL(f.repo), "HEAD:refs/heads/other"); err != nil {
		t.Fatalf("push other: %s", errs)
	}
	out, errs, err := f.cli(feature, "change", "new", "--title", "A feature", "--base", "main", "--head", "feature", "-m", "body")
	if err != nil {
		t.Fatalf("change new: %v\n%s", err, errs)
	}
	changeID := strings.Fields(out)[0]
	opened := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "change_request" && r.TriggerAction == "opened"
	})

	// Moving the request to another head fires an updated event for the same change and
	// the same base commit, while the opened event's job is still waiting.
	if _, errs, err := f.cli(feature, "change", "update", changeID, "--head", "other"); err != nil {
		t.Fatalf("change update: %v\n%s", err, errs)
	}
	updated := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "change_request" && r.TriggerAction == "updated"
	})
	if updated.SHA != opened.SHA {
		t.Fatalf("the updated event moved to %s, want the same base commit %s", updated.SHA, opened.SHA)
	}
	got, err := f.srv.Runs.Get(opened.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != runs.StatusCanceled {
		t.Fatalf("the superseded event run is %q, want %q", got.Status, runs.StatusCanceled)
	}
}

func TestWorkflowDispatchCarriesInputs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, workflowFile(`version: 1
on:
  workflow-dispatch:
    inputs:
      environment:
        type: choice
        default: staging
        options: [staging, production]
      verbose:
        type: boolean
jobs:
  deploy:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: cat "$VOLE_EVENT_PATH"
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	out, errs, err := f.cli(work, "workflow", "dispatch", "--remote", f.sshURL(f.repo),
		"--workflow", ".vole/workflows/ci.yaml",
		"--input", "environment=production", "--input", "verbose=true")
	if err != nil {
		t.Fatalf("dispatch: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "queued 1 run") {
		t.Fatalf("dispatch output = %q", out)
	}
	run := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "workflow_dispatch" && r.TriggerAction == "dispatched"
	})
	var payload struct {
		Inputs map[string]string `json:"inputs"`
	}
	if err := json.Unmarshal([]byte(run.EventPayload), &payload); err != nil {
		t.Fatalf("payload: %v\n%s", err, run.EventPayload)
	}
	if payload.Inputs["environment"] != "production" || payload.Inputs["verbose"] != "true" {
		t.Fatalf("inputs = %v", payload.Inputs)
	}
}

func TestWorkflowDispatchPageRendersTheInputs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, workflowFile(`version: 1
on:
  workflow-dispatch:
    inputs:
      environment:
        description: Where to deploy
        type: choice
        default: staging
        options: [staging, production]
jobs:
  deploy:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo deploy
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/"+f.repo+"/workflows/dispatch?workflow=.vole/workflows/ci.yaml", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("dispatch page = %d\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{"Run workflow", "environment", "production", ".vole/workflows/ci.yaml"} {
		if !strings.Contains(body, want) {
			t.Fatalf("dispatch page does not show %q:\n%s", want, body)
		}
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/workflows/dispatch", cookie, url.Values{
		"csrf": {sess.CSRF}, "workflow": {".vole/workflows/ci.yaml"},
		"ref": {"main"}, "environment": {"production"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("dispatch post = %d", resp.StatusCode)
	}
	run := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "workflow_dispatch" && strings.Contains(r.EventPayload, `"environment":"production"`)
	})
	if run.Branch != "main" {
		t.Fatalf("dispatch branch = %q", run.Branch)
	}
}

func TestFilteredEventTriggersQueueOnlyMatchingRuns(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	f.addWriter(t) // wilbur, the account the agent filters name
	work, _ := f.cloneWithChange(t, workflowFile(`version: 1
on:
  issue:
    types: [opened, assigned]
    assigned-to: [wilbur]
    author:
      role: maintainer
  comment:
    types: [created]
    mentioned: [wilbur]
    replied-to: [wilbur]
    author:
      name: [keenan]
      role: maintainer
jobs:
  respond:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: cat "$VOLE_EVENT_PATH"
`), "ci")
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	out, errs, err := f.cli(work, "issue", "new", "--title", "Assigned at creation",
		"-m", "No mention here.", "-a", "wilbur")
	if err != nil {
		t.Fatalf("issue new: %v\n%s", err, errs)
	}
	assignedID := strings.Fields(out)[0]
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "issue" && r.TriggerAction == "opened" &&
			strings.Contains(r.EventPayload, `"id":"`+assignedID+`"`)
	})

	_, errs, err = f.cli(work, "issue", "comment", assignedID, "-m", "@wilbur please take this.")
	if err != nil {
		t.Fatalf("issue comment: %v\n%s", err, errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "comment" && r.TriggerAction == "created" &&
			strings.Contains(r.EventPayload, `"id":"`+assignedID+`"`) &&
			strings.Contains(r.EventPayload, `"mentions":["wilbur"]`)
	})

	out, errs, err = f.cli(work, "issue", "new", "--title", "Assigned later",
		"-m", "Plain body.")
	if err != nil {
		t.Fatalf("issue new (no push): %v\n%s", err, errs)
	}
	plainID := strings.Fields(out)[0]
	if _, errs, err := f.cli(work, "issue", "assign", plainID, "wilbur"); err != nil {
		t.Fatalf("issue assign: %v\n%s", err, errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "issue" && r.TriggerAction == "assigned" &&
			strings.Contains(r.EventPayload, `"id":"`+plainID+`"`) &&
			strings.Contains(r.EventPayload, `"assignees_added":["wilbur"]`)
	})
}

func TestWorkflowDispatchQueuesOnlyTheNamedWorkflow(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		".vole/workflows/a.yaml": `version: 1
on:
  workflow-dispatch:
jobs:
  a:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo a
`,
		".vole/workflows/b.yaml": `version: 1
on:
  workflow-dispatch:
jobs:
  b:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo b
`,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	out, errs, err := f.cli(work, "workflow", "dispatch", "--remote", f.sshURL(f.repo),
		"--workflow", ".vole/workflows/a.yaml")
	if err != nil {
		t.Fatalf("dispatch: %v\n%s", err, errs)
	}
	if !strings.Contains(out, "queued 1 run") {
		t.Fatalf("dispatch output = %q", out)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "workflow_dispatch" && r.Workflow == ".vole/workflows/a.yaml"
	})
	list, err := f.srv.Runs.Recent(f.repo, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.Trigger == "workflow_dispatch" && r.Workflow == ".vole/workflows/b.yaml" {
			t.Fatalf("dispatching a.yaml also queued b.yaml: %+v", r)
		}
	}
}

// A failed workflow-run handoff names the producer run, its log, and the step that
// decided the failure, so a repair workflow does not need to guess where to look.
func TestFailedWorkflowRunCarriesLogAndFailureMetadata(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.addWriter(t)
	f.publish(f.repo)

	work := workRepo(t, map[string]string{
		".vole/workflows/build.yaml": `version: 1
name: build
on:
  push:
    branches: [main]
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: fail here
        run: exit 7
`,
		".vole/workflows/repair.yaml": `version: 1
name: repair
on:
  workflow-run:
    workflows: [build]
    jobs: [test]
    types: [failed]
jobs:
  repair:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo repair
`,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	build := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Workflow == ".vole/workflows/build.yaml" && r.Job == "test"
	})
	runUntil(t, f, func() bool {
		got, err := f.srv.Runs.Get(build.ID)
		return err == nil && got != nil && got.Status == runs.StatusFailed
	})
	repair := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "workflow_run" && r.Job == "repair"
	})
	var payload struct {
		Event       string `json:"event"`
		Action      string `json:"action"`
		RunID       string `json:"run_id"`
		RunURL      string `json:"run_url"`
		LogURL      string `json:"log_url"`
		RunAttempt  int    `json:"run_attempt"`
		RunExitCode int    `json:"run_exit_code"`
		FailedStep  *struct {
			Number   int    `json:"number"`
			Name     string `json:"name"`
			ExitCode int    `json:"exit_code"`
		} `json:"failed_step"`
	}
	if err := json.Unmarshal([]byte(repair.EventPayload), &payload); err != nil {
		t.Fatalf("repair payload: %v\n%s", err, repair.EventPayload)
	}
	wantURL := "/" + f.repo + "/runs/" + build.ID
	if payload.Event != "workflow_run" || payload.Action != "failed" || payload.RunID != build.ID ||
		payload.RunURL != wantURL || payload.LogURL != wantURL+"/log?attempt=1" ||
		payload.RunAttempt != 1 || payload.RunExitCode != 7 || payload.FailedStep == nil ||
		payload.FailedStep.Number != 1 || payload.FailedStep.Name != "fail here" ||
		payload.FailedStep.ExitCode != 7 {
		t.Fatalf("repair payload does not carry the failed run metadata:\n%s", repair.EventPayload)
	}
	// Only the documented run-scoped keys are part of the payload.
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(repair.EventPayload), &keys); err != nil {
		t.Fatalf("repair payload: %v\n%s", err, repair.EventPayload)
	}
	for _, alias := range []string{"url", "run_log_url", "attempt", "exit_code"} {
		if _, ok := keys[alias]; ok {
			t.Fatalf("repair payload carries undocumented alias %q:\n%s", alias, repair.EventPayload)
		}
	}
}

// A producer that fails before its first step carries the runner's setup failure
// reason and no failed_step, so a consumer can tell a machine problem from a commit.
func TestSetupFailedWorkflowRunCarriesFailureWithoutStep(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.addWriter(t)
	f.publish(f.repo)

	work := workRepo(t, map[string]string{
		".vole/workflows/build.yaml": `version: 1
name: build
on:
  push:
    branches: [main]
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: never runs
        run: echo should-not-run
`,
		".vole/workflows/repair.yaml": `version: 1
name: repair
on:
  workflow-run:
    workflows: [build]
    jobs: [test]
    types: [failed]
jobs:
  repair:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo repair
`,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	build := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Workflow == ".vole/workflows/build.yaml" && r.Job == "test"
	})
	// The sandbox cannot start, so the producer fails before its first step.
	cmd := f.runnerCmd(t, "--once", "--dir", t.TempDir())
	cmd.Env = append(f.ciEnv(), "FAKE_PACA_CREATE_EXIT=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("runner: %v\n%s", err, out)
	}
	done, err := f.srv.Runs.Get(build.ID)
	if err != nil || done == nil || done.Status != runs.StatusError ||
		done.Failure != runs.FailureSetup || done.FailureMessage == "" {
		t.Fatalf("setup-failed producer = %+v, %v", done, err)
	}
	rec, err := f.srv.Runs.Attempt(build.ID, done.Attempts)
	if err != nil || rec == nil || rec.Failure != runs.FailureSetup || len(rec.Steps) != 0 {
		t.Fatalf("setup-failed attempt = %+v, %v", rec, err)
	}

	repair := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "workflow_run" && r.Job == "repair"
	})
	var payload struct {
		Event          string `json:"event"`
		Action         string `json:"action"`
		RunID          string `json:"run_id"`
		RunURL         string `json:"run_url"`
		LogURL         string `json:"log_url"`
		RunAttempt     int    `json:"run_attempt"`
		RunExitCode    int    `json:"run_exit_code"`
		Failure        string `json:"failure"`
		FailureMessage string `json:"failure_message"`
	}
	if err := json.Unmarshal([]byte(repair.EventPayload), &payload); err != nil {
		t.Fatalf("repair payload: %v\n%s", err, repair.EventPayload)
	}
	wantURL := "/" + f.repo + "/runs/" + build.ID
	if payload.Event != "workflow_run" || payload.Action != "failed" || payload.RunID != build.ID ||
		payload.RunURL != wantURL || payload.LogURL != wantURL+"/log?attempt=1" ||
		payload.RunAttempt != 1 || payload.RunExitCode != 1 ||
		payload.Failure != runs.FailureSetup || payload.FailureMessage != done.FailureMessage {
		t.Fatalf("repair payload does not carry the setup failure metadata:\n%s", repair.EventPayload)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal([]byte(repair.EventPayload), &keys); err != nil {
		t.Fatalf("repair payload: %v\n%s", err, repair.EventPayload)
	}
	if _, ok := keys["failed_step"]; ok {
		t.Fatalf("a setup failure payload names a failed_step:\n%s", repair.EventPayload)
	}
}

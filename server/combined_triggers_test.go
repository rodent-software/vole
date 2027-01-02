package server_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/config"
)

// A failed combined result hands off to on.workflow-run with the review context a
// repair job needs, and the repair workflow's own result does not fire workflow-run
// triggers again.
func TestFailedCombinedResultFiresRepairTriggerWithContext(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	writerKey := f.addWriter(t)
	f.publish(f.repo)

	initial := workRepo(t, map[string]string{
		"base.txt": "good\n",
		".vole/workflows/ci.yaml": `version: 1
name: ci
on:
  push:
    branches: [main]
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: |
          if [ -f feature.txt ]; then test "$(cat base.txt)" = "good"; fi
`,
		".vole/workflows/repair.yaml": `version: 1
name: repair
on:
  workflow-run:
    types: [failed]
jobs:
  repair:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: exit 1
`,
		".vole/workflows/other.yaml": `version: 1
name: other
on:
  workflow-run:
    types: [failed]
    workflows: [ci]
    jobs: [missing]
jobs:
  nope:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo nope
`,
	})
	if _, errs, err := f.git(initial, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	feature, head := f.cloneWithChange(t, map[string]string{"feature.txt": "feature\n"}, "feature")
	if _, errs, err := f.gitWithKey(writerKey, feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	moveDir, moved := f.cloneWithChange(t, map[string]string{"base.txt": "bad\n"}, "base move")
	if _, errs, err := f.git(moveDir, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("base move: %s", errs)
	}

	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestFileFollowing("Land the feature", "main", head, "feature", "wilbur", ""),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}
	approver := f.newMetaRepo(t)
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.ownerID + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}

	_, cookie := f.browserSession(t, f.writerID)
	if resp, page := f.browserGet(t, "/"+f.repo+"/changes/"+reqID, cookie); resp.StatusCode != 200 {
		t.Fatalf("change page: status=%d body=%s", resp.StatusCode, page)
	}
	candidate := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return strings.HasPrefix(r.Ref, runs.CandidateRefRoot) && r.Branch == "main" && r.Job == "test"
	})
	runUntil(t, f, func() bool {
		got, err := f.srv.Runs.Get(candidate.ID)
		return err == nil && got != nil && got.Status == runs.StatusFailed
	})

	repair := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "workflow_run" && r.Job == "repair"
	})
	if repair.Ref != candidate.Ref || repair.SHA != candidate.SHA || repair.TriggerAction != "failed" {
		t.Fatalf("repair run = %+v, want failed consumer at %s (%s)", repair, candidate.SHA, candidate.Ref)
	}
	var payload struct {
		Event           string `json:"event"`
		Action          string `json:"action"`
		Ref             string `json:"ref"`
		Branch          string `json:"branch"`
		Commit          string `json:"commit"`
		RunID           string `json:"run_id"`
		RunStatus       string `json:"run_status"`
		BaseSHA         string `json:"base_sha"`
		HeadSHA         string `json:"head_sha"`
		CandidateRef    string `json:"candidate_ref"`
		CandidateCommit string `json:"candidate_commit"`
		Change          struct {
			ID      string `json:"id"`
			Base    string `json:"base"`
			Head    string `json:"head"`
			HeadRef string `json:"head_ref"`
		} `json:"change_request"`
	}
	if err := json.Unmarshal([]byte(repair.EventPayload), &payload); err != nil {
		t.Fatalf("repair payload: %v\n%s", err, repair.EventPayload)
	}
	if payload.Event != "workflow_run" || payload.Action != "failed" || payload.RunStatus != "failed" ||
		payload.RunID != candidate.ID || payload.Ref != candidate.Ref || payload.Commit != candidate.SHA ||
		payload.CandidateRef != candidate.Ref || payload.CandidateCommit != candidate.SHA ||
		payload.Branch != "main" || payload.BaseSHA != moved || payload.HeadSHA != head ||
		payload.Change.ID != reqID || payload.Change.Base != "main" ||
		payload.Change.Head != head || payload.Change.HeadRef != "feature" {
		t.Fatalf("repair payload does not carry the combined review context:\n%s", repair.EventPayload)
	}

	list, err := f.srv.Runs.Recent(f.repo, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.Job == "nope" {
			t.Fatalf("a non-matching workflow-run filter queued a job: %+v", r)
		}
	}

	// The repair job itself fails. Its result must not fire the same failed
	// workflow-run trigger again, which would make an unbounded loop.
	runUntil(t, f, func() bool {
		got, err := f.srv.Runs.Get(repair.ID)
		return err == nil && got != nil && got.Status == runs.StatusFailed
	})
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		list, err = f.srv.Runs.Recent(f.repo, 100)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, r := range list {
			if r.Trigger == "workflow_run" && r.Job == "repair" {
				count++
			}
		}
		if count > 1 {
			t.Fatalf("the repair result fired workflow-run triggers again: %d repair runs", count)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// A successful combined result only wakes a workflow-run consumer that explicitly
// listed succeeded; the default succeeded trigger remains for ordinary runs.
func TestSuccessfulCombinedResultNeedsExplicitSucceeded(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.addWriter(t)
	f.publish(f.repo)

	initial := workRepo(t, map[string]string{
		"base.txt": "one\n",
		".vole/workflows/ci.yaml": `version: 1
name: ci
on:
  push:
    branches: [main]
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo ok
`,
		".vole/workflows/implicit.yaml": `version: 1
name: implicit
on:
  workflow-run:
    workflows: [ci]
    jobs: [test]
jobs:
  implicit:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo implicit
`,
		".vole/workflows/explicit.yaml": `version: 1
name: explicit
on:
  workflow-run:
    workflows: [ci]
    jobs: [test]
    types: [succeeded]
jobs:
  explicit:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo explicit
`,
	})
	if _, errs, err := f.git(initial, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	feature, head := f.cloneWithChange(t, map[string]string{"feature.txt": "feature\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature: %s", errs)
	}
	moveDir, _ := f.cloneWithChange(t, map[string]string{"base.txt": "two\n"}, "base move")
	if _, errs, err := f.git(moveDir, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("base move: %s", errs)
	}

	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestFileFollowing("Land the feature", "main", head, "feature", "wilbur", ""),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}
	approver := f.newMetaRepo(t)
	if err := approver.apply(map[string]string{
		"changes/" + reqID + "/approvals/" + f.ownerID + ".md": approvalFile("main", head),
	}, "approve"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	_, cookie := f.browserSession(t, f.writerID)
	if resp, page := f.browserGet(t, "/"+f.repo+"/changes/"+reqID, cookie); resp.StatusCode != 200 {
		t.Fatalf("change page: status=%d body=%s", resp.StatusCode, page)
	}
	candidate := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return strings.HasPrefix(r.Ref, runs.CandidateRefRoot) && r.Branch == "main" && r.Job == "test"
	})
	runUntil(t, f, func() bool {
		got, err := f.srv.Runs.Get(candidate.ID)
		return err == nil && got != nil && got.Status == runs.StatusSuccess
	})
	explicit := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "workflow_run" && r.Job == "explicit" && r.SHA == candidate.SHA
	})
	if explicit.Ref != candidate.Ref || explicit.TriggerAction != "succeeded" {
		t.Fatalf("explicit consumer = %+v, want succeeded at candidate %s", explicit, candidate.Ref)
	}
	list, err := f.srv.Runs.Recent(f.repo, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.Trigger == "workflow_run" && r.Job == "implicit" && r.SHA == candidate.SHA {
			t.Fatalf("the default succeeded trigger fired for a combined result: %+v", r)
		}
	}
}

// A workflow-run consumer can exclude the producer branch with the same branch
// patterns as a push workflow. The producer branch is pinned in the queued event
// and matched before the consumer is queued.
func TestWorkflowRunTriggerFiltersProducerBranch(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })
	f.publish(f.repo)

	work := workRepo(t, map[string]string{
		".vole/workflows/build.yaml": `version: 1
name: build
on:
  push:
    branches: [main, feature]
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo ok
`,
		".vole/workflows/handoff.yaml": `version: 1
name: handoff
on:
  workflow-run:
    workflows: [build]
    jobs: [test]
    branches: ["*", "!main"]
jobs:
  handoff:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo handoff
`,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	mainBuild := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Workflow == ".vole/workflows/build.yaml" && r.Branch == "main"
	})
	runUntil(t, f, func() bool {
		got, err := f.srv.Runs.Get(mainBuild.ID)
		return err == nil && got != nil && got.Status == runs.StatusSuccess
	})
	time.Sleep(100 * time.Millisecond)
	list, err := f.srv.Runs.Recent(f.repo, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.Trigger == "workflow_run" && r.Workflow == ".vole/workflows/handoff.yaml" {
			t.Fatalf("main push queued the excluded workflow-run consumer: %+v", r)
		}
	}

	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("push feature: %s", errs)
	}
	featureBuild := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Workflow == ".vole/workflows/build.yaml" && r.Branch == "feature"
	})
	runUntil(t, f, func() bool {
		got, err := f.srv.Runs.Get(featureBuild.ID)
		return err == nil && got != nil && got.Status == runs.StatusSuccess
	})
	handoff := f.waitForRun(t, 10*time.Second, func(r *runs.Run) bool {
		return r.Trigger == "workflow_run" && r.Workflow == ".vole/workflows/handoff.yaml"
	})
	if handoff.Branch != "feature" {
		t.Fatalf("handoff branch = %q, want feature", handoff.Branch)
	}
}

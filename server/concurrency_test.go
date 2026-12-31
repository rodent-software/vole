package server

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
)

func newConcurrencyServer(t *testing.T, files map[string]string) (*Server, *repo.Meta, *runs.Store) {
	t.Helper()
	dir := t.TempDir()
	acls, err := access.Open(filepath.Join(dir, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(dir, "audit.log")
	repos := repo.New(filepath.Join(dir, "repos"), "", acls)
	m, err := repos.Create("demo", repo.CreateOptions{Owner: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]string{".vole/images/verify.yaml": defaultVerifyImage}
	for k, v := range files {
		all[k] = v
	}
	if _, err := git.CommitFiles(m.Git(), "refs/heads/main", func(f map[string][]byte) error {
		for k, v := range all {
			f[k] = []byte(v)
		}
		return nil
	}, "add concurrency workflows", "owner"); err != nil {
		t.Fatal(err)
	}
	store, err := runs.Open(filepath.Join(dir, "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return &Server{Repos: repos, Runs: store,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, m, store
}

func TestWorkflowDispatchConcurrencyResolvesAndSupersedes(t *testing.T) {
	t.Parallel()
	s, m, store := newConcurrencyServer(t, map[string]string{
		".vole/workflows/deploy.yaml": `version: 1
name: deploy
on:
  workflow-dispatch:
concurrency:
  group: [workflow, literal:deploy-production]
  policy: latest
  cancel-in-progress: true
jobs:
  deploy:
    guest: linux-amd64
    image-file: verify
    steps:
      - run: echo deploy
`,
	})
	if n, err := s.dispatchWorkflow(m.Name, ".vole/workflows/deploy.yaml", "main", nil, "owner"); err != nil || n != 1 {
		t.Fatalf("first dispatch = %d, %v", n, err)
	}
	list, err := store.Recent(m.Name, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("first dispatch runs = %+v, %v", list, err)
	}
	first := list[0]
	wantGroup := "literal=deploy-production;workflow=.vole/workflows/deploy.yaml"
	if first.ConcurrencyGroup != wantGroup || first.ConcurrencyPolicy != ci.ConcurrencyLatest ||
		first.ConcurrencyScope != ci.ConcurrencyScopeWorkflow || !first.ConcurrencyCancelInProgress ||
		first.NonInterruptible {
		t.Fatalf("pinned concurrency = %+v", first)
	}
	now := time.Now().UTC()
	leased, err := store.Lease(runs.LeaseRequest{Owner: "runner", Repos: []string{m.Name},
		Guests: []string{"linux/amd64"}, TTL: time.Minute}, now)
	if err != nil || leased == nil || leased.ID != first.ID {
		t.Fatalf("lease first = %+v, %v", leased, err)
	}
	if n, err := s.dispatchWorkflow(m.Name, ".vole/workflows/deploy.yaml", "main", nil, "owner"); err != nil || n != 1 {
		t.Fatalf("second dispatch = %d, %v", n, err)
	}
	list, err = store.Recent(m.Name, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("after second dispatch runs = %+v, %v", list, err)
	}
	var second *runs.Run
	for _, r := range list {
		if r.ID != first.ID {
			second = r
		}
	}
	if second == nil {
		t.Fatal("second dispatch was not queued")
	}
	old, err := store.Get(first.ID)
	if err != nil || !old.CancelRequested || old.SupersededBy != second.ID || old.CancelActor != "concurrency:"+second.ID {
		t.Fatalf("first after second dispatch = %+v, %v", old, err)
	}
	if blocked, err := store.Lease(runs.LeaseRequest{Owner: "runner2", Repos: []string{m.Name},
		Guests: []string{"linux/amd64"}, TTL: time.Minute}, now); err != nil || blocked != nil {
		t.Fatalf("second leased while first running = %+v, %v", blocked, err)
	}
	if ok, err := store.Finish(first.ID, "runner", 1, now); err != nil || !ok {
		t.Fatalf("finish first = %v, %v", ok, err)
	}
	if next, err := store.Lease(runs.LeaseRequest{Owner: "runner2", Repos: []string{m.Name},
		Guests: []string{"linux/amd64"}, TTL: time.Minute}, now); err != nil || next == nil || next.ID != second.ID {
		t.Fatalf("lease second = %+v, %v", next, err)
	}
}

func TestQueueResolvesEntityAndCommentConcurrencySelectors(t *testing.T) {
	t.Parallel()
	s, m, store := newConcurrencyServer(t, map[string]string{
		".vole/workflows/issue.yaml": `version: 1
on:
  issue:
    types: [opened]
concurrency:
  group: [entity, workflow]
  policy: queue
jobs:
  agent:
    guest: linux-amd64
    image-file: verify
    interruptible: false
    steps:
      - run: echo issue
`,
		".vole/workflows/comment.yaml": `version: 1
on:
  comment:
    types: [created]
concurrency:
  group: [entity, subject, comment]
  policy: queue
jobs:
  agent:
    guest: linux-amd64
    image-file: verify
    steps:
      - run: echo comment
`,
	})
	n := s.queue(m, m.Name, queueSpec{
		ref: "refs/heads/main", branch: "main", commit: mustHead(t, m),
		trigger: "issue", action: "opened", occurrence: "issue-occ-1",
		subject: "01ISSUE", entity: "01ISSUE",
		event: ci.EventContext{Kind: "issue", Action: "opened"},
	})
	if n != 1 {
		t.Fatalf("queued issue runs = %d", n)
	}
	issueRuns, err := store.Recent(m.Name, 10)
	if err != nil || len(issueRuns) != 1 {
		t.Fatalf("issue runs = %+v, %v", issueRuns, err)
	}
	if got := issueRuns[0].ConcurrencyGroup; got != "entity=01ISSUE;workflow=.vole/workflows/issue.yaml" {
		t.Fatalf("issue group = %q", got)
	}
	if got := issueRuns[0].ConcurrencyPolicy; got != ci.ConcurrencyQueue {
		t.Fatalf("issue policy = %q", got)
	}
	if !issueRuns[0].NonInterruptible {
		t.Fatal("interruptible: false was not pinned on the run")
	}

	n = s.queue(m, m.Name, queueSpec{
		ref: "refs/heads/main", branch: "main", commit: mustHead(t, m),
		trigger: "comment", action: "created", occurrence: "comment-occ-1",
		subject: "01ISSUE:01COMMENT", entity: "01ISSUE", commentID: "01COMMENT",
		event: ci.EventContext{Kind: "comment", Action: "created"},
	})
	if n != 1 {
		t.Fatalf("queued comment runs = %d", n)
	}
	all, err := store.Recent(m.Name, 10)
	if err != nil || len(all) != 2 {
		t.Fatalf("all runs = %+v, %v", all, err)
	}
	var commentRun *runs.Run
	for _, r := range all {
		if r.Trigger == "comment" {
			commentRun = r
		}
	}
	if commentRun == nil {
		t.Fatal("comment run was not queued")
	}
	want := "comment=01COMMENT;entity=01ISSUE;subject=01ISSUE:01COMMENT"
	if commentRun.ConcurrencyGroup != want {
		t.Fatalf("comment group = %q, want %q", commentRun.ConcurrencyGroup, want)
	}
}

func mustHead(t *testing.T, m *repo.Meta) string {
	t.Helper()
	sha, err := m.Git().RevParse("refs/heads/main")
	if err != nil || sha == "" {
		t.Fatalf("resolve main: %q, %v", sha, err)
	}
	return sha
}

func TestImplicitEventConcurrencyCoalescesOnlyWithLatest(t *testing.T) {
	t.Parallel()
	s, m, store := newConcurrencyServer(t, map[string]string{
		".vole/workflows/review.yaml": `version: 1
on:
  change-request-review:
    types: [submitted]
jobs:
  review:
    guest: linux-amd64
    image-file: verify
    steps:
      - run: echo review
`,
	})
	head := mustHead(t, m)
	queue := func(occurrence, batch string) {
		t.Helper()
		n := s.queue(m, m.Name, queueSpec{
			ref: "refs/heads/main", branch: "main", commit: head,
			trigger: "change_request_review", action: "submitted",
			occurrence: occurrence, subject: "01CHANGE", entity: "01CHANGE", eventBatch: batch,
			event: ci.EventContext{Kind: "change_request_review", Action: "submitted"},
		})
		if n != 1 {
			t.Fatalf("queued runs for %s = %d, want 1", occurrence, n)
		}
	}
	queue("review-1", "m1:change_request_review:01CHANGE")
	queue("review-2", "m2:change_request_review:01CHANGE")
	list, err := store.Recent(m.Name, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("review runs = %+v, %v", list, err)
	}
	byOccurrence := map[string]*runs.Run{}
	for _, r := range list {
		byOccurrence[r.Occurrence] = r
	}
	wantGroup := "subject=01CHANGE;trigger=change_request_review;workflow=.vole/workflows/review.yaml"
	if got := byOccurrence["review-1"]; got == nil || got.Status != runs.StatusCanceled ||
		got.SupersededBy != byOccurrence["review-2"].ID || got.ConcurrencyPolicy != ci.ConcurrencyLatest ||
		got.ConcurrencyCancelInProgress || got.ConcurrencyGroup != wantGroup {
		t.Fatalf("first review = %+v", got)
	}
	if got := byOccurrence["review-2"]; got == nil || got.Status != runs.StatusQueued ||
		got.ConcurrencyGroup != wantGroup {
		t.Fatalf("second review = %+v", got)
	}
}

func TestConcurrencyQueuePreservesQueuedEventRuns(t *testing.T) {
	t.Parallel()
	s, m, store := newConcurrencyServer(t, map[string]string{
		".vole/workflows/review.yaml": `version: 1
on:
  change-request-review:
    types: [submitted]
concurrency:
  group: [workflow, entity]
  policy: queue
jobs:
  review:
    guest: linux-amd64
    image-file: verify
    steps:
      - run: echo review
`,
	})
	head := mustHead(t, m)
	for i, occurrence := range []string{"review-1", "review-2"} {
		batches := []string{"m1:change_request_review:01CHANGE", "m2:change_request_review:01CHANGE"}
		n := s.queue(m, m.Name, queueSpec{
			ref: "refs/heads/main", branch: "main", commit: head,
			trigger: "change_request_review", action: "submitted",
			occurrence: occurrence, subject: "01CHANGE", entity: "01CHANGE",
			eventBatch: batches[i],
			event:      ci.EventContext{Kind: "change_request_review", Action: "submitted"},
		})
		if n != 1 {
			t.Fatalf("queued runs for %s = %d, want 1", occurrence, n)
		}
	}
	list, err := store.Recent(m.Name, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("review runs = %+v, %v", list, err)
	}
	for _, r := range list {
		if r.Status != runs.StatusQueued || r.SupersededBy != "" {
			t.Fatalf("queued review %s = %+v; policy queue must preserve it", r.Occurrence, r)
		}
		if r.ConcurrencyPolicy != ci.ConcurrencyQueue {
			t.Fatalf("review policy = %q, want queue", r.ConcurrencyPolicy)
		}
	}
	// Queueing runs the first one, then holds the second until the first finishes.
	now := time.Now().UTC()
	first, err := store.Lease(runs.LeaseRequest{Owner: "runner", Repos: []string{m.Name},
		Guests: []string{"linux/amd64"}, TTL: time.Minute}, now)
	if err != nil || first == nil {
		t.Fatalf("first lease = %+v, %v", first, err)
	}
	if blocked, err := store.Lease(runs.LeaseRequest{Owner: "runner2", Repos: []string{m.Name},
		Guests: []string{"linux/amd64"}, TTL: time.Minute}, now); err != nil || blocked != nil {
		t.Fatalf("second leased while first running = %+v, %v", blocked, err)
	}
	if ok, err := store.Finish(first.ID, "runner", 0, now); err != nil || !ok {
		t.Fatalf("finish first = %v, %v", ok, err)
	}
	second, err := store.Lease(runs.LeaseRequest{Owner: "runner2", Repos: []string{m.Name},
		Guests: []string{"linux/amd64"}, TTL: time.Minute}, now)
	if err != nil || second == nil || second.ID == first.ID {
		t.Fatalf("second lease = %+v, %v", second, err)
	}
}

func TestSameEventActionsDoNotSupersedeEachOther(t *testing.T) {
	t.Parallel()
	s, m, store := newConcurrencyServer(t, map[string]string{
		".vole/workflows/issue.yaml": `version: 1
on:
  issue:
    types: [edited, assigned]
jobs:
  agent:
    guest: linux-amd64
    image-file: verify
    steps:
      - run: echo issue
`,
	})
	head := mustHead(t, m)
	s.queueEvent(m, "issue", "01ISSUE", "refs/heads/main", "main", "", head, nil,
		eventPayload{Event: "issue", Repository: m.Name, Ref: "refs/heads/main", Branch: "main",
			Commit: head, Sender: "owner"},
		"m1", []string{"edited", "assigned"})
	list, err := store.Recent(m.Name, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("issue action runs = %+v, %v", list, err)
	}
	for _, r := range list {
		if r.Status != runs.StatusQueued || r.SupersededBy != "" || r.EventBatch == "" {
			t.Fatalf("action run %s = %+v; want queued in the same event batch", r.TriggerAction, r)
		}
	}
}

func TestConcurrencyQueuePreservesQueuedPushRuns(t *testing.T) {
	t.Parallel()
	s, m, store := newConcurrencyServer(t, map[string]string{
		".vole/workflows/ci.yaml": `version: 1
on:
  push:
concurrency:
  group: [workflow, branch]
  policy: queue
jobs:
  build:
    guest: linux-amd64
    image-file: verify
    steps:
      - run: echo build
`,
	})
	first := mustHead(t, m)
	second, err := git.CommitFiles(m.Git(), "refs/heads/main", func(f map[string][]byte) error {
		f["note.txt"] = []byte("second\n")
		return nil
	}, "second push", "owner")
	if err != nil {
		t.Fatal(err)
	}
	for _, commit := range []string{first, second} {
		n := s.queue(m, m.Name, queueSpec{
			ref: "refs/heads/main", branch: "main", commit: commit,
			deployPages: true, push: true, trigger: "push", action: "pushed",
		})
		if n != 1 {
			t.Fatalf("queued push runs at %s = %d, want 1", commit[:8], n)
		}
	}
	list, err := store.Recent(m.Name, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("push runs = %+v, %v", list, err)
	}
	for _, r := range list {
		if r.Status != runs.StatusQueued || r.SupersededBy != "" {
			t.Fatalf("queued push %s = %+v; policy queue must preserve it", r.SHA[:8], r)
		}
	}
}

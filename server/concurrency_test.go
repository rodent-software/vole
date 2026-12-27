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

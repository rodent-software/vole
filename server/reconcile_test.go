// White-box tests for the reconciliation that makes the queue follow the refs.
package server

import (
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/format"
)

// reconcileHarness is the smallest server that can reconcile: the refs and the
// queue. Everything else the Server holds is for serving, not for deciding what work
// is owed.
type reconcileHarness struct {
	n    int
	s    *Server
	repo *repo.Meta
	runs *runs.Store
	dir  string
}

func newReconcileHarness(t *testing.T) *reconcileHarness {
	t.Helper()
	dir := t.TempDir()
	if err := identity.Init(filepath.Join(dir, "instance.db")); err != nil {
		t.Fatal(err)
	}
	acls, err := access.Open(filepath.Join(dir, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(dir, "audit.log")
	t.Cleanup(func() { acls.Close() })

	repos := repo.New(filepath.Join(dir, "repos"), "vole-under-test", acls)
	if err := os.MkdirAll(repos.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := repos.Create("demo", repo.CreateOptions{Owner: "owner-id", Description: "test repo"})
	if err != nil {
		t.Fatal(err)
	}
	st, err := runs.Open(filepath.Join(dir, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	log := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	return &reconcileHarness{
		s:    &Server{Repos: repos, Runs: st, Log: log},
		repo: m,
		runs: st,
		dir:  dir,
	}
}

// commit pushes a tree containing a workflow to a ref, the way a push would.
func (h *reconcileHarness) commit(t *testing.T, ref, workflow string) string {
	t.Helper()
	g := h.repo.Git()
	blob, err := g.HashObject([]byte(workflow))
	if err != nil {
		t.Fatal(err)
	}
	file, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: "ci.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	workflowDir := file
	imageBlob, err := g.HashObject([]byte(defaultVerifyImage))
	if err != nil {
		t.Fatal(err)
	}
	imageDir, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: imageBlob, Name: "verify.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	voleDir, err := g.MkTree([]git.Entry{
		{Mode: "040000", Type: "tree", SHA: workflowDir, Name: "workflows"},
		{Mode: "040000", Type: "tree", SHA: imageDir, Name: "images"},
	})
	if err != nil {
		t.Fatal(err)
	}
	readme, err := g.HashObject([]byte("demo\n"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := g.MkTree([]git.Entry{
		{Mode: "040000", Type: "tree", SHA: voleDir, Name: ".vole"},
		{Mode: "100644", Type: "blob", SHA: readme, Name: "README.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(root, "", fmt.Sprintf("work %d", h.n))
	if err != nil {
		t.Fatal(err)
	}
	h.n++
	if err := g.UpdateRef(ref, commit); err != nil {
		t.Fatal(err)
	}
	return commit
}

func (h *reconcileHarness) commitFiles(t *testing.T, ref string, files map[string]string) string {
	t.Helper()
	commit, err := git.CommitFiles(h.repo.Git(), ref, func(tree map[string][]byte) error {
		for k, v := range files {
			tree[k] = []byte(v)
		}
		return nil
	}, fmt.Sprintf("work %d", h.n), "owner-id")
	if err != nil {
		t.Fatal(err)
	}
	h.n++
	return commit
}

func (h *reconcileHarness) queued(t *testing.T) int {
	t.Helper()
	list, err := h.runs.Recent("demo", 50)
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

const testWorkflow = `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: test
        run: printf 'ok\n'
`

// A ref tip no cursor has recorded is work owed — that is the whole reason the queue
// is reconciled from git rather than from the spool file a crash may have eaten.
func TestReconcileQueuesATipTheQueueHasNeverSeen(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	h.commit(t, "refs/heads/main", testWorkflow)

	h.s.reconcileRefs()
	if n := h.queued(t); n != 1 {
		t.Fatalf("queued %d run(s) after reconciling, want 1", n)
	}

	// The cursor is the record that the tip was handled: a second pass must not queue
	// the same work again.
	h.s.reconcileRefs()
	if n := h.queued(t); n != 1 {
		t.Fatalf("queued %d run(s) after a second pass, want the tip to be handled once", n)
	}
}

// The promise this buys: deleting the queue loses at most the job that was running.
// The refs still say what is live, so the work comes back.
func TestReconcileRebuildsAQueueThatWasDeleted(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	h.commit(t, "refs/heads/main", testWorkflow)
	h.s.reconcileRefs()

	// What dropping the queue's tables does: the refs still say what is live, so
	// the work comes back. Dropping them from the instance database is the
	// production shape now that the queue shares that file with the roster.
	if err := h.runs.Close(); err != nil {
		t.Fatal(err)
	}
	queueDB, err := sql.Open("sqlite", filepath.Join(h.dir, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{
		"auto_merges", "runner_sessions", "ci_approvals", "ref_cursors",
		"run_attempt_artifacts", "run_live_steps", "run_steps", "run_attempts",
		"run_logs", "run_attestations", "run_artifacts", "run_credentials",
		"run_labels", "runs",
	} {
		if _, err := queueDB.Exec("DROP TABLE IF EXISTS " + table); err != nil {
			queueDB.Close()
			t.Fatal(err)
		}
	}
	if err := queueDB.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := runs.Open(filepath.Join(h.dir, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	h.s.Runs = st
	h.runs = st
	if n := h.queued(t); n != 0 {
		t.Fatalf("a fresh queue already has %d run(s)", n)
	}

	h.s.reconcileRefs()
	if n := h.queued(t); n != 1 {
		t.Fatalf("queued %d run(s) after the queue was deleted, want the live tip re-queued", n)
	}
}

// The metadata branch is full of entities and run records; a build must never be
// queued for it, however its tip moves.
func TestReconcileIgnoresTheMetadataBranch(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	commit := h.commit(t, "refs/heads/main", testWorkflow)
	if err := h.repo.Git().UpdateRef("refs/heads/vole", commit); err != nil {
		t.Fatal(err)
	}

	h.s.reconcileRefs()
	if n := h.queued(t); n != 1 {
		t.Fatalf("queued %d run(s), want only the branch run and nothing for refs/heads/vole", n)
	}
}

// Pushing twice must not leave the first commit's build queued behind the second's:
// a new tip cancels what was waiting for the old one.
func TestANewerTipCancelsTheQueuedBuildOfTheOlderOne(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	first := h.commit(t, "refs/heads/main", testWorkflow)
	h.s.reconcileRefs()

	second := h.commit(t, "refs/heads/main", testWorkflow)
	h.s.reconcileRefs()

	bySHA := map[string]string{}
	list, err := h.runs.Recent("demo", 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		bySHA[r.SHA] = r.Status
	}
	if got := bySHA[first]; got != runs.StatusCanceled {
		t.Fatalf("the run for the replaced tip is %q, want %q", got, runs.StatusCanceled)
	}
	if got := bySHA[second]; got != runs.StatusQueued {
		t.Fatalf("the run for the new tip is %q, want %q", got, runs.StatusQueued)
	}
}

// A run the old tip already gave to a runner is asked to stop: the commit it is
// building is no longer what the ref names, so its result cannot count for the
// branch and the slot belongs to the new tip.
func TestANewerTipStopsTheRunningBuildOfTheOlderOne(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	first := h.commit(t, "refs/heads/main", testWorkflow)
	h.s.reconcileRefs()
	leased, err := h.runs.Lease(runs.LeaseRequest{
		Owner: "runner", Repos: []string{"demo"}, Guests: []string{"linux/amd64"}, TTL: time.Minute,
	}, time.Now().UTC())
	if err != nil || leased == nil || leased.SHA != first {
		t.Fatalf("lease = %+v, %v; want the first tip", leased, err)
	}

	h.commit(t, "refs/heads/main", testWorkflow)
	h.s.reconcileRefs()

	got, err := h.runs.Get(leased.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != runs.StatusRunning || !got.CancelRequested {
		t.Fatalf("the run for the replaced tip is %q (cancel requested %t), want running and asked to stop",
			got.Status, got.CancelRequested)
	}
}

// A rename must carry the queue with it. Rows are keyed by repository name, so a
// stranded job is one no runner is ever told about — the lease filters by the names an
// account may run, and the old name no longer exists — and a stranded cursor makes the
// next reconciliation build the current tip a second time.
func TestRenamingARepositoryCarriesItsQueue(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	h.commit(t, "refs/heads/main", testWorkflow)
	h.s.reconcileRefs()

	if err := h.s.Repos.Rename("demo", "renamed"); err != nil {
		t.Fatal(err)
	}
	if err := h.runs.RenameRepo("demo", "renamed"); err != nil {
		t.Fatal(err)
	}
	if old, err := h.runs.Recent("demo", 10); err != nil {
		t.Fatal(err)
	} else if len(old) != 0 {
		t.Fatalf("%d run(s) stayed under the old name", len(old))
	}
	kept, err := h.runs.Recent("renamed", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 1 {
		t.Fatalf("%d run(s) under the new name, want the queued one to have moved", len(kept))
	}

	// The cursor came along, so the sweep has nothing new to queue.
	h.s.reconcileRefs()
	after, err := h.runs.Recent("renamed", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(kept) {
		t.Fatalf("the sweep queued %d more run(s) after the rename: the cursor did not follow",
			len(after)-len(kept))
	}
}

// A deleted branch drops its cursor, so the branch coming back at a new tip is work
// owed rather than work suppressed by a note about a branch that no longer exists.
func TestReconcileDropsTheCursorOfADeletedBranch(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	h.commit(t, "refs/heads/main", testWorkflow)
	h.s.reconcileRefs()

	if err := h.repo.Git().DeleteRef("refs/heads/main"); err != nil {
		t.Fatal(err)
	}
	h.s.reconcileRefs()

	cursors, err := h.runs.Cursors("demo")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cursors["refs/heads/main"]; ok {
		t.Fatalf("the cursor for a deleted branch survived: %v", cursors)
	}
}

// A combined result is queued as a run for the base branch, and the commit it builds
// is the commit the landing lands. The push that follows therefore owes nothing: the
// same tree, workflow and job already ran for this branch. Queueing them again spends
// the work twice and shows one commit twice in the run list (issue #249).
func TestALandedCombinedResultIsNotQueuedAgain(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	sha := h.commit(t, "refs/heads/main", testWorkflow)
	h.queueCombined(t, sha, "build")

	h.s.reconcileRefs()

	list, err := h.runs.Recent("demo", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("queued %d run(s) for the landed commit, want the combined result alone: %+v",
			len(list), list)
	}
	if !strings.HasPrefix(list[0].Ref, runs.CandidateRefRoot) {
		t.Fatalf("the run for the landed commit is %q, want the combined result that tested it", list[0].Ref)
	}
	// Skipping the run must not leave the branch owed forever: the cursor is the note
	// that this tip was handled.
	cursors, err := h.runs.Cursors("demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := cursors["refs/heads/main"]; got != sha {
		t.Fatalf("the branch cursor is %q, want %q", got, sha)
	}
}

// A combined result never deploys the site, so a job that does is not the same work.
// The branch still runs it, and that run is what publishes the site for the landing.
func TestAJobThatDeploysTheSiteStillRunsAfterTheCombinedResult(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	sha := h.commit(t, "refs/heads/main", pagesWorkflow)
	h.queueCombined(t, sha, "build")

	h.s.reconcileRefs()

	list, err := h.runs.Recent("demo", 10)
	if err != nil {
		t.Fatal(err)
	}
	var branch *runs.Run
	for _, r := range list {
		if r.Ref == "refs/heads/main" {
			branch = r
		}
	}
	if branch == nil {
		t.Fatalf("the site was not published by a run on the branch: %+v", list)
	}
	if branch.PagesPath != "public" {
		t.Fatalf("the branch run deploys %q, want public", branch.PagesPath)
	}
	if len(list) != 2 {
		t.Fatalf("queued %d run(s), want the combined result and the site run: %+v", len(list), list)
	}
}

// queueCombined writes the run the combined-result reconciler would have written
// before the landing: the same job, for the base branch, at the commit that is now
// the tip.
func (h *reconcileHarness) queueCombined(t *testing.T, sha, job string) {
	t.Helper()
	id, err := voleid.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.runs.Enqueue(runs.Run{
		ID: id, Repo: "demo", Ref: runs.CandidateRefRoot + id + "/aaaa-bbbb",
		Branch: "main", SHA: sha, Workflow: ".vole/workflows/ci.yaml",
		WorkflowSHA: "cc", Job: job, Status: runs.StatusSuccess,
		Created: time.Now().UTC(),
	}, nil); err != nil {
		t.Fatal(err)
	}
}

// pagesWorkflow declares a site, which a combined result is not allowed to deploy.
const pagesWorkflow = `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    pages:
      path: public
    steps:
      - run: printf 'ok\n'
`

// A private image source cannot be resolved during reconciliation without the
// pushing identity. The cursor stays unadvanced so the job is not permanently
// skipped; when the push log records the pusher, reconciliation recovers it and
// queues the job.
func TestReconcilePrivateImageNeedsPusherAndRecoversFromAudit(t *testing.T) {
	t.Parallel()
	h := newReconcileHarness(t)
	source, err := h.s.Repos.Create("source", repo.CreateOptions{Owner: "maintainer"})
	if err != nil {
		t.Fatal(err)
	}
	const definition = `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo agent
`
	if _, err := git.CommitFiles(source.Git(), "refs/heads/main", func(tree map[string][]byte) error {
		tree[".vole/images/agent.yaml"] = []byte(definition)
		return nil
	}, "image", "maintainer"); err != nil {
		t.Fatal(err)
	}
	imageCommit, err := source.Git().RevParse("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	workflow := fmt.Sprintf(`version: 1
jobs:
  agent:
    image-file:
      repo: source
      path: .vole/images/agent.yaml
      ref: %s
    guest: linux-amd64
    steps:
      - run: echo run
`, imageCommit)
	commit := h.commitFiles(t, "refs/heads/main", map[string]string{
		".vole/workflows/ci.yaml": workflow,
	})

	h.s.reconcileRefs()
	if n := h.queued(t); n != 0 {
		t.Fatalf("private source resolved without an actor: %d run(s)", n)
	}
	cursors, err := h.runs.Cursors("demo")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := cursors["refs/heads/main"]; ok {
		t.Fatalf("cursor advanced past an unresolved private image: %q", got)
	}

	// The push log records who pushed the tip. Reconciliation recovers it and
	// queues the job with the exact source definition pinned.
	h.s.Cfg = &config.Config{DataDir: h.dir}
	if err := audit.Append(h.s.Cfg.AuditLog(), audit.Record{
		Action: "push", Actor: "maintainer", Subject: "demo",
		Detail: "refs/heads/main none -> " + format.SHA(commit),
	}); err != nil {
		t.Fatal(err)
	}
	h.s.reconcileRefs()
	list, err := h.runs.Recent("demo", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("queued %d run(s) after recovering the pusher, want 1", len(list))
	}
	run := list[0]
	if run.ImageDefinition != definition || run.ImageSHA == "" ||
		run.ImageRepo != "source" || run.ImageRef != imageCommit {
		t.Fatalf("recovered run image = %+v", run)
	}
	cursors, err = h.runs.Cursors("demo")
	if err != nil {
		t.Fatal(err)
	}
	if cursors["refs/heads/main"] != commit {
		t.Fatalf("cursor = %q, want %q after recovery", cursors["refs/heads/main"], commit)
	}
}

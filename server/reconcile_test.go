// White-box tests for the reconciliation that makes the queue follow the refs.
package server

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/repo"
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
	if err := identity.Init(filepath.Join(dir, "users.db")); err != nil {
		t.Fatal(err)
	}
	acls, err := access.Open(filepath.Join(dir, "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(dir, "audit.log")
	t.Cleanup(func() { acls.Close() })

	repos := repo.New(filepath.Join(dir, "repos"), "vole-under-test", acls)
	if err := os.MkdirAll(repos.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := repos.Create("demo", "owner-id", "test repo")
	if err != nil {
		t.Fatal(err)
	}
	st, err := runs.Open(filepath.Join(dir, "runs.db"))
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
	dir, err := g.MkTree([]git.Entry{{Mode: "040000", Type: "tree", SHA: file, Name: "workflows"}})
	if err != nil {
		t.Fatal(err)
	}
	readme, err := g.HashObject([]byte("demo\n"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := g.MkTree([]git.Entry{
		{Mode: "040000", Type: "tree", SHA: dir, Name: ".vole"},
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
    image: alpine:3.22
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

	// What `rm data/runs.db` does, including the WAL files SQLite leaves beside it.
	if err := h.runs.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"runs.db", "runs.db-wal", "runs.db-shm"} {
		if err := os.Remove(filepath.Join(h.dir, name)); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	st, err := runs.Open(filepath.Join(h.dir, "runs.db"))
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

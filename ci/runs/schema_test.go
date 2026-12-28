package runs

// The queue shares instance.db with the roster and the access rules, so its
// schema is applied once per database rather than on every open. These tests pin
// both halves of that promise: an old database is upgraded exactly once, and a
// current one is left alone — which is what keeps a push hook from rebuilding the
// runs_once index while the server is committing a lease.

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"rodent.software/vole/internal/sqlstore"
)

// legacyQueue writes the shape a database created before the occurrence key and
// the queue's version row has: the runs table without the columns the migrations
// add, and the old unique key over five columns.
func legacyQueue(t *testing.T, path string) *sql.DB {
	t.Helper()
	d, err := sqlstore.Open(path, sqlstore.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if _, err := d.Exec(`
CREATE TABLE runs (
  id           TEXT PRIMARY KEY,
  repo         TEXT NOT NULL,
  ref          TEXT NOT NULL,
  branch       TEXT NOT NULL,
  sha          TEXT NOT NULL,
  workflow     TEXT NOT NULL,
  workflow_sha TEXT NOT NULL,
  job          TEXT NOT NULL,
  steps        TEXT NOT NULL,
  status       TEXT NOT NULL,
  attempts     INTEGER NOT NULL DEFAULT 0,
  lease_owner  TEXT NOT NULL DEFAULT '',
  lease_until  INTEGER NOT NULL DEFAULT 0,
  created      INTEGER NOT NULL,
  started      INTEGER NOT NULL DEFAULT 0,
  finished     INTEGER NOT NULL DEFAULT 0,
  exit_code    INTEGER NOT NULL DEFAULT -1
);
CREATE UNIQUE INDEX runs_once ON runs(repo, ref, sha, workflow, job);
INSERT INTO runs (id, repo, ref, branch, sha, workflow, workflow_sha, job, steps, status, created)
VALUES ('01OLD', 'demo', 'refs/heads/main', 'main', 'aaaaaaaa', '.vole/workflows/ci.yaml', 'bbbb',
        'test', '[]', 'success', 1);`); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestOpenUpgradesAnUnversionedQueueOnce(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "instance.db")
	legacyQueue(t, path)

	s, err := Open(path)
	if err != nil {
		t.Fatalf("open an old queue: %v", err)
	}
	defer s.Close()
	if v, err := queueVersion(s.db); err != nil || v != queueSchemaVersion {
		t.Fatalf("version = %d (%v), want %d", v, err, queueSchemaVersion)
	}
	if old, err := s.Get("01OLD"); err != nil || old == nil || old.Status != StatusSuccess {
		t.Fatalf("the existing run did not survive the upgrade: %+v (%v)", old, err)
	}
	if _, err := s.db.Exec(`SELECT concurrency_group, concurrency_policy, concurrency_scope, concurrency_cancel,
		superseded_by, non_interruptible, retry_max_attempts, retry_backoff, next_attempt_at FROM runs LIMIT 0`); err != nil {
		t.Fatalf("concurrency and retry columns were not added: %v", err)
	}

	// The old key did not include occurrence, so a second event of the same job
	// for the same commit could not be queued. The upgraded key admits it, and
	// still refuses the exact same occurrence twice.
	now := time.Now().UTC()
	r := run("01NEW", "demo", now)
	r.Occurrence = "m1:change_request:opened:01CHANGE"
	r.Status = StatusQueued
	if created, err := s.Enqueue(r, nil); err != nil || !created {
		t.Fatalf("enqueue a named occurrence: created=%t err=%v", created, err)
	}
	if created, err := s.Enqueue(r, nil); err != nil || created {
		t.Fatalf("the same occurrence was queued twice: created=%t err=%v", created, err)
	}
	// A distinct occurrence is a distinct row, which the old key could not hold.
	later := r
	later.ID = "01LATER"
	later.Occurrence = "m2:change_request:opened:01CHANGE"
	if created, err := s.Enqueue(later, nil); err != nil || !created {
		t.Fatalf("enqueue a later occurrence: created=%t err=%v", created, err)
	}
}

func TestOpenDoesNotTouchACurrentSchema(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "instance.db")

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var first int
	if err := s.db.QueryRow(`PRAGMA schema_version`).Scan(&first); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// schema_version is SQLite's counter of schema changes. An unchanged value is
	// the database saying no DDL ran, which is the whole point of versioning the
	// queue: reopening it must not drop and rebuild an index.
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var second int
	if err := s.db.QueryRow(`PRAGMA schema_version`).Scan(&second); err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Fatalf("reopening changed the schema (version %d -> %d)", first, second)
	}
}

func TestOpenReaderCreatesNoSchema(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "instance.db")

	s, err := OpenReader(path)
	if err != nil {
		t.Fatalf("open a queue that does not exist: %v", err)
	}
	defer s.Close()
	has, err := s.HasQueue()
	if err != nil {
		t.Fatalf("read an instance that never ran CI: %v", err)
	}
	if has {
		t.Fatal("a read-only open created the queue tables")
	}
}

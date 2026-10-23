// Package runs is the CI job queue.
//
// Unlike the index, this database is not derived: a run happened or it did not,
// and no amount of rebuilding the repos brings it back. It therefore lives in its
// own file, and the durable copy of a finished run is a record that can later be
// signed and committed to a ref (see the roadmap's Phase 7).
//
// Delivery is at-least-once. A runner takes a lease, heartbeats while it works,
// and finishes; a lease that expires means the runner died, and the job goes back
// on the queue for somebody else.
package runs

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	StatusQueued   = "queued"
	StatusRunning  = "running"
	StatusSuccess  = "success"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"

	// MaxAttempts stops one broken job from cycling forever: after this many
	// leases without a finish, the run is failed rather than requeued.
	MaxAttempts = 5
)

type Step struct {
	Name    string `json:"name"`
	Run     string `json:"run"`
	Timeout string `json:"timeout"`
}

type Run struct {
	ID          string
	Repo        string
	Ref         string
	Branch      string
	SHA         string
	Workflow    string
	WorkflowSHA string
	Job         string
	Steps       []Step
	Status      string
	Attempts    int
	LeaseOwner  string
	LeaseUntil  time.Time
	Created     time.Time
	Started     time.Time
	Finished    time.Time
	ExitCode    int
	Log         string
}

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	s := &Store{db: db}
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS runs (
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
  exit_code    INTEGER NOT NULL DEFAULT -1,
  log          TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS runs_once ON runs(repo, ref, sha, workflow, job);
CREATE INDEX IF NOT EXISTS runs_state ON runs(status, lease_until);
CREATE INDEX IF NOT EXISTS runs_repo ON runs(repo, created DESC);`); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Enqueue adds a run, reporting false when an identical one already exists. The
// unique index is what makes ingestion idempotent: the spool may be read twice
// after a crash, and a push that was already queued must not run twice.
func (s *Store) Enqueue(r Run) (bool, error) {
	steps, err := json.Marshal(r.Steps)
	if err != nil {
		return false, err
	}
	if r.Status == "" {
		r.Status = StatusQueued
	}
	res, err := s.db.Exec(`INSERT OR IGNORE INTO runs
		(id, repo, ref, branch, sha, workflow, workflow_sha, job, steps, status, created)
		VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.Repo, r.Ref, r.Branch, r.SHA, r.Workflow, r.WorkflowSHA, r.Job, string(steps), r.Status, r.Created.Unix())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Lease takes the oldest queued run in one of repos and hands it to owner until
// ttl elapses. It reports nil when there is nothing to do — the normal answer for
// a long-polling runner.
func (s *Store) Lease(owner string, repos []string, ttl time.Duration, now time.Time) (*Run, error) {
	if len(repos) == 0 {
		return nil, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(repos)), ",")
	args := make([]any, 0, len(repos)+2)
	for _, r := range repos {
		args = append(args, r)
	}
	args = append(args, now.Unix())

	// Two runners may pick the same candidate; the conditional update is what
	// decides, so the loser simply retries against the next candidate.
	for attempt := 0; attempt < 5; attempt++ {
		var id string
		// id breaks ties: ULIDs sort by creation, so two pushes in the same second
		// are still handled oldest first.
		q := `SELECT id FROM runs WHERE status = ? AND repo IN (` + placeholders + `)
		      ORDER BY created, id LIMIT 1`
		sel := append([]any{StatusQueued}, args...)
		if err := s.db.QueryRow(q, sel...).Scan(&id); err != nil {
			if err == sql.ErrNoRows {
				return nil, nil
			}
			return nil, err
		}
		res, err := s.db.Exec(`UPDATE runs SET status = ?, lease_owner = ?, lease_until = ?,
			attempts = attempts + 1, started = CASE WHEN started = 0 THEN ? ELSE started END
			WHERE id = ? AND status = ?`,
			StatusRunning, owner, now.Add(ttl).Unix(), now.Unix(), id, StatusQueued)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // lost the race; try the next candidate
		}
		return s.Get(id)
	}
	return nil, nil
}

// Heartbeat extends a lease and appends output. It reports false when the lease is
// gone, which tells the runner to stop working: another runner may already have
// the job.
func (s *Store) Heartbeat(id, owner, chunk string, ttl time.Duration, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE runs SET lease_until = ?, log = log || ?
		WHERE id = ? AND lease_owner = ? AND status = ?`,
		now.Add(ttl).Unix(), chunk, id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Finish records the outcome. A runner whose lease was taken over cannot finish
// the run; its result is reported as ignored.
func (s *Store) Finish(id, owner string, exit int, log string, now time.Time) (bool, error) {
	status := StatusSuccess
	if exit != 0 {
		status = StatusFailed
	}
	res, err := s.db.Exec(`UPDATE runs SET status = ?, exit_code = ?, finished = ?, log = log || ?, lease_owner = ''
		WHERE id = ? AND lease_owner = ? AND status = ?`,
		status, exit, now.Unix(), log, id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RequeueExpired returns jobs whose runner went away to the queue. A job that
// keeps dying is failed instead of cycling forever.
func (s *Store) RequeueExpired(now time.Time) (requeued, failed int, err error) {
	res, err := s.db.Exec(`UPDATE runs SET status = ?, lease_owner = '', lease_until = 0
		WHERE status = ? AND lease_until < ? AND attempts < ?`,
		StatusQueued, StatusRunning, now.Unix(), MaxAttempts)
	if err != nil {
		return 0, 0, err
	}
	back, _ := res.RowsAffected()
	res, err = s.db.Exec(`UPDATE runs SET status = ?, lease_owner = '', lease_until = 0, finished = ?
		WHERE status = ? AND lease_until < ? AND attempts >= ?`,
		StatusFailed, now.Unix(), StatusRunning, now.Unix(), MaxAttempts)
	if err != nil {
		return 0, 0, err
	}
	n, _ := res.RowsAffected()
	return int(back), int(n), nil
}

// Get returns one run.
func (s *Store) Get(id string) (*Run, error) {
	row := s.db.QueryRow(`SELECT id, repo, ref, branch, sha, workflow, workflow_sha, job, steps,
		status, attempts, lease_owner, lease_until, created, started, finished, exit_code, log
		FROM runs WHERE id = ?`, id)
	return scanRun(row)
}

// ForSHA returns the newest run per (workflow, job) for a commit, so a gate can
// ask "did every job pass for this exact sha".
func (s *Store) ForSHA(repo, sha string) (map[string]*Run, error) {
	rows, err := s.db.Query(`SELECT id, repo, ref, branch, sha, workflow, workflow_sha, job, steps,
		status, attempts, lease_owner, lease_until, created, started, finished, exit_code, log
		FROM runs WHERE repo = ? AND sha = ? ORDER BY created`, repo, sha)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		// Later runs win: a retried job's newest attempt decides.
		out[r.Workflow+"\x00"+r.Job] = r
	}
	return out, rows.Err()
}

// Key identifies a run within a commit.
func Key(workflow, job string) string { return workflow + "\x00" + job }

// Recent returns the newest runs for a repository.
func (s *Store) Recent(repo string, limit int) ([]*Run, error) {
	rows, err := s.db.Query(`SELECT id, repo, ref, branch, sha, workflow, workflow_sha, job, steps,
		status, attempts, lease_owner, lease_until, created, started, finished, exit_code, log
		FROM runs WHERE repo = ? ORDER BY created DESC LIMIT ?`, repo, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

type scannable interface{ Scan(...any) error }

func scanRun(row scannable) (*Run, error) {
	var r Run
	var steps string
	var leaseUntil, created, started, finished int64
	if err := row.Scan(&r.ID, &r.Repo, &r.Ref, &r.Branch, &r.SHA, &r.Workflow, &r.WorkflowSHA,
		&r.Job, &steps, &r.Status, &r.Attempts, &r.LeaseOwner, &leaseUntil,
		&created, &started, &finished, &r.ExitCode, &r.Log); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(steps), &r.Steps); err != nil {
		return nil, fmt.Errorf("runs: %s: bad step list: %w", r.ID, err)
	}
	r.LeaseUntil = unix(leaseUntil)
	r.Created = unix(created)
	r.Started = unix(started)
	r.Finished = unix(finished)
	return &r, nil
}

func unix(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0).UTC()
}

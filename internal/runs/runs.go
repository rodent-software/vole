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

// Artifact is one file a finished run published. The bytes live in the object
// store and are named here rather than on a branch: a run artifact is a build
// output, and machine-written state never goes on the metadata branch. Reachability
// comes from this table, the same way archived logs do.
type Artifact struct {
	Name string `json:"name"`
	OID  string `json:"oid"`
	Size int64  `json:"size"`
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
	// Artifacts are the path patterns the run's job declared, pinned when the run
	// was queued so editing the workflow afterwards cannot change what a queued
	// run publishes.
	Artifacts []string
	// PagesPath is the directory this run publishes as the repository's site, or
	// "" when the job does not deploy one.
	PagesPath string
	// Tag is the tag a tag-triggered run was queued for, empty for a branch run.
	Tag string
	// TagAnnotated says whether that tag carries a message: a release needs one,
	// because a lightweight tag has no notes and no tagger.
	TagAnnotated bool
	// ReleaseArtifacts are the subset of the patterns that publish to the tag's
	// release as well as being this run's outputs.
	ReleaseArtifacts []string
	Status           string
	Attempts         int
	LeaseOwner       string
	LeaseUntil       time.Time
	Created          time.Time
	Started          time.Time
	Finished         time.Time
	ExitCode         int
	Log              string
	// LogOID is the finished log archived in the LFS store. Once set, Log is
	// empty: a log is written once and never appended to again, so it may as
	// well be content-addressed like everything else that does not change.
	LogOID string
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
CREATE TABLE IF NOT EXISTS run_artifacts (
  run_id TEXT NOT NULL,
  name   TEXT NOT NULL,
  oid    TEXT NOT NULL,
  size   INTEGER NOT NULL,
  PRIMARY KEY (run_id, name)
);
CREATE INDEX IF NOT EXISTS runs_state ON runs(status, lease_until);
CREATE INDEX IF NOT EXISTS runs_repo ON runs(repo, created DESC);`); err != nil {
		db.Close()
		return nil, err
	}
	// Older databases predate the archived log and the artifact declarations.
	// Adding columns here keeps the queue usable without a migration step an
	// operator has to remember.
	for _, alter := range []string{
		`ALTER TABLE runs ADD COLUMN log_oid TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN artifacts TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE runs ADD COLUMN pages_path TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN tag TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN tag_annotated INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE runs ADD COLUMN release_artifacts TEXT NOT NULL DEFAULT '[]'`,
	} {
		if _, err := db.Exec(alter); err != nil &&
			!strings.Contains(err.Error(), "duplicate column name") {
			db.Close()
			return nil, err
		}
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
	arts, err := json.Marshal(r.Artifacts)
	if err != nil {
		return false, err
	}
	rel, err := json.Marshal(r.ReleaseArtifacts)
	if err != nil {
		return false, err
	}
	res, err := s.db.Exec(`INSERT OR IGNORE INTO runs
		(id, repo, ref, branch, tag, tag_annotated, sha, workflow, workflow_sha, job, steps,
		 artifacts, release_artifacts, pages_path, status, created)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.Repo, r.Ref, r.Branch, r.Tag, boolInt(r.TagAnnotated), r.SHA, r.Workflow,
		r.WorkflowSHA, r.Job, string(steps), string(arts), string(rel), r.PagesPath,
		r.Status, r.Created.Unix())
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

// FinishAndArchive records the outcome and hands the finished log to the store in
// one write. The row is updated only if this runner still holds the lease, and it
// is updated to the state a reader expects: finished, with a log object id and no
// text left in the queue. Splitting these into two statements would leave a
// window where a finished run's log is neither one place nor the other.
func (s *Store) FinishAndArchive(id, owner string, exit int, logOID string, now time.Time) (bool, error) {
	status := StatusSuccess
	if exit != 0 {
		status = StatusFailed
	}
	res, err := s.db.Exec(`UPDATE runs SET status = ?, exit_code = ?, finished = ?, log = '', log_oid = ?, lease_owner = ''
		WHERE id = ? AND lease_owner = ? AND status = ?`,
		status, exit, now.Unix(), logOID, id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ValidArtifactName rejects a name that is not one downloadable filename. It is the
// same rule release artifacts use, kept here because a run artifact is named by a
// runner rather than by a person: the name becomes a URL segment and a
// Content-Disposition filename, so a slash or a control character is a bug in the
// caller, not a format to support.
func ValidArtifactName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("an artifact needs a name")
	case name == "." || name == "..":
		return fmt.Errorf("%q is not a filename", name)
	case strings.ContainsAny(name, "/\\"):
		return fmt.Errorf("artifact name %q contains a path separator", name)
	case len(name) > 200:
		return fmt.Errorf("artifact name is %d bytes, limit 200", len(name))
	case strings.ContainsAny(name, "\x00\n\r\t"):
		return fmt.Errorf("artifact name %q contains a control character", name)
	}
	return nil
}

// RecordArtifacts attaches a run's published files. The row is written only while
// this runner still holds the lease, so a runner that lost the job cannot attach
// outputs nobody will look at; the primary key makes a retry of the same attempt
// idempotent.
func (s *Store) RecordArtifacts(id, owner string, arts []Artifact) (bool, error) {
	if len(arts) == 0 {
		return true, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var status, leaseOwner string
	if err := tx.QueryRow(`SELECT status, lease_owner FROM runs WHERE id = ?`, id).
		Scan(&status, &leaseOwner); err != nil {
		return false, err
	}
	if status != StatusRunning || leaseOwner != owner {
		return false, nil // the lease is gone: report nothing
	}
	for _, a := range arts {
		if _, err := tx.Exec(`INSERT INTO run_artifacts (run_id, name, oid, size) VALUES (?, ?, ?, ?)
			ON CONFLICT(run_id, name) DO UPDATE SET oid = excluded.oid, size = excluded.size`,
			id, a.Name, a.OID, a.Size); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// Artifacts lists what a run published, by name.
func (s *Store) Artifacts(id string) ([]Artifact, error) {
	rows, err := s.db.Query(`SELECT name, oid, size FROM run_artifacts WHERE run_id = ? ORDER BY name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Artifact
	for rows.Next() {
		var a Artifact
		if err := rows.Scan(&a.Name, &a.OID, &a.Size); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ArtifactOIDs names every object a run artifact points at, for the sweep. An
// artifact is reachable because a row says so, not because a ref does: the queue
// is the only index a build output has.
func (s *Store) ArtifactOIDs() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT oid FROM run_artifacts`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var oid string
		if err := rows.Scan(&oid); err != nil {
			return nil, err
		}
		out = append(out, oid)
	}
	return out, rows.Err()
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
		artifacts, release_artifacts, pages_path, tag, tag_annotated, status, attempts, lease_owner, lease_until, created, started, finished, exit_code, log, log_oid
		FROM runs WHERE id = ?`, id)
	return scanRun(row)
}

// ForSHA returns the newest run per (workflow, job) for a commit, so a gate can
// ask "did every job pass for this exact sha".
func (s *Store) ForSHA(repo, sha string) (map[string]*Run, error) {
	rows, err := s.db.Query(`SELECT id, repo, ref, branch, sha, workflow, workflow_sha, job, steps,
		artifacts, release_artifacts, pages_path, tag, tag_annotated, status, attempts, lease_owner, lease_until, created, started, finished, exit_code, log, log_oid
		FROM runs WHERE repo = ? AND sha = ? AND ref LIKE 'refs/heads/%' ORDER BY created`, repo, sha)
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
		artifacts, release_artifacts, pages_path, tag, tag_annotated, status, attempts, lease_owner, lease_until, created, started, finished, exit_code, log, log_oid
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

// Log returns the log text a run has accumulated so far, including a finished
// run whose log was left in the queue because archiving failed.
func (s *Store) Log(id string) (string, error) {
	var text string
	err := s.db.QueryRow(`SELECT log FROM runs WHERE id = ?`, id).Scan(&text)
	return text, err
}

// SetLogOID records that a run's log now lives in the content-addressed store
// and clears the copy in the queue. The log is immutable after Finish, so the
// object id is the whole record.
func (s *Store) SetLogOID(id, oid string) error {
	_, err := s.db.Exec(`UPDATE runs SET log_oid = ?, log = '' WHERE id = ?`, oid, id)
	return err
}

// LogOIDs lists archived logs: garbage collection treats them as roots, because
// no git ref reaches them.
func (s *Store) LogOIDs() ([]string, error) {
	rows, err := s.db.Query(`SELECT log_oid FROM runs WHERE log_oid != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var oid string
		if err := rows.Scan(&oid); err != nil {
			return nil, err
		}
		out = append(out, oid)
	}
	return out, rows.Err()
}

func scanRun(row scannable) (*Run, error) {
	var r Run
	var steps, artifacts, releaseArtifacts string
	var tagAnnotated int
	var leaseUntil, created, started, finished int64
	if err := row.Scan(&r.ID, &r.Repo, &r.Ref, &r.Branch, &r.SHA, &r.Workflow, &r.WorkflowSHA,
		&r.Job, &steps, &artifacts, &releaseArtifacts, &r.PagesPath, &r.Tag, &tagAnnotated,
		&r.Status, &r.Attempts, &r.LeaseOwner, &leaseUntil,
		&created, &started, &finished, &r.ExitCode, &r.Log, &r.LogOID); err != nil {
		return nil, err
	}
	r.TagAnnotated = tagAnnotated != 0
	if releaseArtifacts != "" {
		if err := json.Unmarshal([]byte(releaseArtifacts), &r.ReleaseArtifacts); err != nil {
			return nil, fmt.Errorf("runs: %s: bad release artifact list: %w", r.ID, err)
		}
	}
	if err := json.Unmarshal([]byte(steps), &r.Steps); err != nil {
		return nil, fmt.Errorf("runs: %s: bad step list: %w", r.ID, err)
	}
	if artifacts != "" {
		if err := json.Unmarshal([]byte(artifacts), &r.Artifacts); err != nil {
			return nil, fmt.Errorf("runs: %s: bad artifact list: %w", r.ID, err)
		}
	}
	r.LeaseUntil = unix(leaseUntil)
	r.Created = unix(created)
	r.Started = unix(started)
	r.Finished = unix(finished)
	return &r, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func unix(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0).UTC()
}

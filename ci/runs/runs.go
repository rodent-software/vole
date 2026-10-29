// Package runs is the CI job queue and the durable record of finished attempts.
//
// A run that is waiting, leased or running exists only here, because it has not
// happened yet. When one finishes, the runner sends its record over the same SSH
// channel that leased the job, and RecordAttempt stores the attempt, its steps and
// artifacts, and the run's result in one transaction. The metadata branch is no
// longer involved: CI history is instance-local, so data/runs.db is a source that
// must be backed up rather than a read model that can be rebuilt from Git.
//
// Pending work is derived from the refs: ref_cursors records the tip each ref had
// when its work was queued, and the server queues whatever a ref names that the
// queue has not seen — so the push spool is the fast path and the refs are the
// reconciliation.
//
// Delivery is at-least-once. A runner takes a lease, heartbeats while it works,
// and finishes; a lease that expires means the runner died, and the job goes back
// on the queue for somebody else.
package runs

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/forge/repo"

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
// store; the record on the metadata branch names them with a pointer, and this
// row mirrors the newest attempt so a download needs no tree walk.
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
	// StepsSHA is the digest of the pinned steps, recorded when the run is queued.
	// It is what a runner's attestation covers, so "what ran" is the steps and not
	// merely the workflow file they were read from.
	StepsSHA string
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
	// Env is the environment the job declared, pinned when the run was queued. It is
	// delivered to the runner with the lease so a step sees exactly what the pushed
	// workflow asked for, including a cache path the runner mounted but did not pick
	// for it.
	Env        map[string]string
	Status     string
	Attempts   int
	LeaseOwner string
	LeaseUntil time.Time
	Created    time.Time
	Started    time.Time
	Finished   time.Time
	ExitCode   int
	// Log is a log held as text in the queue row. Nothing writes it any more: a
	// log is uploaded to the object store by the runner that wrote it, because the
	// account that produced the bytes is the one that can attest to them. The
	// column survives so runs recorded before that change stay readable.
	Log string
	// LogOID is the object id of the newest attempt's log. It is read from
	// run_logs (see logOIDExpr) and falls back to the column of the same name,
	// which only old rows have.
	LogOID string
	// OS and Arch are the machine that ran the newest attempt, mirrored from its
	// record so a page needs no tree walk. Empty for runs recorded before the
	// machine was recorded.
	OS   string
	Arch string
	// Image is the image requirement pinned when the run was queued: a registry
	// reference or "file:<name>" for a definition under .vole/images. ImageFile,
	// ImageDefinition, and ImageSHA are set for the latter, so the runner builds the
	// exact definition the run was queued from.
	Image           string
	ImageFile       string
	ImageDefinition string
	ImageSHA        string
	// Runtime is the container runtime the newest attempt ran in, mirrored from its
	// record. Empty for records written before the environment was recorded.
	Runtime string
}

// Duration is the wall-clock time from the first lease to the finish. A queued run
// has no duration yet; a running one is measured to now so a page can show that it
// is still going rather than a stale zero.
func (r *Run) Duration() time.Duration {
	if r.Started.IsZero() {
		return 0
	}
	end := r.Finished
	if end.IsZero() {
		end = time.Now().UTC()
	}
	if end.Before(r.Started) {
		return 0
	}
	return end.Sub(r.Started)
}

// Wait is the time between enqueue and the first lease. A queued run is measured to
// now, because "waiting for a runner" is the useful number while it waits.
func (r *Run) Wait() time.Duration {
	if r.Created.IsZero() {
		return 0
	}
	end := r.Started
	if end.IsZero() {
		end = r.Finished
	}
	if end.IsZero() {
		end = time.Now().UTC()
	}
	if end.Before(r.Created) {
		return 0
	}
	return end.Sub(r.Created)
}

type Store struct {
	db *sql.DB
	// work is closed and replaced whenever a run may have become available, so an
	// idle lease can park instead of polling. It is in-process on purpose: one
	// `vole serve` owns this database, and the wait is a courtesy to idle runners,
	// never a durability mechanism — a missed wake-up costs one poll interval.
	workMu sync.Mutex
	work   chan struct{}
}

func Open(path string) (*Store, error) {
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	s := &Store{db: db, work: make(chan struct{})}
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
  log          TEXT NOT NULL DEFAULT '',
  os           TEXT NOT NULL DEFAULT '',
  arch         TEXT NOT NULL DEFAULT '',
  image            TEXT NOT NULL DEFAULT '',
  image_file       TEXT NOT NULL DEFAULT '',
  image_definition TEXT NOT NULL DEFAULT '',
  image_sha        TEXT NOT NULL DEFAULT '',
  runtime          TEXT NOT NULL DEFAULT '',
  env              TEXT NOT NULL DEFAULT '{}'
);
CREATE UNIQUE INDEX IF NOT EXISTS runs_once ON runs(repo, ref, sha, workflow, job);
-- run_labels is the machine a queued job asks for, pinned at enqueue like the steps and
-- the artifact patterns. It is queue state, not history: a finished run's requirement is
-- recoverable from the pinned workflow blob, so nothing needs to rebuild these rows.
CREATE TABLE IF NOT EXISTS run_labels (
  run_id TEXT NOT NULL,
  label  TEXT NOT NULL,
  PRIMARY KEY (run_id, label)
);
CREATE INDEX IF NOT EXISTS run_labels_label ON run_labels(label);
CREATE TABLE IF NOT EXISTS run_artifacts (
  run_id TEXT NOT NULL,
  name   TEXT NOT NULL,
  oid    TEXT NOT NULL,
  size   INTEGER NOT NULL,
  PRIMARY KEY (run_id, name)
);
CREATE TABLE IF NOT EXISTS run_attestations (
  run_id      TEXT NOT NULL,
  attempt     INTEGER NOT NULL,
  signer      TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  payload     BLOB NOT NULL,
  signature   BLOB NOT NULL,
  commit_id   TEXT NOT NULL DEFAULT '',
  created     INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, attempt)
);
CREATE TABLE IF NOT EXISTS run_logs (
  run_id  TEXT NOT NULL,
  attempt INTEGER NOT NULL,
  oid     TEXT NOT NULL,
  size    INTEGER NOT NULL,
  created INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, attempt)
);
-- run_attempts is the durable record of a finished attempt. It replaces the files
-- that used to live under runs/ on the metadata branch. A row is inserted once and
-- never rewritten; digest makes a retried finish idempotent without trusting the
-- bytes to be in the same order.
CREATE TABLE IF NOT EXISTS run_attempts (
  run_id       TEXT NOT NULL,
  attempt      INTEGER NOT NULL,
  repo         TEXT NOT NULL,
  ref          TEXT NOT NULL,
  sha          TEXT NOT NULL,
  workflow     TEXT NOT NULL,
  workflow_sha TEXT NOT NULL,
  job          TEXT NOT NULL,
  steps_sha    TEXT NOT NULL,
  exit         INTEGER NOT NULL,
  finished     INTEGER NOT NULL,
  signer       TEXT NOT NULL,
  os           TEXT NOT NULL DEFAULT '',
  arch         TEXT NOT NULL DEFAULT '',
  image        TEXT NOT NULL DEFAULT '',
  image_file   TEXT NOT NULL DEFAULT '',
  image_sha    TEXT NOT NULL DEFAULT '',
  runtime      TEXT NOT NULL DEFAULT '',
  log_oid      TEXT NOT NULL DEFAULT '',
  log_size     INTEGER NOT NULL DEFAULT 0,
  digest       TEXT NOT NULL,
  created      INTEGER NOT NULL,
  PRIMARY KEY (run_id, attempt)
);
CREATE TABLE IF NOT EXISTS run_steps (
  run_id     TEXT NOT NULL,
  attempt    INTEGER NOT NULL,
  number     INTEGER NOT NULL,
  name       TEXT NOT NULL,
  started    INTEGER NOT NULL,
  finished   INTEGER NOT NULL,
  exit       INTEGER NOT NULL,
  log_offset INTEGER NOT NULL,
  log_size   INTEGER NOT NULL,
  PRIMARY KEY (run_id, attempt, number)
);
CREATE TABLE IF NOT EXISTS run_attempt_artifacts (
  run_id  TEXT NOT NULL,
  attempt INTEGER NOT NULL,
  name    TEXT NOT NULL,
  oid     TEXT NOT NULL,
  size    INTEGER NOT NULL,
  PRIMARY KEY (run_id, attempt, name)
);
CREATE INDEX IF NOT EXISTS runs_state ON runs(status, lease_until);
CREATE INDEX IF NOT EXISTS runs_repo ON runs(repo, created DESC);
-- ref_cursors is the last tip of a ref whose work was queued. It is what lets the
-- server ask the refs what is owed instead of trusting a spool file it may never
-- have written: the ref is the durable statement that a commit is live, and a tip
-- the queue has not seen is work owed.
CREATE TABLE IF NOT EXISTS ref_cursors (
  repo TEXT NOT NULL,
  ref  TEXT NOT NULL,
  sha  TEXT NOT NULL,
  seen INTEGER NOT NULL,
  PRIMARY KEY (repo, ref)
);
-- ci_approvals is the maintainer's consent for one contributor tip. It is keyed by
-- the exact commit, so a new push needs a new decision. The row is durable across a
-- queue rebuild; without it reconciliation would either run untrusted code or never
-- notice a tip the operator already approved.
CREATE TABLE IF NOT EXISTS ci_approvals (
  repo     TEXT NOT NULL,
  ref      TEXT NOT NULL,
  sha      TEXT NOT NULL,
  approver TEXT NOT NULL,
  created  INTEGER NOT NULL,
  PRIMARY KEY (repo, ref, sha)
);
-- runner_sessions is presence, not history: one row per connected runner, dropped
-- when its channel closes. It is written by events a runner already sends (connect,
-- lease, heartbeat, finish), so showing who is connected and what they are building
-- needs no new traffic and no reach into the SSH server from the web.
CREATE TABLE IF NOT EXISTS runner_sessions (
  session   TEXT PRIMARY KEY,
  account   TEXT NOT NULL,
  repo      TEXT NOT NULL DEFAULT '',
  run_id    TEXT NOT NULL DEFAULT '',
  labels    TEXT NOT NULL DEFAULT '[]',
  connected INTEGER NOT NULL,
  last_seen INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS runner_sessions_seen ON runner_sessions(last_seen);`); err != nil {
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
		`ALTER TABLE runs ADD COLUMN steps_sha TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN os TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN arch TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN image TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN image_file TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN image_definition TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN image_sha TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN runtime TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE runs ADD COLUMN env TEXT NOT NULL DEFAULT '{}'`,
		`ALTER TABLE runner_sessions ADD COLUMN labels TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE run_attestations ADD COLUMN commit_id TEXT NOT NULL DEFAULT ''`,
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

// Work returns a channel that is closed when a run may have been queued. A caller
// that finds nothing to do takes this channel before asking again, so an idle runner
// costs a parked goroutine instead of a query every couple of seconds.
//
// It is a hint, not a queue: the channel says "look again", and only the lease
// decides what, if anything, is handed out.
func (s *Store) Work() <-chan struct{} {
	s.workMu.Lock()
	defer s.workMu.Unlock()
	return s.work
}

// notify wakes every parked lease. It is called after the row that made the work
// visible is committed, so a waiter that loses the race and re-queries still sees it.
func (s *Store) notify() {
	s.workMu.Lock()
	defer s.workMu.Unlock()
	close(s.work)
	s.work = make(chan struct{})
}

// Enqueue adds a run, reporting false when an identical one already exists. The
// unique index is what makes ingestion idempotent: the spool may be read twice
// after a crash, and a push that was already queued must not run twice.
//
// labels are the `runs-on` labels the job requires, and they are a separate argument
// rather than a field on Run because they are lease-time policy, not part of what a
// run is: Run is what a reader sees, and every reader (a gate, a page, a record
// rebuild) would be looking at a field that only a lease ever consulted. Passing them
// explicitly also means the two callers that know them — the spool and the reconcile
// pass, both holding the workflow job — cannot forget them silently.
func (s *Store) Enqueue(r Run, labels []string) (bool, error) {
	steps, err := json.Marshal(r.Steps)
	if err != nil {
		return false, err
	}
	r.StepsSHA = StepDigest(string(steps))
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
	env, err := json.Marshal(r.Env)
	if err != nil {
		return false, err
	}
	// The row and its labels are one fact: a run that exists with no labels would be
	// leasable by a machine the job never asked for. Hence the transaction.
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT OR IGNORE INTO runs
		(id, repo, ref, branch, tag, tag_annotated, sha, workflow, workflow_sha, job, steps, steps_sha,
		 image, image_file, image_definition, image_sha,
		 artifacts, release_artifacts, pages_path, env, status, created)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.Repo, r.Ref, r.Branch, r.Tag, boolInt(r.TagAnnotated), r.SHA, r.Workflow,
		r.WorkflowSHA, r.Job, string(steps), r.StepsSHA,
		r.Image, r.ImageFile, r.ImageDefinition, r.ImageSHA,
		string(arts), string(rel), r.PagesPath, string(env), r.Status, r.Created.Unix())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, nil // already queued; its labels are already pinned with it
	}
	// Labels are pinned with the run rather than read from the workflow at lease time,
	// for the same reason the steps and the artifact patterns are: a workflow edited
	// after enqueue must not change where an already-queued job is allowed to run.
	for _, label := range labels {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO run_labels(run_id, label) VALUES (?, ?)`,
			r.ID, label); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	// New work is on the queue: wake the runners parked on the lease.
	s.notify()
	return true, nil
}

// RenameRepo moves a repository's queue rows to its new name. Queue rows are keyed by
// name rather than by the repository's stable id, so without this a rename strands
// every queued job under a name no runner is ever told about (the lease filters by the
// repositories an account may run, which lists the new name), and the ref cursors stay
// behind so the next reconciliation queues the current tips a second time. A rename
// refuses a name that is already taken, so the unique index cannot collide.
func (s *Store) RenameRepo(oldName, newName string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		`UPDATE runs SET repo = ? WHERE repo = ?`,
		`UPDATE ref_cursors SET repo = ? WHERE repo = ?`,
		`UPDATE runner_sessions SET repo = ? WHERE repo = ?`,
		`UPDATE ci_approvals SET repo = ? WHERE repo = ?`,
	} {
		if _, err := tx.Exec(stmt, newName, oldName); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CancelQueued retires one waiting run. Running work is not interrupted: the
// runner holding the lease has already started, and the queue cannot stop a
// process it does not own.
func (s *Store) CancelQueued(id, repo string, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE runs SET status = ?, finished = ?, lease_owner = '', lease_until = 0
		WHERE id = ? AND repo = ? AND status = ?`,
		StatusCanceled, now.Unix(), id, repo, StatusQueued)
	if err != nil {
		return false, fmt.Errorf("runs: cancel %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("runs: cancel %s: %w", id, err)
	}
	return n > 0, nil
}

// Requeue puts a finished run back on the queue as another attempt. It is a
// rerun of the same pinned job, not a new row: the unique index keeps one run per
// (repo, ref, sha, workflow, job), and attempts already have their own logs and
// attestations. Attempts is left alone so the cap still applies.
func (s *Store) Requeue(id, repo string, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE runs SET status = ?, created = ?, started = 0, finished = 0,
		exit_code = -1, log = '', lease_owner = '', lease_until = 0
		WHERE id = ? AND repo = ? AND status IN (?, ?, ?)`,
		StatusQueued, now.Unix(), id, repo, StatusSuccess, StatusFailed, StatusCanceled)
	if err != nil {
		return false, fmt.Errorf("runs: requeue %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("runs: requeue %s: %w", id, err)
	}
	if n > 0 {
		s.notify()
	}
	return n > 0, nil
}

// Labels returns the runner labels pinned with a run.
func (s *Store) Labels(id string) ([]string, error) {
	rows, err := s.db.Query(`SELECT label FROM run_labels WHERE run_id=? ORDER BY label`, id)
	if err != nil {
		return nil, fmt.Errorf("runs: labels: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			return nil, fmt.Errorf("runs: labels: %w", err)
		}
		out = append(out, label)
	}
	return out, rows.Err()
}

// CancelSuperseded retires the queued runs of a ref that a newer tip replaced. Only
// waiting rows are touched: a job that is already running is not interrupted, because
// a canceled build is a different promise from a build nobody started. The caller
// decides when a push supersedes anything at all.
func (s *Store) CancelSuperseded(repo, ref, keep string, now time.Time) (int, error) {
	res, err := s.db.Exec(`UPDATE runs SET status = ?, finished = ?, lease_owner = '', lease_until = 0
		WHERE repo = ? AND ref = ? AND sha <> ? AND status = ?`,
		StatusCanceled, now.Unix(), repo, ref, keep, StatusQueued)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// Session is one connected runner as the queue sees it: who it authenticated as,
// what it is building (if anything), and when it was last heard from. Presence is a
// derived fact about live channels, so a row that stops being refreshed is a runner
// that went away without closing cleanly — readers apply their own freshness window.
type Session struct {
	ID        string
	Name      string
	Repo      string
	RunID     string
	Connected time.Time
	LastSeen  time.Time
	// Labels are what this runner says it is (--label), so the page can answer the
	// question targeting creates: a job waiting for a machine nobody connected has.
	Labels []string
}

// TouchSession records that a runner is connected and alive. One row per channel, so
// a pool of three runners on one account shows as three rows rather than one.
//
// labels is the set the runner reports; nil leaves whatever the row already says, so
// the paths that have no opinion (a heartbeat, the row created at connect) do not
// erase what a lease request recorded. An empty but non-nil list clears them, which is
// a runner that reported itself as unlabelled.
func (s *Store) TouchSession(session, name string, labels []string, now time.Time) error {
	var encoded any // nil means "leave it alone"
	if labels != nil {
		b, err := json.Marshal(labels)
		if err != nil {
			return err
		}
		encoded = string(b)
	}
	_, err := s.db.Exec(`INSERT INTO runner_sessions(session, account, labels, connected, last_seen)
		VALUES (?,?,COALESCE(?, '[]'),?,?)
		ON CONFLICT(session) DO UPDATE SET account = excluded.account, last_seen = excluded.last_seen,
		  labels = COALESCE(?, runner_sessions.labels)`,
		session, name, encoded, now.Unix(), now.Unix(), encoded)
	return err
}

// SessionWorking marks the run a session is building, so the page can link to it
// instead of saying "busy" and leaving the reader to guess.
func (s *Store) SessionWorking(session, repo, runID string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE runner_sessions SET repo = ?, run_id = ?, last_seen = ? WHERE session = ?`,
		repo, runID, now.Unix(), session)
	return err
}

// SessionIdle clears the run: the lease is closed and the runner is waiting again.
func (s *Store) SessionIdle(session string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE runner_sessions SET repo = '', run_id = '', last_seen = ? WHERE session = ?`,
		now.Unix(), session)
	return err
}

// DropSession forgets a channel that closed. It is presence, so a clean disconnect
// leaves nothing behind; a crash is aged out by PruneSessions instead.
func (s *Store) DropSession(session string) error {
	_, err := s.db.Exec(`DELETE FROM runner_sessions WHERE session = ?`, session)
	return err
}

// Sessions lists the runners last heard from since the given time, busiest first —
// somebody looking for "what is my CI doing" wants the working runners at the top.
func (s *Store) Sessions(since time.Time) ([]Session, error) {
	rows, err := s.db.Query(`SELECT session, account, repo, run_id, labels, connected, last_seen
		FROM runner_sessions WHERE last_seen >= ?
		ORDER BY (run_id = '') , last_seen DESC`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var ses Session
		var labels string
		var connected, seen int64
		if err := rows.Scan(&ses.ID, &ses.Name, &ses.Repo, &ses.RunID, &labels, &connected, &seen); err != nil {
			return nil, err
		}
		if labels != "" {
			if err := json.Unmarshal([]byte(labels), &ses.Labels); err != nil {
				return nil, fmt.Errorf("runs: session %s: bad label list: %w", ses.ID, err)
			}
		}
		ses.Connected = unix(connected)
		ses.LastSeen = unix(seen)
		out = append(out, ses)
	}
	return out, rows.Err()
}

// PruneSessions forgets runners that have not been heard from in a long time, which
// is the only trace a killed process leaves.
func (s *Store) PruneSessions(before time.Time) (int, error) {
	res, err := s.db.Exec(`DELETE FROM runner_sessions WHERE last_seen < ?`, before.Unix())
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// Depth is how much work one repository has waiting and running.
type Depth struct {
	Queued  int
	Running int
}

// QueueByRepo counts the work in flight per repository. It is what a runner page
// shows beside the runners themselves: "nobody is connected and eleven jobs are
// waiting" is the sentence somebody needs when a build does not start.
func (s *Store) QueueByRepo() (map[string]Depth, error) {
	rows, err := s.db.Query(`SELECT repo,
		  SUM(CASE WHEN status = ? THEN 1 ELSE 0 END),
		  SUM(CASE WHEN status = ? THEN 1 ELSE 0 END)
		FROM runs WHERE status IN (?, ?)
		GROUP BY repo`,
		StatusQueued, StatusRunning, StatusQueued, StatusRunning)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Depth{}
	for rows.Next() {
		var repo string
		var d Depth
		if err := rows.Scan(&repo, &d.Queued, &d.Running); err != nil {
			return nil, err
		}
		out[repo] = d
	}
	return out, rows.Err()
}

// Cursors returns the tip each of a repository's refs had when its work was last
// queued. A ref that is missing has never been reconciled, which is treated as work
// owed rather than as "nothing to do": the refs are the only durable statement that
// a commit is live.
func (s *Store) Cursors(repo string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT ref, sha FROM ref_cursors WHERE repo = ?`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var ref, sha string
		if err := rows.Scan(&ref, &sha); err != nil {
			return nil, err
		}
		out[ref] = sha
	}
	return out, rows.Err()
}

// SetCursor records that repo's ref has been reconciled at sha. It is written after
// the work is queued, never before: a cursor that moves ahead of the queue would
// claim a tip had been handled when it had not.
func (s *Store) SetCursor(repo, ref, sha string, now time.Time) error {
	_, err := s.db.Exec(`INSERT INTO ref_cursors(repo, ref, sha, seen) VALUES (?,?,?,?)
		ON CONFLICT(repo, ref) DO UPDATE SET sha = excluded.sha, seen = excluded.seen`,
		repo, ref, sha, now.Unix())
	return err
}

// DropCursor forgets a ref that no longer exists, so a branch recreated at a new tip
// is not compared against a cursor for the branch that used to be there.
func (s *Store) DropCursor(repo, ref string) error {
	_, err := s.db.Exec(`DELETE FROM ref_cursors WHERE repo = ? AND ref = ?`, repo, ref)
	return err
}

// AllowCI records a writer's decision that one contributor tip may run. The key is
// the commit, not the branch: a force-push or a new commit is a new decision.
func (s *Store) AllowCI(repo, ref, sha, approver string, now time.Time) error {
	if repo == "" || ref == "" || sha == "" || approver == "" {
		return errors.New("runs: an approval needs a repository, ref, sha and approver")
	}
	_, err := s.db.Exec(`INSERT INTO ci_approvals(repo, ref, sha, approver, created)
VALUES (?,?,?,?,?)
ON CONFLICT(repo, ref, sha) DO UPDATE SET approver = excluded.approver, created = excluded.created`,
		repo, ref, sha, approver, now.Unix())
	if err != nil {
		return fmt.Errorf("runs: allow ci: %w", err)
	}
	return nil
}

// CIAllowed reports whether this exact contributor tip has been allowed.
func (s *Store) CIAllowed(repo, ref, sha string) (bool, error) {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM ci_approvals WHERE repo=? AND ref=? AND sha=?`,
		repo, ref, sha).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("runs: read ci approval: %w", err)
	}
	return true, nil
}

// ForgetRepo drops everything a deleted repository left in the queue: its ref
// cursors, and the runs that were queued or leased for it. Those can never be
// leased again (the repository is not in any runner's list) and have no record,
// because they never happened, so nobody can rebuild them and nobody wants them.
// Finished history stays: it is derived from records that still exist in the
// repository, should one be created under the same name.
func (s *Store) ForgetRepo(repo string) error {
	// Labels go with the rows: run_labels has no foreign key (SQLite only enforces them
	// with a pragma, and one table is not worth turning that on globally), so the
	// delete is explicit and takes the labels of the runs it removes.
	if _, err := s.db.Exec(`DELETE FROM run_labels WHERE run_id IN
		(SELECT id FROM runs WHERE repo = ? AND status IN (?, ?))`,
		repo, StatusQueued, StatusRunning); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM runs WHERE repo = ? AND status IN (?, ?)`,
		repo, StatusQueued, StatusRunning); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM ci_approvals WHERE repo = ?`, repo); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM ref_cursors WHERE repo = ?`, repo)
	return err
}

// LeaseRequest is what a runner asks the queue for. It is a struct rather than a
// parameter list because it holds lists of names: two adjacent []string arguments
// transposed positionally would silently change what a runner is willing to run,
// and nothing would fail until somebody noticed the wrong machine was busy.
type LeaseRequest struct {
	// Owner is the account the SSH channel authenticated as. It is what a heartbeat
	// and a finish are checked against, so a lease cannot be reported by a party
	// that did not take it.
	Owner string
	// Repos are the repositories this runner asks to be given work for. It may only
	// narrow: the caller intersects it with what the account's allowlists grant, so
	// naming a repository here can never reach one the account may not run. Empty
	// means "no narrowing", which is what a runner without --repos sends and what
	// keeps its list following allowlist edits instead of freezing at connect time.
	Repos []string
	// TTL is how long the lease lasts without a heartbeat.
	TTL time.Duration
	// Labels are what this runner carries. A job is only leased to a runner holding
	// every label the job asked for with `runs-on`, so a runner that is not the kind of
	// machine a job needs never sees it — the job waits for the right one instead.
	// Empty means an unlabelled runner, which only matches jobs that ask for nothing.
	Labels []string
	// MaxPerRepo bounds how many jobs one repository may have running at once; zero
	// means no bound. A repository at its cap is skipped rather than blocking the
	// lease, so the other repositories a runner may take are still served, and nil
	// then means "work exists, but not for you yet" rather than "nothing to do" —
	// the distinction Finish's wake-up exists for.
	MaxPerRepo int
}

// Lease takes the oldest queued run matching req and hands it to req.Owner until
// req.TTL elapses. It reports nil when there is nothing to do — the normal answer
// for a long-polling agent.
func (s *Store) Lease(req LeaseRequest, now time.Time) (*Run, error) {
	if len(req.Repos) == 0 {
		return nil, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(req.Repos)), ",")
	// Two runners may pick the same candidate; the conditional update is what
	// decides, so the loser simply retries against the next candidate.
	for attempt := 0; attempt < 5; attempt++ {
		var id string
		// Least busy repository first, then oldest run within it. Ordering by age alone
		// lets one repository's push burst occupy every runner on the instance; ordering
		// by in-flight count means a quiet repository is served while the busy one
		// works. id breaks ties: ULIDs sort by creation, so two pushes in the same second
		// are still handled oldest first.
		//
		// The cap is a bound on the same count the ordering uses, and it is written as
		// `? = 0 OR ...` so "no cap" stays one query shape rather than two strings that
		// can drift apart.
		//
		// The label condition is set difference, and it is a set difference rather than a
		// preference: a job that asks for linux must not run on a machine that is not
		// linux, so the job is excluded rather than ranked lower. `NOT EXISTS … NOT IN`
		// says exactly "every label this run asks for is one this runner carries", and a
		// run that asks for nothing matches every runner without a special case.
		labelCond := `AND NOT EXISTS (SELECT 1 FROM run_labels l WHERE l.run_id = r.id)`
		if len(req.Labels) > 0 {
			labelCond = `AND NOT EXISTS (SELECT 1 FROM run_labels l WHERE l.run_id = r.id
			              AND l.label NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(req.Labels)), ",") + `))`
		}
		q := `SELECT r.id FROM runs r
		      LEFT JOIN (SELECT repo, COUNT(*) AS n FROM runs WHERE status = ? GROUP BY repo) busy
		        ON busy.repo = r.repo
		      WHERE r.status = ? AND r.repo IN (` + placeholders + `)
		        AND (? = 0 OR COALESCE(busy.n, 0) < ?)
		        ` + labelCond + `
		      ORDER BY COALESCE(busy.n, 0), r.created, r.id LIMIT 1`
		sel := make([]any, 0, len(req.Repos)+len(req.Labels)+4)
		sel = append(sel, StatusRunning, StatusQueued)
		for _, repo := range req.Repos {
			sel = append(sel, repo)
		}
		sel = append(sel, req.MaxPerRepo, req.MaxPerRepo)
		for _, label := range req.Labels {
			sel = append(sel, label)
		}
		if err := s.db.QueryRow(q, sel...).Scan(&id); err != nil {
			if err == sql.ErrNoRows {
				return nil, nil
			}
			return nil, err
		}
		res, err := s.db.Exec(`UPDATE runs SET status = ?, lease_owner = ?, lease_until = ?,
			attempts = attempts + 1, started = CASE WHEN started = 0 THEN ? ELSE started END
			WHERE id = ? AND status = ?`,
			StatusRunning, req.Owner, now.Add(req.TTL).Unix(), now.Unix(), id, StatusQueued)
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
// Heartbeat extends a lease. It carries no output: a log is not streamed, because
// streaming would make the server the author of bytes the runner produced. The
// runner uploads its log to the object store when the job ends.
func (s *Store) Heartbeat(id, owner string, ttl time.Duration, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE runs SET lease_until = ?
		WHERE id = ? AND lease_owner = ? AND status = ?`,
		now.Add(ttl).Unix(), id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Finish records the outcome. A runner whose lease was taken over cannot finish
// the run; its result is reported as ignored.
func (s *Store) Finish(id, owner string, exit int, now time.Time) (bool, error) {
	status := StatusSuccess
	if exit != 0 {
		status = StatusFailed
	}
	res, err := s.db.Exec(`UPDATE runs SET status = ?, exit_code = ?, finished = ?, lease_owner = ''
		WHERE id = ? AND lease_owner = ? AND status = ?`,
		status, exit, now.Unix(), id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n > 0 {
		// A finished job frees a slot, and a slot is exactly what a repository at its
		// per-repository cap is waiting for. Without this wake-up a runner parked on
		// the cap would sit until its wait expired, even though the work is leasable
		// the moment this statement lands.
		s.notify()
	}
	return n > 0, nil
}

// RecordAttempt stores one finished attempt and moves the run to its result in one
// transaction. It is the durable record: the metadata branch no longer carries one.
//
// A retry after a lost reply finds the attempt already stored. The same bytes are
// success; different bytes for an attempt that already has a record are refused,
// because a run record is evidence, not a mutable row.
func (s *Store) RecordAttempt(id, owner string, rec Record, now time.Time) (bool, error) {
	if err := rec.Validate(); err != nil {
		return false, err
	}
	rec.Commit = ""
	digest := recordDigest(rec)
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var repoName, ref, sha, workflow, workflowSHA, job, stepsSHA string
	var image, imageFile, imageSHA, status, leaseOwner string
	var attempts int
	err = tx.QueryRow(`SELECT repo, ref, sha, workflow, workflow_sha, job, steps_sha,
		image, image_file, image_sha, status, lease_owner, attempts
		FROM runs WHERE id = ?`, id).
		Scan(&repoName, &ref, &sha, &workflow, &workflowSHA, &job, &stepsSHA,
			&image, &imageFile, &imageSHA, &status, &leaseOwner, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("runs: no run %s", id)
	}
	if err != nil {
		return false, err
	}

	var stored string
	storedErr := tx.QueryRow(`SELECT digest FROM run_attempts WHERE run_id = ? AND attempt = ?`,
		id, rec.Attempt).Scan(&stored)
	if storedErr != nil && !errors.Is(storedErr, sql.ErrNoRows) {
		return false, storedErr
	}
	already := storedErr == nil && stored == digest

	// A retry after the result was stored is a success even though the lease is
	// already closed. A different result for the same attempt is not.
	if status != StatusRunning || leaseOwner != owner || attempts != rec.Attempt {
		if already {
			return true, tx.Commit()
		}
		return false, nil
	}
	if err := checkRecord(rec, repoName, ref, sha, workflow, workflowSHA, job, stepsSHA,
		image, imageFile, imageSHA, owner); err != nil {
		return false, err
	}
	if storedErr == nil && !already {
		return false, fmt.Errorf("runs: %s attempt %d already has a different record",
			id, rec.Attempt)
	}

	if !already {
		logOID, logSize := "", int64(0)
		if rec.Log != nil {
			logOID, logSize = rec.Log.OID, rec.Log.Size
		}
		if _, err := tx.Exec(`INSERT INTO run_attempts
			(run_id, attempt, repo, ref, sha, workflow, workflow_sha, job, steps_sha,
			 exit, finished, signer, os, arch, image, image_file, image_sha, runtime,
			 log_oid, log_size, digest, created)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, rec.Attempt, rec.Repo, rec.Ref, rec.SHA, rec.Workflow, rec.WorkflowSHA,
			rec.Job, rec.StepsSHA, rec.Exit, rec.Finished.Unix(), rec.Signer,
			rec.OS, rec.Arch, rec.Image, rec.ImageFile, rec.ImageSHA, rec.Runtime,
			logOID, logSize, digest, now.Unix()); err != nil {
			return false, err
		}
		if _, err := tx.Exec(`DELETE FROM run_steps WHERE run_id = ? AND attempt = ?`,
			id, rec.Attempt); err != nil {
			return false, err
		}
		for i, step := range rec.Steps {
			if _, err := tx.Exec(`INSERT INTO run_steps
				(run_id, attempt, number, name, started, finished, exit, log_offset, log_size)
				VALUES (?,?,?,?,?,?,?,?,?)`,
				id, rec.Attempt, i+1, step.Name, step.Started.UnixNano(), step.Finished.UnixNano(),
				step.Exit, step.LogOffset, step.LogSize); err != nil {
				return false, err
			}
		}
		if _, err := tx.Exec(`DELETE FROM run_attempt_artifacts WHERE run_id = ? AND attempt = ?`,
			id, rec.Attempt); err != nil {
			return false, err
		}
		for _, a := range rec.Artifacts {
			if _, err := tx.Exec(`INSERT INTO run_attempt_artifacts
				(run_id, attempt, name, oid, size) VALUES (?,?,?,?,?)`,
				id, rec.Attempt, a.Name, a.OID, a.Size); err != nil {
				return false, err
			}
		}
		if rec.Log != nil {
			if _, err := tx.Exec(`INSERT INTO run_logs(run_id, attempt, oid, size, created)
				VALUES (?,?,?,?,?) ON CONFLICT(run_id, attempt) DO UPDATE SET
				oid = excluded.oid, size = excluded.size`,
				id, rec.Attempt, rec.Log.OID, rec.Log.Size, now.Unix()); err != nil {
				return false, err
			}
		}
		if _, err := tx.Exec(`INSERT INTO run_attestations
			(run_id, attempt, signer, fingerprint, payload, signature, commit_id, created)
			VALUES (?,?,?,'','','','',?) ON CONFLICT(run_id, attempt) DO UPDATE SET
			signer = excluded.signer, commit_id = excluded.commit_id, created = excluded.created`,
			id, rec.Attempt, rec.Signer, now.Unix()); err != nil {
			return false, err
		}
	}

	// The newest attempt is what the run page, artifact downloads and the sweep
	// read. History stays in run_attempt_artifacts.
	if _, err := tx.Exec(`DELETE FROM run_artifacts WHERE run_id = ?`, id); err != nil {
		return false, err
	}
	for _, a := range rec.Artifacts {
		if _, err := tx.Exec(`INSERT INTO run_artifacts(run_id, name, oid, size) VALUES (?,?,?,?)`,
			id, a.Name, a.OID, a.Size); err != nil {
			return false, err
		}
	}
	logOID := ""
	if rec.Log != nil {
		logOID = rec.Log.OID
	}
	res, err := tx.Exec(`UPDATE runs SET status = ?, exit_code = ?, finished = ?,
		lease_owner = '', os = ?, arch = ?, image = ?, image_file = ?, image_sha = ?,
		runtime = ?, log = '', log_oid = ?
		WHERE id = ? AND lease_owner = ? AND status = ?`,
		StatusOf(rec.Exit), rec.Exit, now.Unix(), rec.OS, rec.Arch, rec.Image,
		rec.ImageFile, rec.ImageSHA, rec.Runtime, logOID, id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		if already {
			return true, tx.Commit()
		}
		return false, nil
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.notify()
	return true, nil
}

// checkRecord keeps an attempt from describing a different job than the one the
// queue handed out, or a different account than the one holding the lease.
func checkRecord(rec Record, repoName, ref, sha, workflow, workflowSHA, job, stepsSHA,
	image, imageFile, imageSHA, owner string) error {
	switch {
	case rec.Repo != repoName:
		return fmt.Errorf("runs: the record says it ran in %q, not %s", rec.Repo, repoName)
	case rec.Ref != ref:
		return fmt.Errorf("runs: the record says ref %q, not %s", rec.Ref, ref)
	case rec.SHA != sha:
		return fmt.Errorf("runs: the record says commit %s, not %s", rec.SHA, sha)
	case rec.Workflow != workflow:
		return fmt.Errorf("runs: the record says workflow %q, not %s", rec.Workflow, workflow)
	case rec.WorkflowSHA != workflowSHA:
		return fmt.Errorf("runs: the record has a different workflow digest")
	case rec.Job != job:
		return fmt.Errorf("runs: the record says job %q, not %s", rec.Job, job)
	case rec.StepsSHA != stepsSHA:
		return fmt.Errorf("runs: the record has a different steps digest")
	case rec.Signer != owner:
		return fmt.Errorf("runs: the record names %s as the reporter, but %s reported it",
			rec.Signer, owner)
	case image != "" && (rec.Image != image || rec.ImageFile != imageFile || rec.ImageSHA != imageSHA):
		return fmt.Errorf("runs: the record describes a different image than the one queued")
	}
	return nil
}

func recordDigest(rec Record) string {
	data, _ := json.Marshal(rec)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Attempt reads one stored attempt, or nil when the database has no record for it.
func (s *Store) Attempt(id string, attempt int) (*Record, error) {
	var rec Record
	var finished int64
	var logOID string
	var logSize int64
	err := s.db.QueryRow(`SELECT repo, ref, sha, workflow, workflow_sha, job, steps_sha,
		exit, finished, signer, os, arch, image, image_file, image_sha, runtime,
		log_oid, log_size FROM run_attempts WHERE run_id = ? AND attempt = ?`,
		id, attempt).Scan(&rec.Repo, &rec.Ref, &rec.SHA, &rec.Workflow, &rec.WorkflowSHA,
		&rec.Job, &rec.StepsSHA, &rec.Exit, &finished, &rec.Signer, &rec.OS, &rec.Arch,
		&rec.Image, &rec.ImageFile, &rec.ImageSHA, &rec.Runtime, &logOID, &logSize)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.RunID = id
	rec.Attempt = attempt
	rec.Finished = time.Unix(finished, 0).UTC()
	if logOID != "" {
		rec.Log = &lfs.Pointer{OID: logOID, Size: logSize}
	}
	rows, err := s.db.Query(`SELECT name, started, finished, exit, log_offset, log_size
		FROM run_steps WHERE run_id = ? AND attempt = ? ORDER BY number`, id, attempt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var step StepResult
		var started, stepFinished int64
		if err := rows.Scan(&step.Name, &started, &stepFinished, &step.Exit,
			&step.LogOffset, &step.LogSize); err != nil {
			return nil, err
		}
		step.Started = time.Unix(0, started).UTC()
		step.Finished = time.Unix(0, stepFinished).UTC()
		rec.Steps = append(rec.Steps, step)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	arts, err := s.attemptArtifacts(id, attempt)
	if err != nil {
		return nil, err
	}
	rec.Artifacts = arts
	return &rec, nil
}

// AttemptArtifacts lists one attempt's published files, oldest name first.
func (s *Store) attemptArtifacts(id string, attempt int) ([]Artifact, error) {
	rows, err := s.db.Query(`SELECT name, oid, size FROM run_attempt_artifacts
		WHERE run_id = ? AND attempt = ? ORDER BY name`, id, attempt)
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

// NewestAttempt reads the newest stored attempt, or nil when the run has none.
func (s *Store) NewestAttempt(id string) (*Record, error) {
	var attempt sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(attempt) FROM run_attempts WHERE run_id = ?`,
		id).Scan(&attempt); err != nil {
		return nil, err
	}
	if !attempt.Valid {
		return nil, nil
	}
	return s.Attempt(id, int(attempt.Int64))
}

// LogRef is one attempt's log, as a pointer: the bytes live in the object store
// under the id the runner computed.
type LogRef struct {
	Attempt int
	OID     string
	Size    int64
	Created time.Time
}

// RecordLog names the object a runner uploaded for the attempt it is finishing.
// The row is written only while this runner still holds the lease, which is the
// same rule artifacts follow: a log from a runner that has been overtaken is not
// recorded, because another attempt already owns the run.
func (s *Store) RecordLog(id, owner, oid string, size int64, now time.Time) (bool, error) {
	res, err := s.db.Exec(`INSERT INTO run_logs(run_id, attempt, oid, size, created)
		SELECT id, attempts, ?, ?, ? FROM runs WHERE id = ? AND lease_owner = ? AND status = ?
		ON CONFLICT(run_id, attempt) DO UPDATE SET oid = excluded.oid, size = excluded.size`,
		oid, size, now.Unix(), id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RecordEnvironment mirrors the machine and container environment a runner says it
// ran the attempt on. Like the log and the artifacts, it is written only while this
// runner still holds the lease, so an overtaken runner cannot leave a claim behind.
// The claim itself is carried by the record's signature; this row only saves a page
// the walk to the tree. Empty values are written as empty rather than refused,
// because a record written by a build that does not report an environment is still a
// valid record.
func (s *Store) RecordEnvironment(id, owner, osName, arch, image, imageFile, imageSHA, runtime string) (bool, error) {
	res, err := s.db.Exec(`UPDATE runs SET os = ?, arch = ?, image = ?, image_file = ?, image_sha = ?, runtime = ?
		WHERE id = ? AND lease_owner = ? AND status = ?`,
		osName, arch, image, imageFile, imageSHA, runtime, id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RecordAttestation mirrors who reported an attempt. It is the older, separate
// mirror; RecordAttempt now writes the attestation in the same transaction as the
// result. The payload, signature and fingerprint columns belong to an earlier shape
// of this table and are written empty.
func (s *Store) RecordAttestation(id, owner string, a Attestation, now time.Time) (bool, error) {
	res, err := s.db.Exec(`INSERT INTO run_attestations(run_id, attempt, signer, fingerprint, payload, signature, commit_id, created)
		SELECT id, attempts, ?, '', '', '', ?, ? FROM runs WHERE id = ? AND lease_owner = ? AND status = ?
		ON CONFLICT(run_id, attempt) DO UPDATE SET signer = excluded.signer,
		  fingerprint = excluded.fingerprint, commit_id = excluded.commit_id`,
		a.Signer, a.CommitID, now.Unix(), id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Attestation returns the newest attempt's attestation, or nil when the run was
// finished without one. CommitID is set only for a record imported from an old
// branch; a record stored in the database is the row itself.
func (s *Store) Attestation(id string) (*Attestation, error) {
	var a Attestation
	var created int64
	err := s.db.QueryRow(`SELECT run_id, attempt, signer, commit_id, created
		FROM run_attestations WHERE run_id = ? ORDER BY attempt DESC LIMIT 1`, id).
		Scan(&a.RunID, &a.Attempt, &a.Signer, &a.CommitID, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.Created = unix(created)
	return &a, nil
}

// AttemptLogs lists a run's logs, oldest attempt first: a job that killed two
// runners has three logs, and the one that matters is usually the attempt that
// died.
func (s *Store) AttemptLogs(id string) ([]LogRef, error) {
	rows, err := s.db.Query(`SELECT attempt, oid, size, created FROM run_logs
		WHERE run_id = ? ORDER BY attempt`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogRef
	for rows.Next() {
		var l LogRef
		var created int64
		if err := rows.Scan(&l.Attempt, &l.OID, &l.Size, &created); err != nil {
			return nil, err
		}
		l.Created = unix(created)
		out = append(out, l)
	}
	return out, rows.Err()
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

// ArtifactOIDs names every object a run artifact points at, per repository, for the
// sweep. The repository matters because a store object is only fetchable through the
// repository that owns it: a sweep that knew an object was reachable somewhere would
// still have removed the one link that makes it reachable where it belongs.
func (s *Store) ArtifactOIDs() (map[string][]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT r.repo, a.oid FROM run_artifacts a
		JOIN runs r ON r.id = a.run_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var repo, oid string
		if err := rows.Scan(&repo, &oid); err != nil {
			return nil, err
		}
		out[repo] = append(out[repo], oid)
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
	if back > 0 {
		// A requeued job is work somebody can pick up right now, and the runner that
		// died is not around to poll for it.
		s.notify()
	}
	return int(back), int(n), nil
}

// logOIDExpr is the log a reader should show: the newest attempt's object, or the
// single column value written by builds from before logs became per-attempt. The
// query aliases the table as `runs`, so the subquery can be correlated.
const logOIDExpr = `COALESCE((SELECT oid FROM run_logs WHERE run_id = runs.id ORDER BY attempt DESC LIMIT 1), log_oid)`

// Get returns one run.
func (s *Store) Get(id string) (*Run, error) {
	row := s.db.QueryRow(`SELECT id, repo, ref, branch, sha, workflow, workflow_sha, job, steps, steps_sha,
		artifacts, release_artifacts, pages_path, tag, tag_annotated, status, attempts, lease_owner, lease_until, created, started, finished, exit_code, log, `+logOIDExpr+`, os, arch, image, image_file, image_definition, image_sha, runtime, env
		FROM runs WHERE id = ?`, id)
	return scanRun(row)
}

// ForSHA returns the newest run per (workflow, job) for a commit, so a gate can
// ask "did every job pass for this exact sha".
func (s *Store) ForSHA(repo, sha string) (map[string]*Run, error) {
	rows, err := s.db.Query(`SELECT id, repo, ref, branch, sha, workflow, workflow_sha, job, steps, steps_sha,
		artifacts, release_artifacts, pages_path, tag, tag_annotated, status, attempts, lease_owner, lease_until, created, started, finished, exit_code, log, `+logOIDExpr+`, os, arch, image, image_file, image_definition, image_sha, runtime, env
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
	rows, err := s.db.Query(`SELECT id, repo, ref, branch, sha, workflow, workflow_sha, job, steps, steps_sha,
		artifacts, release_artifacts, pages_path, tag, tag_annotated, status, attempts, lease_owner, lease_until, created, started, finished, exit_code, log, `+logOIDExpr+`, os, arch, image, image_file, image_definition, image_sha, runtime, env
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

// LogOIDs lists archived logs: garbage collection treats them as roots for rows
// written before logs were named by a record on the metadata branch. A record's
// log pointer is marked by the sweep's ordinary walk over the refs, so this is
// here for the rows that predate record-keeping, not for new work.
func (s *Store) LogOIDs() (map[string][]string, error) {
	// Both shapes: every attempt's log in run_logs, and the single column an older
	// build wrote. Sweeping either would delete a log somebody can still open. The
	// repository comes along because a log is only fetchable through the repository
	// whose run produced it.
	rows, err := s.db.Query(`SELECT r.repo, l.oid FROM run_logs l JOIN runs r ON r.id = l.run_id
		UNION
		SELECT repo, log_oid FROM runs WHERE log_oid != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var repo, oid string
		if err := rows.Scan(&repo, &oid); err != nil {
			return nil, err
		}
		out[repo] = append(out[repo], oid)
	}
	return out, rows.Err()
}

// Held reports whether owner still has the lease for id. A finish from a runner
// that was overtaken must not reach the branch: another attempt owns the run now.
func (s *Store) Held(id, owner string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM runs WHERE id = ? AND lease_owner = ? AND status = ?`,
		id, owner, StatusRunning).Scan(&n)
	return n > 0, err
}

// ImportLegacyRecords reads the run records still on the metadata branch and adds
// any attempt the database does not already have. Records written since CI history
// moved into the database are not on the branch, so this is idempotent and never
// deletes or overwrites a newer result. `vole admin index rebuild` calls it so an
// instance upgrading from the branch-based shape keeps its history.
func (s *Store) ImportLegacyRecords(repos []*repo.Meta, ref string) (int, error) {
	type found struct {
		rec Record
		m   *repo.Meta
	}
	var all []found
	for _, m := range repos {
		recs, err := Records(m.Git(), ref)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", m.Name, err)
		}
		for _, rec := range recs {
			if rec.Repo != "" && rec.Repo != m.Name {
				return 0, fmt.Errorf("%s: the record for run %s says it ran in %q",
					m.Name, rec.RunID, rec.Repo)
			}
			all = append(all, found{rec: rec, m: m})
		}
	}

	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	imported := 0
	for _, f := range all {
		rec := f.rec
		rec.Commit = ""
		digest := recordDigest(rec)
		logOID, logSize := "", int64(0)
		if rec.Log != nil {
			logOID, logSize = rec.Log.OID, rec.Log.Size
		}
		res, err := tx.Exec(`INSERT INTO run_attempts
			(run_id, attempt, repo, ref, sha, workflow, workflow_sha, job, steps_sha,
			 exit, finished, signer, os, arch, image, image_file, image_sha, runtime,
			 log_oid, log_size, digest, created)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(run_id, attempt) DO NOTHING`,
			rec.RunID, rec.Attempt, f.m.Name, rec.Ref, rec.SHA, rec.Workflow, rec.WorkflowSHA,
			rec.Job, rec.StepsSHA, rec.Exit, rec.Finished.Unix(), rec.Signer,
			rec.OS, rec.Arch, rec.Image, rec.ImageFile, rec.ImageSHA, rec.Runtime,
			logOID, logSize, digest, rec.Finished.Unix())
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if n == 0 {
			continue // the database already has this attempt
		}
		imported++
		for i, step := range rec.Steps {
			if _, err := tx.Exec(`INSERT INTO run_steps
				(run_id, attempt, number, name, started, finished, exit, log_offset, log_size)
				VALUES (?,?,?,?,?,?,?,?,?)`,
				rec.RunID, rec.Attempt, i+1, step.Name, step.Started.UnixNano(),
				step.Finished.UnixNano(), step.Exit, step.LogOffset, step.LogSize); err != nil {
				return 0, err
			}
		}
		for _, a := range rec.Artifacts {
			if _, err := tx.Exec(`INSERT INTO run_attempt_artifacts
				(run_id, attempt, name, oid, size) VALUES (?,?,?,?,?)`,
				rec.RunID, rec.Attempt, a.Name, a.OID, a.Size); err != nil {
				return 0, err
			}
		}
		if rec.Log != nil {
			if _, err := tx.Exec(`INSERT INTO run_logs(run_id, attempt, oid, size, created)
				VALUES (?,?,?,?,?) ON CONFLICT(run_id, attempt) DO NOTHING`,
				rec.RunID, rec.Attempt, rec.Log.OID, rec.Log.Size, rec.Finished.Unix()); err != nil {
				return 0, err
			}
		}
		if _, err := tx.Exec(`INSERT INTO run_attestations
			(run_id, attempt, signer, fingerprint, payload, signature, commit_id, created)
			VALUES (?,?,?,'','','','',?) ON CONFLICT(run_id, attempt) DO NOTHING`,
			rec.RunID, rec.Attempt, rec.Signer, rec.Finished.Unix()); err != nil {
			return 0, err
		}
	}

	// A fresh box restored from Git still needs a queue row for every run, so the
	// page and the gate can find it. A run the database already knows is left
	// alone: it may have a newer attempt than the legacy tree does.
	newest := map[string]found{}
	for _, f := range all {
		if cur, ok := newest[f.rec.RunID]; !ok || f.rec.Attempt > cur.rec.Attempt {
			newest[f.rec.RunID] = f
		}
	}
	for _, f := range newest {
		rec := f.rec
		branch, tag := "", ""
		annotated := 0
		switch {
		case strings.HasPrefix(rec.Ref, "refs/heads/"):
			branch = strings.TrimPrefix(rec.Ref, "refs/heads/")
		case strings.HasPrefix(rec.Ref, "refs/tags/"):
			tag = strings.TrimPrefix(rec.Ref, "refs/tags/")
		}
		logOID := ""
		if rec.Log != nil {
			logOID = rec.Log.OID
		}
		res, err := tx.Exec(`INSERT INTO runs
			(id, repo, ref, branch, tag, tag_annotated, sha, workflow, workflow_sha, job, steps, steps_sha,
			 artifacts, release_artifacts, pages_path, status, attempts, lease_owner, lease_until,
			 created, started, finished, exit_code, log, log_oid, os, arch,
			 image, image_file, image_definition, image_sha, runtime, env)
			VALUES (?,?,?,?,?,?,?,?,?,?,'[]',?,'[]','[]','',?,?,'',0,?,0,?,?,'',?,?,?,?,?,?,?,?,'{}')
			ON CONFLICT(id) DO NOTHING`,
			rec.RunID, f.m.Name, rec.Ref, branch, tag, annotated, rec.SHA, rec.Workflow,
			rec.WorkflowSHA, rec.Job, rec.StepsSHA, StatusOf(rec.Exit), rec.Attempt,
			rec.Finished.Unix(), rec.Finished.Unix(), rec.Exit, logOID, rec.OS, rec.Arch,
			rec.Image, rec.ImageFile, "", rec.ImageSHA, rec.Runtime)
		if err != nil {
			return 0, err
		}
		inserted, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		if inserted == 0 {
			continue
		}
		for _, a := range rec.Artifacts {
			if _, err := tx.Exec(`INSERT INTO run_artifacts(run_id, name, oid, size)
				VALUES (?,?,?,?) ON CONFLICT(run_id, name) DO UPDATE SET
				oid = excluded.oid, size = excluded.size`,
				rec.RunID, a.Name, a.OID, a.Size); err != nil {
				return 0, err
			}
		}
	}
	return imported, tx.Commit()
}

func scanRun(row scannable) (*Run, error) {
	var r Run
	var steps, artifacts, releaseArtifacts string
	var tagAnnotated int
	var leaseUntil, created, started, finished int64
	var env string
	if err := row.Scan(&r.ID, &r.Repo, &r.Ref, &r.Branch, &r.SHA, &r.Workflow, &r.WorkflowSHA,
		&r.Job, &steps, &r.StepsSHA, &artifacts, &releaseArtifacts, &r.PagesPath, &r.Tag, &tagAnnotated,
		&r.Status, &r.Attempts, &r.LeaseOwner, &leaseUntil,
		&created, &started, &finished, &r.ExitCode, &r.Log, &r.LogOID, &r.OS, &r.Arch,
		&r.Image, &r.ImageFile, &r.ImageDefinition, &r.ImageSHA, &r.Runtime, &env); err != nil {
		return nil, err
	}
	if env != "" {
		if err := json.Unmarshal([]byte(env), &r.Env); err != nil {
			return nil, fmt.Errorf("runs: %s: bad environment: %w", r.ID, err)
		}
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

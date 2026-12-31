// Package runs is the CI job queue and the durable record of finished attempts.
//
// A run that is waiting, leased or running exists only here, because it has not
// happened yet. When one finishes, the runner sends its record over the same SSH
// channel that leased the job, and RecordAttempt stores the attempt, its steps and
// artifacts, and the run's result in one transaction. The metadata branch is no
// longer involved: CI history is instance-local, so data/instance.db is a source
// that must be backed up rather than a read model that can be rebuilt from Git.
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
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/internal/artifactpath"
	"rodent.software/vole/internal/sqlstore"
)

const (
	StatusQueued   = "queued"
	StatusRunning  = "running"
	StatusSuccess  = "success"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"
	// StatusError is an attempt that ended before the job's first step ran: the
	// runner could not build the image or start the container. Nothing about the
	// commit was tested, so it is not StatusFailed and a required check does not
	// read it as a failure.
	StatusError = "error"

	// MaxAttempts stops one broken job from cycling forever: after this many
	// leases without a finish, the run is failed rather than requeued.
	MaxAttempts = 5

	// CandidateRefRoot is the server-only namespace a combined result is published
	// under. forge/landing owns that ref scheme and imports this package, so the
	// prefix is repeated here rather than imported from it.
	CandidateRefRoot = "refs/vole/candidates/"
)

// ValidStatus reports whether status is one a run row can hold. It is the check a
// caller uses before it turns a human-supplied filter into a query, so a typo reads
// as a usage mistake rather than an empty list.
var artifactNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// ValidArtifactName reports whether name can identify a named artifact set.
func ValidArtifactName(name string) bool { return artifactNameRE.MatchString(name) }

func ValidStatus(status string) bool {
	switch status {
	case StatusQueued, StatusRunning, StatusSuccess, StatusFailed, StatusCanceled, StatusError:
		return true
	}
	return false
}

type Step struct {
	Name    string `json:"name"`
	Run     string `json:"run"`
	Timeout string `json:"timeout"`
}

// Artifact is one file a finished run published. The bytes live in the object
// store; the record on the metadata branch names them with a pointer, and this
// row mirrors the newest attempt so a download needs no tree walk. Name is the
// slash-separated path the run published, not necessarily a bare filename.
type Artifact struct {
	Name string `json:"name"`
	OID  string `json:"oid"`
	Size int64  `json:"size"`
	// Mode is the file permission recorded in a named artifact's manifest. Zero on
	// a legacy artifact means 0644; on download, any execute bit yields 0755.
	Mode uint32 `json:"mode,omitempty"`
}

// ArtifactDecl is one artifact declaration pinned when a job is queued. A named
// declaration is an addressable artifact set for handoff; an unnamed one keeps the
// original flat run artifact behavior.
type ArtifactDecl struct {
	Name    string `json:"name,omitempty"`
	Path    string `json:"path"`
	Release bool   `json:"release,omitempty"`
}

// ArtifactSet is a named, immutable collection of files published by one attempt.
// The same files also appear in Record.Artifacts for the existing run download view;
// a set's manifest is the canonical digest + file list stored beside the run.
type ArtifactSet struct {
	Name  string     `json:"name"`
	Files []Artifact `json:"files"`
}

// Input is a job's pinned declaration for an artifact it receives before its
// first step. From is a producer job ID in the same workflow, or "run" for the
// triggering run of on.workflow-run.
type Input struct {
	Artifact string `json:"artifact"`
	From     string `json:"from"`
	Path     string `json:"path"`
}

// InputPin is the exact producer artifact set resolved for one consumer input.
type InputPin struct {
	Artifact        string
	From            string
	Path            string
	ProducerRun     string
	ProducerAttempt int
	ProducerJob     string
	Digest          string
}

// ArtifactSet is the persisted resolved artifact set, with its content digest.
type ResolvedArtifactSet struct {
	RunID    string
	Attempt  int
	Job      string
	Name     string
	Digest   string
	Files    []Artifact
	Workflow string
	Ref      string
	Repo     string
	SHA      string
}

type Run struct {
	ID          string
	Repo        string
	Ref         string
	Branch      string
	SHA         string
	Workflow    string
	WorkflowSHA string
	// WorkflowName, WorkflowDescription, JobName and JobDescription are the display
	// metadata pinned when the run was queued. They are what the run page shows;
	// Workflow and Job stay the stable keys. A workflow edited after enqueue cannot
	// rewrite the name under a run that already happened.
	WorkflowName        string
	WorkflowDescription string
	JobName             string
	JobDescription      string
	Job                 string
	// Trigger is the event that queued this run: push, change_request, issue,
	// comment, schedule, or workflow_dispatch. TriggerAction is its action, such as
	// opened or updated. EventPayload is the compact JSON a step reads, and
	// Occurrence is what makes two runs of the same commit distinct: a push uses the
	// empty string, while an event uses an id for that occurrence.
	Trigger       string
	TriggerAction string
	EventPayload  string
	Occurrence    string
	// Subject is the entity whose event queued the run: a change-request ID, an
	// issue ID, or an entity and comment pair. It is empty for a push, schedule, or
	// manual dispatch. A newer event for the same subject supersedes the queued runs
	// of the older one, so the subject is stored rather than parsed out of Occurrence.
	Subject string
	Steps   []Step
	// StepsSHA is the digest of the pinned steps, recorded when the run is queued.
	// It is what a runner's attestation covers, so "what ran" is the steps and not
	// merely the workflow file they were read from.
	StepsSHA string
	// Artifacts are the path patterns the run's job declared, pinned when the run
	// was queued so editing the workflow afterwards cannot change what a queued
	// run publishes.
	Artifacts []string
	// ArtifactDecls are the full declarations (name, path, release) pinned when the
	// run was queued. Artifacts and ReleaseArtifacts remain the derived path lists
	// older runners and existing views read.
	ArtifactDecls []ArtifactDecl
	// Needs names the job dependencies that must succeed before this run may be
	// leased. Inputs are the artifact inputs resolved to exact producer sets before
	// the job starts.
	Needs        []string
	Inputs       []Input
	TriggerRunID string
	// PagesPath is the directory this run publishes as the repository's site, or
	// "" when the job does not deploy one.
	PagesPath string
	// CoveragePath and CoverageFormat are the coverage declaration pinned when the
	// run was queued, or empty when the job declares none.
	CoveragePath   string
	CoverageFormat string
	// Tag is the tag a tag-triggered run was queued for, empty for a branch run.
	Tag string
	// TagAnnotated says whether that tag carries a message: a release needs one,
	// because a lightweight tag has no notes and no tagger.
	TagAnnotated bool
	// ReleaseArtifacts are the subset of the patterns that publish to the tag's
	// release as well as being this run's outputs.
	ReleaseArtifacts []string
	// Secrets are the secret names the job declared, pinned when the run was queued.
	// The values are not here: the lease resolves them, so the queue never holds one.
	Secrets []string
	// Env is the environment the job declared, pinned when the run was queued. It is
	// delivered to the runner with the lease so a step sees exactly what the pushed
	// workflow asked for, including a cache path the runner mounted but did not pick
	// for it.
	Env map[string]string
	// Network is the isolation the job asked for with `network:`, pinned when the run
	// was queued, or empty when the workflow did not say. A bridge run is only leased
	// to a runner that can provide the network; an empty or none run is leased to any
	// runner, and the runner decides what "empty" means for it.
	Network string
	// Policy, PolicyFile, PolicyDefinition and PolicySHA are the job's pinned egress
	// policy declaration. A run with a policy is only leased to a runner that can
	// enforce one, and the runner passes the pinned declaration to Paca.
	Policy           string
	PolicyFile       string
	PolicyDefinition string
	PolicySHA        string
	// Timeout is the job's budget as a duration string (`2h`), pinned when the run was
	// queued, or empty when the job does not budget one. It is the clock the steps
	// share: an edit to the workflow after enqueue cannot lengthen or shorten a
	// queued job's budget.
	Timeout string
	// RetryMaxAttempts and RetryBackoff are the job's pinned retry policy from
	// `retry:`. Zero MaxAttempts means the workflow declared no retry policy; the
	// existing lost-runner recovery cap still applies in that case. Backoff is the
	// initial delay between failed attempts and is stored in seconds.
	RetryMaxAttempts int
	RetryBackoff     time.Duration
	// NextAttemptAt is when a queued retry becomes eligible to lease, zero when the
	// run is not waiting for a retry. It is cleared when the retry becomes eligible
	// or is leased, and persisted so a server restart preserves the schedule.
	NextAttemptAt time.Time
	// Bot is the account the job acts as, pinned when the run was queued, or empty.
	// The run is issued a credential for it at lease time, so a step can write as
	// that account without holding a long-lived key.
	Bot string
	// CancelRequested says a maintainer asked a running job to stop. The queue keeps
	// the lease because the runner still holds it, and the marker is what the runner
	// sees on its next heartbeat. The marker survives the finish, so the run page can
	// tell a run stopped while it was running from one canceled in the queue.
	CancelRequested bool
	// CancelActor names the account that asked, for a queued cancel as well. The page
	// says who stopped the run; the audit log records the same decision.
	CancelActor string
	// ConcurrencyGroup is the canonical key of the workflow or job concurrency
	// group this run belongs to, empty when it declares none. ConcurrencyPolicy is
	// queue or latest; SupersededBy names the newer run that retired or stopped it.
	// NonInterruptible protects a running job from a concurrency cancellation.
	ConcurrencyGroup            string
	ConcurrencyPolicy           string
	ConcurrencyScope            string
	ConcurrencyCancelInProgress bool
	SupersededBy                string
	NonInterruptible            bool
	Status                      string
	Attempts                    int
	LeaseOwner                  string
	LeaseUntil                  time.Time
	Created                     time.Time
	Started                     time.Time
	Finished                    time.Time
	ExitCode                    int
	// Failure and FailureMessage mirror the newest attempt when it never reached the
	// job's first step: FailureSetup, and the runner's own one-line reason. A page
	// shows them so a reader does not have to open the log to learn whether the
	// machine or the commit was the problem.
	Failure        string
	FailureMessage string
	// OS and Arch are the machine that ran the newest attempt, mirrored from its
	// record so a page needs no tree walk. Empty for runs recorded before the
	// machine was recorded.
	OS   string
	Arch string
	// Image is the image requirement pinned when the run was queued: a Paca image
	// reference or "file:<name>" for a definition under .vole/images. ImageFile,
	// ImageDefinition, and ImageSHA are set for the latter, so the runner builds the
	// exact definition the run was queued from.
	Image           string
	ImageFile       string
	ImageDefinition string
	ImageSHA        string
	// ImageRepo, ImagePath, and ImageRef record which repository, path, and resolved
	// commit supplied a referenced image definition. ImageRequestedRef is the ref
	// the workflow named (a commit SHA or a branch/tag ref). Both are empty for
	// local image-file definitions.
	ImageRepo         string
	ImagePath         string
	ImageRef          string
	ImageRequestedRef string
	// SecretSources maps a delivered secret name to the caller-repository secret
	// it reads. Empty for ordinary jobs, where a secret reads itself.
	SecretSources map[string]string
	// LibraryRepo, LibraryPath, LibraryRef, and the workflow/files digests name the
	// pinned shared job definition library this job runs against. LibraryRequestedRef
	// is the ref the caller named (a commit SHA or a branch/tag ref). Empty for
	// ordinary jobs, keeping their rows and behavior unchanged.
	LibraryRepo           string
	LibraryPath           string
	LibraryRef            string
	LibraryRequestedRef   string
	LibraryWorkflowSHA    string
	LibraryWorkflowDigest string
	LibraryDigest         string
	// LibraryFiles are the exact pinned .vole/ tree the runner materializes
	// read-only for this job. Empty for ordinary jobs.
	LibraryFiles []ci.LibraryFile
	// Platform and Architecture are the guest the job asked for, pinned when the run
	// was queued. The lease only hands the run to a runner advertising the pair, and
	// the executor checks the image's own guest against it before the VM starts.
	Platform     string
	Architecture string
	// Runtime is the executor backend the newest attempt ran in, mirrored from its
	// record. Empty for records written before the environment was recorded.
	Runtime string
	// HasLog says a streamed log exists for at least one attempt. It is a display
	// hint for lists that would otherwise need a query per row; the run page reads
	// AttemptLogs when it needs the attempts themselves.
	HasLog bool
}

// SecretBinding is one declared secret alias and the caller-repository secret it
// reads, for display on run pages and in `vole run show`.
type SecretBinding struct {
	Name   string
	Source string
}

// SecretBindings returns the pinned secret alias/source pairs sorted by name.
func (r *Run) SecretBindings() []SecretBinding {
	if len(r.SecretSources) == 0 {
		return nil
	}
	names := make([]string, 0, len(r.SecretSources))
	for name := range r.SecretSources {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]SecretBinding, 0, len(names))
	for _, name := range names {
		out = append(out, SecretBinding{Name: name, Source: r.SecretSources[name]})
	}
	return out
}

// runColumns is the column list scanRun reads, in order. HasLog is an EXISTS rather
// than a stored column so a list of runs stays one query as logs come and go.
const runColumns = `id, repo, ref, branch, sha, workflow, workflow_sha, workflow_name, workflow_description, job, job_name, job_description, trigger_kind, event_action, event_payload, occurrence, subject, steps, steps_sha,
	artifacts, release_artifacts, pages_path, coverage_path, coverage_format, tag, tag_annotated, secrets, secret_sources, status, attempts, lease_owner, lease_until, created, started, finished, exit_code, os, arch, image, image_file, image_definition, image_sha, image_repo, image_path, image_ref, image_requested_ref, library_repo, library_path, library_ref, library_requested_ref, library_workflow_sha, library_workflow_digest, library_digest, library_files, platform, architecture, runtime, network, policy, policy_file, policy_definition, policy_sha, timeout, bot, env, cancel_requested, cancel_actor, failure, failure_message,
	artifact_decls, needs, inputs, trigger_run_id,
	concurrency_group, concurrency_policy, concurrency_scope, concurrency_cancel, superseded_by, non_interruptible,
	retry_max_attempts, retry_backoff, next_attempt_at,
	EXISTS (SELECT 1 FROM run_logs WHERE run_logs.run_id = runs.id)`

// WaitingForRetry reports whether the run is queued for another attempt after a
// failed attempt. The number of the failed attempt is Attempts.
func (r *Run) WaitingForRetry() bool {
	return r.Status == StatusQueued && !r.NextAttemptAt.IsZero() && r.Attempts > 0
}

// JobTitle is the job as a reader should see it: the declared display name, or the
// job ID for a run recorded before names were pinned.
func (r *Run) JobTitle() string {
	if r.JobName != "" {
		return r.JobName
	}
	return r.Job
}

// WorkflowTitle is the workflow as a reader should see it: the declared display
// name, or the workflow path for a run recorded before names were pinned.
func (r *Run) WorkflowTitle() string {
	if r.WorkflowName != "" {
		return r.WorkflowName
	}
	return r.Workflow
}

// TriggerTitle is what started the run, in the words a reader uses for the same
// action in the activity feed. A push says where it went; an event says what
// happened to the issue, change, or comment. A run from before triggers were
// pinned has none.
func (r *Run) TriggerTitle() string {
	switch r.Trigger {
	case "":
		return ""
	case "push":
		if r.TriggerAction == "combined" {
			return "combined result"
		}
		switch {
		case r.Tag != "":
			return "pushed tag " + r.Tag
		case r.Branch != "":
			return "pushed to " + r.Branch
		default:
			return "pushed"
		}
	case "change_request":
		switch r.TriggerAction {
		case "opened":
			return "opened change"
		case "updated":
			return "updated change"
		case "ready":
			return "marked change ready"
		case "conflicted":
			return "found merge conflict"
		case "closed":
			return "closed change"
		case "merged":
			return "merged change"
		}
	case "change_request_review":
		switch r.TriggerAction {
		case "submitted":
			return "submitted review"
		}
	case "issue":
		switch r.TriggerAction {
		case "opened":
			return "opened issue"
		case "edited":
			return "edited issue"
		case "assigned":
			return "assigned issue"
		case "closed":
			return "closed issue"
		case "reopened":
			return "reopened issue"
		}
	case "comment":
		switch r.TriggerAction {
		case "created":
			return "commented"
		case "edited":
			return "edited a comment"
		case "deleted":
			return "deleted a comment"
		}
	case "schedule":
		return "scheduled"
	case "workflow_dispatch":
		return "started manually"
	case "workflow_run":
		switch r.TriggerAction {
		case "succeeded":
			return "after a successful run"
		case "failed":
			return "after a failed run"
		case "canceled":
			return "after a canceled run"
		}
	}
	// An event this binary does not know about still says what it was rather than
	// disappearing from the row.
	title := strings.ReplaceAll(strings.TrimSpace(r.Trigger), "_", " ")
	if action := strings.ReplaceAll(strings.TrimSpace(r.TriggerAction), "_", " "); action != "" {
		title += " " + action
	}
	return title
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

// Total is the whole time from enqueue to finish: the queue wait and the run are
// one job, so a finished row shows the number both phases add up to. A run still
// in progress is measured to now, which is its wait plus its run so far.
func (r *Run) Total() time.Duration {
	if r.Created.IsZero() {
		return 0
	}
	end := r.Finished
	if end.IsZero() {
		end = time.Now().UTC()
	}
	if end.Before(r.Created) {
		return 0
	}
	return end.Sub(r.Created)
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
	// draining stops new leases while the server shuts down. Jobs that already
	// hold a lease keep it: their runners may still report a result, and closing
	// the connection underneath them is what makes a deploy throw away good work.
	draining atomic.Bool
	// OnArm, when set, is called after a merge-when-ready intent is recorded. The
	// worker that lands armed requests wakes on it rather than on its timer, and
	// the callers (a browser write, a merged request over SSH) stay unaware of the
	// worker. A nil hook just means nobody is waiting to look.
	OnArm func()
}

func Open(path string) (*Store, error) {
	d, err := sqlstore.Open(path, sqlstore.Options{MaxConns: 4})
	if err != nil {
		return nil, err
	}
	s := &Store{db: d, work: make(chan struct{})}
	if err := s.migrate(); err != nil {
		d.Close()
		return nil, err
	}
	return s, nil
}

// queueSchemaVersion is the shape of the queue tables. instance.db is shared
// with the roster, the access rules, and the rest of the instance, so the
// version is a row keyed by component rather than PRAGMA user_version, which
// describes the whole file.
const queueSchemaVersion = 15

// migrate creates or upgrades the queue schema once per database.
//
// Before this gate every open dropped and rebuilt the runs_once index. The push
// hook opens the queue to answer a required-check gate, so an ordinary push to a
// protected branch rewrote an index over the whole run history while the server
// was committing a lease.
//
// The schema, the column additions, the indexes, and the version row commit in
// one transaction, so a crash leaves the database at the previous version rather
// than half upgraded.
func (s *Store) migrate() error {
	version, err := queueVersion(s.db)
	if err != nil {
		return err
	}
	if version >= queueSchemaVersion {
		return nil
	}
	return sqlstore.RetryBusy(func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		// Another process may have migrated while this one waited for the lock.
		version, err := queueVersion(tx)
		if err != nil {
			return err
		}
		if version >= queueSchemaVersion {
			return nil
		}
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		// Older databases predate the archived log and the artifact declarations.
		// SQLite has no ADD COLUMN IF NOT EXISTS, so the duplicate-column answer is
		// the check. This runs once per database rather than on every open.
		for _, alter := range []string{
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
			`ALTER TABLE runs ADD COLUMN image_repo TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN image_path TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN image_ref TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN image_requested_ref TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN image_repo TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN image_path TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN image_ref TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN image_requested_ref TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN secret_sources TEXT NOT NULL DEFAULT '{}'`,
			`ALTER TABLE runs ADD COLUMN library_repo TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN library_path TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN library_ref TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN library_requested_ref TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN library_workflow_sha TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN library_workflow_digest TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN library_digest TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN library_files TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE run_attempts ADD COLUMN library_repo TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN library_path TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN library_ref TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN library_requested_ref TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN library_workflow_sha TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN library_workflow_digest TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN library_digest TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN platform TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN architecture TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN runtime TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN network TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN policy TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN policy_file TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN policy_definition TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN policy_sha TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN timeout TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN bot TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN env TEXT NOT NULL DEFAULT '{}'`,
			`ALTER TABLE runs ADD COLUMN cancel_requested INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE runs ADD COLUMN cancel_actor TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN secrets TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE run_attempts ADD COLUMN secrets TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE run_artifacts ADD COLUMN mode INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE run_attempt_artifacts ADD COLUMN mode INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE runs ADD COLUMN workflow_name TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN workflow_description TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN job_name TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN job_description TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN trigger_kind TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN event_action TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN event_payload TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN occurrence TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN subject TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runner_sessions ADD COLUMN labels TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE runner_sessions ADD COLUMN guests TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE runner_sessions ADD COLUMN network TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runner_sessions ADD COLUMN repo_filter TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE runner_sessions ADD COLUMN version TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runner_sessions ADD COLUMN host TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runner_sessions ADD COLUMN host_platform TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attestations ADD COLUMN commit_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN failure TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN failure_message TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN failure TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE run_attempts ADD COLUMN failure_message TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN coverage_path TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN coverage_format TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN artifact_decls TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE runs ADD COLUMN needs TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE runs ADD COLUMN inputs TEXT NOT NULL DEFAULT '[]'`,
			`ALTER TABLE runs ADD COLUMN trigger_run_id TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN concurrency_group TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN concurrency_policy TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN concurrency_scope TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN concurrency_cancel INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE runs ADD COLUMN superseded_by TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE runs ADD COLUMN non_interruptible INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE runs ADD COLUMN retry_max_attempts INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE runs ADD COLUMN retry_backoff INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE runs ADD COLUMN next_attempt_at INTEGER NOT NULL DEFAULT 0`,
		} {
			if _, err := tx.Exec(alter); err != nil &&
				!strings.Contains(err.Error(), "duplicate column name") {
				return err
			}
		}
		// services was removed when the workflow field was: a Paca VM has no
		// sidecar to start one in. A queue from before the removal still has the
		// column and a fresh one never did, so a missing column is not an error.
		if _, err := tx.Exec(`ALTER TABLE runs DROP COLUMN services`); err != nil &&
			!strings.Contains(err.Error(), "no such column") {
			return err
		}
		// The queue retires an older event's queued runs by subject, so the lookup
		// that finds them should not scan every run for the repository.
		if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS runs_subject
			ON runs(repo, trigger_kind, subject, status)`); err != nil {
			return err
		}
		// Lease checks for another running job in the same concurrency group, and a
		// newer latest-wins run retires queued rows by that key.
		if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS runs_concurrency
			ON runs(repo, concurrency_group, status)`); err != nil {
			return err
		}
		// The unique key is what makes ingestion idempotent. A push has one
		// occurrence (the empty string); an event trigger names its occurrence so a
		// later issue edit or schedule slot can run the same commit again. An earlier
		// database has the index without occurrence, so it is replaced here once
		// rather than on every open.
		if _, err := tx.Exec(`DROP INDEX IF EXISTS runs_once`); err != nil {
			return err
		}
		if _, err := tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS runs_once
			ON runs(repo, ref, sha, workflow, job, occurrence)`); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO schema_versions(component, version) VALUES (?, ?)
			ON CONFLICT(component) DO UPDATE SET version = excluded.version`,
			"runs", queueSchemaVersion); err != nil {
			return err
		}
		return tx.Commit()
	})
}

// queueVersion reads the queue's schema version, treating a database that has
// never recorded one as version 0. A version row without the table it describes
// is a deleted or half-restored queue, and is reported as unmigrated so the next
// open rebuilds it — which is how a queue somebody dropped comes back.
func queueVersion(q rowQuerier) (int, error) {
	var found int
	if err := q.QueryRow(`SELECT count(*) FROM sqlite_master
		WHERE type = 'table' AND name IN ('runs', 'schema_versions')`).Scan(&found); err != nil {
		return 0, err
	}
	if found < 2 {
		return 0, nil
	}
	var version int
	err := q.QueryRow(`SELECT version FROM schema_versions WHERE component = ?`, "runs").Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return version, err
}

// rowQuerier is the read side a version check needs, so the check can run both
// before the migration (on the pool) and inside it (on the transaction).
type rowQuerier interface {
	QueryRow(query string, args ...any) *sql.Row
}

// schema is the queue's tables, the indexes that do not depend on a column
// added by a migration, and the component-version table they share with any
// other store that later needs one.
const schema = `
-- schema_versions records the shape of one component's tables. The file is
-- shared by several stores, so a version belongs to a name, not to the database.
CREATE TABLE IF NOT EXISTS schema_versions (
  component TEXT PRIMARY KEY,
  version   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS runs (
  id           TEXT PRIMARY KEY,
  repo         TEXT NOT NULL,
  ref          TEXT NOT NULL,
  branch       TEXT NOT NULL,
  sha          TEXT NOT NULL,
  workflow     TEXT NOT NULL,
  workflow_sha TEXT NOT NULL,
  workflow_name TEXT NOT NULL DEFAULT '',
  workflow_description TEXT NOT NULL DEFAULT '',
  job          TEXT NOT NULL,
  job_name     TEXT NOT NULL DEFAULT '',
  job_description TEXT NOT NULL DEFAULT '',
  trigger_kind TEXT NOT NULL DEFAULT '',
  event_action TEXT NOT NULL DEFAULT '',
  event_payload TEXT NOT NULL DEFAULT '',
  occurrence   TEXT NOT NULL DEFAULT '',
  subject      TEXT NOT NULL DEFAULT '',
  steps        TEXT NOT NULL,
  status       TEXT NOT NULL,
  attempts     INTEGER NOT NULL DEFAULT 0,
  lease_owner  TEXT NOT NULL DEFAULT '',
  lease_until  INTEGER NOT NULL DEFAULT 0,
  created      INTEGER NOT NULL,
  started      INTEGER NOT NULL DEFAULT 0,
  finished     INTEGER NOT NULL DEFAULT 0,
  exit_code    INTEGER NOT NULL DEFAULT -1,
  os           TEXT NOT NULL DEFAULT '',
  arch         TEXT NOT NULL DEFAULT '',
  image            TEXT NOT NULL DEFAULT '',
  image_file       TEXT NOT NULL DEFAULT '',
  image_definition TEXT NOT NULL DEFAULT '',
  image_sha        TEXT NOT NULL DEFAULT '',
  image_repo       TEXT NOT NULL DEFAULT '',
  image_path       TEXT NOT NULL DEFAULT '',
  image_ref        TEXT NOT NULL DEFAULT '',
  image_requested_ref TEXT NOT NULL DEFAULT '',
  secret_sources   TEXT NOT NULL DEFAULT '{}',
  library_repo     TEXT NOT NULL DEFAULT '',
  library_path     TEXT NOT NULL DEFAULT '',
  library_ref      TEXT NOT NULL DEFAULT '',
  library_requested_ref TEXT NOT NULL DEFAULT '',
  library_workflow_sha TEXT NOT NULL DEFAULT '',
  library_workflow_digest TEXT NOT NULL DEFAULT '',
  library_digest   TEXT NOT NULL DEFAULT '',
  library_files    TEXT NOT NULL DEFAULT '[]',
  platform         TEXT NOT NULL DEFAULT '',
  architecture     TEXT NOT NULL DEFAULT '',
  runtime          TEXT NOT NULL DEFAULT '',
  network          TEXT NOT NULL DEFAULT '',
  policy           TEXT NOT NULL DEFAULT '',
  policy_file      TEXT NOT NULL DEFAULT '',
  policy_definition TEXT NOT NULL DEFAULT '',
  policy_sha       TEXT NOT NULL DEFAULT '',
  timeout          TEXT NOT NULL DEFAULT '',
  bot              TEXT NOT NULL DEFAULT '',
  env              TEXT NOT NULL DEFAULT '{}',
  cancel_requested INTEGER NOT NULL DEFAULT 0,
  cancel_actor     TEXT NOT NULL DEFAULT '',
  failure          TEXT NOT NULL DEFAULT '',
  failure_message  TEXT NOT NULL DEFAULT '',
  coverage_path    TEXT NOT NULL DEFAULT '',
  coverage_format  TEXT NOT NULL DEFAULT '',
  artifact_decls   TEXT NOT NULL DEFAULT '[]',
  needs            TEXT NOT NULL DEFAULT '[]',
  inputs           TEXT NOT NULL DEFAULT '[]',
  trigger_run_id   TEXT NOT NULL DEFAULT '',
  concurrency_group TEXT NOT NULL DEFAULT '',
  concurrency_policy TEXT NOT NULL DEFAULT '',
  concurrency_scope TEXT NOT NULL DEFAULT '',
  concurrency_cancel INTEGER NOT NULL DEFAULT 0,
  superseded_by    TEXT NOT NULL DEFAULT '',
  non_interruptible INTEGER NOT NULL DEFAULT 0,
  retry_max_attempts INTEGER NOT NULL DEFAULT 0,
  retry_backoff    INTEGER NOT NULL DEFAULT 0,
  next_attempt_at  INTEGER NOT NULL DEFAULT 0
);
-- runs_once is created after the column migrations below: an older database gains
-- the occurrence column there, and the key has to be rebuilt to include it.
-- run_labels is the machine a queued job asks for, pinned at enqueue like the steps and
-- the artifact patterns. It is queue state, not history: a finished run's requirement is
-- recoverable from the pinned workflow blob, so nothing needs to rebuild these rows.
CREATE TABLE IF NOT EXISTS run_labels (
  run_id TEXT NOT NULL,
  label  TEXT NOT NULL,
  PRIMARY KEY (run_id, label)
);
CREATE INDEX IF NOT EXISTS run_labels_label ON run_labels(label);
-- run_credentials is the key a job may act with while it runs: one row per run, the
-- account it acts as, and when it stops being accepted. It holds the public half
-- only; the private half is delivered with the lease and never stored. A row is
-- deleted when the run finishes, and an expired row is refused as well, because a
-- runner that dies never sends a finish.
CREATE TABLE IF NOT EXISTS run_credentials (
  fingerprint TEXT PRIMARY KEY,
  account     TEXT NOT NULL,
  repo        TEXT NOT NULL,
  run_id      TEXT NOT NULL,
  created     INTEGER NOT NULL,
  expires     INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS run_credentials_run ON run_credentials(run_id);
CREATE TABLE IF NOT EXISTS run_artifacts (
  run_id TEXT NOT NULL,
  name   TEXT NOT NULL,
  oid    TEXT NOT NULL,
  size   INTEGER NOT NULL,
  mode   INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, name)
);
-- run_needs is the lease-time dependency edge: a dependent run is only leasable
-- once every named job in the same workflow occurrence has succeeded.
CREATE TABLE IF NOT EXISTS run_needs (
  run_id TEXT NOT NULL,
  job    TEXT NOT NULL,
  PRIMARY KEY (run_id, job)
);
-- run_skips records a job that was skipped at queue time for a reason that cannot
-- be recomputed from the repository alone, such as a shared job definition call whose
-- resolved inputs push the event payload over the limit. The landing gate reads it
-- so a skipped required job is a non-wait gap instead of a run that never appears.
CREATE TABLE IF NOT EXISTS run_skips (
  repo       TEXT NOT NULL,
  ref        TEXT NOT NULL,
  sha        TEXT NOT NULL,
  workflow   TEXT NOT NULL,
  job        TEXT NOT NULL,
  occurrence TEXT NOT NULL DEFAULT '',
  reason     TEXT NOT NULL,
  created    INTEGER NOT NULL,
  PRIMARY KEY (repo, ref, sha, workflow, job, occurrence)
);
-- run_artifact_sets is the manifest of a named artifact published by one attempt.
-- Files point at the same object-store bytes as run_artifacts; the source of truth
-- for provenance and handoff is this immutable set row.
CREATE TABLE IF NOT EXISTS run_artifact_sets (
  run_id  TEXT NOT NULL,
  attempt INTEGER NOT NULL,
  name    TEXT NOT NULL,
  digest  TEXT NOT NULL,
  files   INTEGER NOT NULL,
  bytes   INTEGER NOT NULL,
  created INTEGER NOT NULL,
  PRIMARY KEY (run_id, attempt, name)
);
CREATE TABLE IF NOT EXISTS run_artifact_set_files (
  run_id   TEXT NOT NULL,
  attempt  INTEGER NOT NULL,
  artifact TEXT NOT NULL,
  name     TEXT NOT NULL,
  oid      TEXT NOT NULL,
  size     INTEGER NOT NULL,
  mode     INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, attempt, artifact, name)
);
-- run_input_pins records the exact producer artifact set each consumer input
-- resolved to, so a requeue or rerun receives the same bytes even if the producer
-- is rerun later.
CREATE TABLE IF NOT EXISTS run_input_pins (
  run_id           TEXT NOT NULL,
  artifact         TEXT NOT NULL,
  input_from       TEXT NOT NULL,
  path             TEXT NOT NULL,
  producer_run     TEXT NOT NULL,
  producer_attempt INTEGER NOT NULL,
  producer_job     TEXT NOT NULL,
  digest           TEXT NOT NULL,
  PRIMARY KEY (run_id, artifact)
);
-- run_dispatch is the durable queue of finished runs whose workflow-run triggers
-- have not been dispatched yet. A row is inserted in the attempt transaction so a
-- server crash cannot lose the handoff.
CREATE TABLE IF NOT EXISTS run_dispatch (
  run_id   TEXT PRIMARY KEY,
  status   TEXT NOT NULL,
  created  INTEGER NOT NULL,
  done     INTEGER NOT NULL DEFAULT 0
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
  size    INTEGER NOT NULL,
  created INTEGER NOT NULL DEFAULT 0,
  updated INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, attempt)
);
-- run_attempts is the durable record of a finished attempt. A row is inserted once
-- and never rewritten; digest makes a retried finish idempotent without trusting
-- the bytes to be in the same order.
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
  image_repo   TEXT NOT NULL DEFAULT '',
  image_path   TEXT NOT NULL DEFAULT '',
  image_ref    TEXT NOT NULL DEFAULT '',
  image_requested_ref TEXT NOT NULL DEFAULT '',
  library_repo TEXT NOT NULL DEFAULT '',
  library_path TEXT NOT NULL DEFAULT '',
  library_ref  TEXT NOT NULL DEFAULT '',
  library_requested_ref TEXT NOT NULL DEFAULT '',
  library_workflow_sha TEXT NOT NULL DEFAULT '',
  library_workflow_digest TEXT NOT NULL DEFAULT '',
  library_digest TEXT NOT NULL DEFAULT '',
  runtime      TEXT NOT NULL DEFAULT '',
  secrets      TEXT NOT NULL DEFAULT '[]',
  log_size     INTEGER NOT NULL DEFAULT 0,
  failure      TEXT NOT NULL DEFAULT '',
  failure_message TEXT NOT NULL DEFAULT '',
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
-- run_live_steps is the in-flight view of a running attempt: a step is inserted
-- when it starts and updated when it ends. It is not history. The finish record
-- replaces it with run_steps in the same transaction, and a new lease clears the
-- previous attempt's rows.
CREATE TABLE IF NOT EXISTS run_live_steps (
  run_id     TEXT NOT NULL,
  attempt    INTEGER NOT NULL,
  number     INTEGER NOT NULL,
  name       TEXT NOT NULL,
  status     TEXT NOT NULL,
  started    INTEGER NOT NULL,
  finished   INTEGER NOT NULL DEFAULT 0,
  exit       INTEGER NOT NULL DEFAULT 0,
  log_offset INTEGER NOT NULL DEFAULT 0,
  log_size   INTEGER NOT NULL DEFAULT 0,
  updated    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, attempt, number)
);
CREATE TABLE IF NOT EXISTS run_attempt_artifacts (
  run_id  TEXT NOT NULL,
  attempt INTEGER NOT NULL,
  name    TEXT NOT NULL,
  oid     TEXT NOT NULL,
  size    INTEGER NOT NULL,
  mode    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (run_id, attempt, name)
);
CREATE TABLE IF NOT EXISTS run_attempt_coverage (
  run_id        TEXT NOT NULL,
  attempt       INTEGER NOT NULL,
  path          TEXT NOT NULL,
  format        TEXT NOT NULL,
  oid           TEXT NOT NULL,
  size          INTEGER NOT NULL,
  lines_total   INTEGER NOT NULL DEFAULT 0,
  lines_covered INTEGER NOT NULL DEFAULT 0,
  parse_error   TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (run_id, attempt)
);
CREATE TABLE IF NOT EXISTS run_attempt_coverage_files (
  run_id        TEXT NOT NULL,
  attempt       INTEGER NOT NULL,
  path          TEXT NOT NULL,
  lines_total   INTEGER NOT NULL,
  lines_covered INTEGER NOT NULL,
  ranges        TEXT NOT NULL,
  PRIMARY KEY (run_id, attempt, path)
);
CREATE TABLE IF NOT EXISTS run_coverage (
  run_id        TEXT PRIMARY KEY,
  attempt       INTEGER NOT NULL,
  path          TEXT NOT NULL,
  format        TEXT NOT NULL,
  oid           TEXT NOT NULL,
  size          INTEGER NOT NULL,
  lines_total   INTEGER NOT NULL DEFAULT 0,
  lines_covered INTEGER NOT NULL DEFAULT 0,
  parse_error   TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS run_coverage_files (
  run_id        TEXT NOT NULL,
  path          TEXT NOT NULL,
  lines_total   INTEGER NOT NULL,
  lines_covered INTEGER NOT NULL,
  ranges        TEXT NOT NULL,
  PRIMARY KEY (run_id, path)
);
CREATE INDEX IF NOT EXISTS runs_state ON runs(status, lease_until);
CREATE INDEX IF NOT EXISTS runs_repo ON runs(repo, created DESC);
-- A change list asks for the newest run per job for every head it shows, so the
-- lookup is by repository and commit rather than by repository alone.
CREATE INDEX IF NOT EXISTS runs_repo_sha ON runs(repo, sha, created);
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
  guests    TEXT NOT NULL DEFAULT '[]',
  network   TEXT NOT NULL DEFAULT '',
  repo_filter TEXT NOT NULL DEFAULT '[]',
  version   TEXT NOT NULL DEFAULT '',
  host      TEXT NOT NULL DEFAULT '',
  host_platform TEXT NOT NULL DEFAULT '',
  connected INTEGER NOT NULL,
  last_seen INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS runner_sessions_seen ON runner_sessions(last_seen);
-- auto_merges is a merger's request to land a change as soon as it is ready. It is
-- not history: losing the row costs one click, and every landing still runs the
-- full gate, so a stale row can never land something the rules no longer allow.
CREATE TABLE IF NOT EXISTS auto_merges (
  repo    TEXT NOT NULL,
  request TEXT NOT NULL,
  actor   TEXT NOT NULL,
  created INTEGER NOT NULL,
  PRIMARY KEY (repo, request)
);`

// OpenReader opens the queue without creating or altering anything. The
// authentication path reads run credentials through it: sshd runs that command
// before it knows who is connecting, and applying a schema there would be a write
// on a path that must only read.
func OpenReader(path string) (*Store, error) {
	d, err := sqlstore.Open(path, sqlstore.Options{MaxConns: 2, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return &Store{db: d, work: make(chan struct{})}, nil
}

// HasQueue reports whether the queue tables exist. An instance that has never
// run CI has an instance database but no queue tables, and a read-only caller
// must treat that as an empty queue rather than as an error.
func (s *Store) HasQueue() (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master
		WHERE type='table' AND name='run_credentials'`).Scan(&n)
	return n > 0, err
}

func (s *Store) Close() error { return s.db.Close() }

// Drain stops handing out work. It does not cancel what is already leased: those
// runners still heartbeat, stream logs and finish, so a clean shutdown can wait for
// a job that is nearly done instead of throwing it away and running it again. A
// drain is permanent for the life of the process, which is exactly how long a
// shutdown lasts.
func (s *Store) Drain() {
	s.draining.Store(true)
	// A runner parked on the lease must look again and see the answer; otherwise it
	// would sit out its whole wait window while the server is trying to stop.
	s.notify()
}

// Running counts the jobs whose runner currently holds a lease. A clean shutdown
// waits on this count: it is the work that may still produce a result.
func (s *Store) Running() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM runs WHERE status = ?`, StatusRunning).Scan(&n)
	return n, err
}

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

// writeTx runs fn in one write transaction, retrying when SQLite answers that
// another connection holds the lock. fn must only touch the database: a retry
// re-runs it from the beginning.
func (s *Store) writeTx(fn func(*sql.Tx) error) error {
	return sqlstore.RetryBusy(func() error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := fn(tx); err != nil {
			return err
		}
		return tx.Commit()
	})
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
	decls, err := json.Marshal(r.ArtifactDecls)
	if err != nil {
		return false, err
	}
	needs, err := json.Marshal(r.Needs)
	if err != nil {
		return false, err
	}
	inputs, err := json.Marshal(r.Inputs)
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
	secrets, err := json.Marshal(r.Secrets)
	if err != nil {
		return false, err
	}
	secretSources, err := json.Marshal(r.SecretSources)
	if err != nil {
		return false, err
	}
	libraryFiles, err := json.Marshal(r.LibraryFiles)
	if err != nil {
		return false, err
	}
	// The row and its labels are one fact: a run that exists with no labels would be
	// leasable by a machine the job never asked for. Hence the transaction.
	nextAttemptAt := int64(0)
	if !r.NextAttemptAt.IsZero() {
		nextAttemptAt = r.NextAttemptAt.Unix()
	}
	created := false
	err = s.writeTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT OR IGNORE INTO runs
			(id, repo, ref, branch, tag, tag_annotated, sha, workflow, workflow_sha,
			 workflow_name, workflow_description, job, job_name, job_description,
			 trigger_kind, event_action, event_payload, occurrence, subject, steps, steps_sha,
			 image, image_file, image_definition, image_sha, image_repo, image_path, image_ref, image_requested_ref,
			 library_repo, library_path, library_ref, library_requested_ref, library_workflow_sha, library_workflow_digest, library_digest, library_files, platform, architecture,
			 artifacts, artifact_decls, release_artifacts, pages_path, coverage_path, coverage_format,
			 secrets, secret_sources, env, network, policy, policy_file, policy_definition, policy_sha,
			 timeout, bot, status, created, needs, inputs, trigger_run_id,
			 concurrency_group, concurrency_policy, concurrency_scope, concurrency_cancel, superseded_by, non_interruptible,
			 retry_max_attempts, retry_backoff, next_attempt_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.ID, r.Repo, r.Ref, r.Branch, r.Tag, boolInt(r.TagAnnotated), r.SHA, r.Workflow,
			r.WorkflowSHA, r.WorkflowName, r.WorkflowDescription, r.Job, r.JobName, r.JobDescription,
			r.Trigger, r.TriggerAction, r.EventPayload, r.Occurrence, r.Subject,
			string(steps), r.StepsSHA,
			r.Image, r.ImageFile, r.ImageDefinition, r.ImageSHA, r.ImageRepo, r.ImagePath, r.ImageRef, r.ImageRequestedRef,
			r.LibraryRepo, r.LibraryPath, r.LibraryRef, r.LibraryRequestedRef, r.LibraryWorkflowSHA, r.LibraryWorkflowDigest, r.LibraryDigest, string(libraryFiles), r.Platform, r.Architecture,
			string(arts), string(decls), string(rel), r.PagesPath, r.CoveragePath, r.CoverageFormat,
			string(secrets), string(secretSources), string(env), r.Network, r.Policy, r.PolicyFile, r.PolicyDefinition, r.PolicySHA,
			r.Timeout, r.Bot, r.Status, r.Created.Unix(),
			string(needs), string(inputs), r.TriggerRunID,
			r.ConcurrencyGroup, r.ConcurrencyPolicy, r.ConcurrencyScope,
			boolInt(r.ConcurrencyCancelInProgress), r.SupersededBy, boolInt(r.NonInterruptible),
			r.RetryMaxAttempts, int64(r.RetryBackoff/time.Second), nextAttemptAt)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return nil // already queued; its labels are already pinned with it
		}
		// Labels are pinned with the run rather than read from the workflow at lease time,
		// for the same reason the steps and the artifact patterns are: a workflow edited
		// after enqueue must not change where an already-queued job is allowed to run.
		for _, label := range labels {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO run_labels(run_id, label) VALUES (?, ?)`,
				r.ID, label); err != nil {
				return err
			}
		}
		for _, need := range r.Needs {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO run_needs(run_id, job) VALUES (?, ?)`,
				r.ID, need); err != nil {
				return err
			}
		}
		if err := applyConcurrencyTx(tx, r, r.Created); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if created {
		// New work is on the queue: wake the runners parked on the lease.
		s.notify()
	}
	return created, nil
}

// RenameRepo moves a repository's queue rows to its new name. Queue rows are keyed by
// name rather than by the repository's stable id, so without this a rename strands
// every queued job under a name no runner is ever told about (the lease filters by the
// repositories an account may run, which lists the new name), and the ref cursors stay
// behind so the next reconciliation queues the current tips a second time. A rename
// refuses a name that is already taken, so the unique index cannot collide.
func (s *Store) RenameRepo(oldName, newName string) error {
	if oldName == newName {
		return nil
	}
	return s.writeTx(func(tx *sql.Tx) error {
		// run_skips carries the repository name in its primary key. A row left
		// under the target name from a deleted repository would collide with a
		// renamed row or misreport a skip for the renamed repository, so drop
		// stale target rows before moving the old repository's rows over them.
		if _, err := tx.Exec(`DELETE FROM run_skips WHERE repo = ?`, newName); err != nil {
			return err
		}
		for _, stmt := range []string{
			`UPDATE runs SET repo = ? WHERE repo = ?`,
			`UPDATE ref_cursors SET repo = ? WHERE repo = ?`,
			`UPDATE runner_sessions SET repo = ? WHERE repo = ?`,
			`UPDATE ci_approvals SET repo = ? WHERE repo = ?`,
			`UPDATE auto_merges SET repo = ? WHERE repo = ?`,
			`UPDATE run_skips SET repo = ? WHERE repo = ?`,
		} {
			if _, err := tx.Exec(stmt, newName, oldName); err != nil {
				return err
			}
		}
		return nil
	})
}

// CancelQueued retires one waiting run and records who asked. Running work is not
// interrupted here: see CancelRunning, which asks the runner to stop.
func (s *Store) CancelQueued(id, repo, actor string, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE runs SET status = ?, finished = ?, lease_owner = '', lease_until = 0,
		cancel_requested = 0, cancel_actor = ?, next_attempt_at = 0
		WHERE id = ? AND repo = ? AND status = ?`,
		StatusCanceled, now.Unix(), actor, id, repo, StatusQueued)
	if err != nil {
		return false, fmt.Errorf("runs: cancel %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("runs: cancel %s: %w", id, err)
	}
	return n > 0, nil
}

// CancelRunning asks a running job to stop. The queue cannot kill a process it does
// not own, so it marks the row and leaves the lease alone: the runner still holds
// it, and a row that forgot its owner could not accept the attempt the runner is
// about to report. The runner learns on its next heartbeat, stops the container, and
// sends the partial attempt. RecordAttempt keeps the result canceled rather than
// mapping the runner's exit code to failed.
func (s *Store) CancelRunning(id, repo, actor string, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE runs SET cancel_requested = 1, cancel_actor = ?
		WHERE id = ? AND repo = ? AND status = ?`,
		actor, id, repo, StatusRunning)
	if err != nil {
		return false, fmt.Errorf("runs: cancel running %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("runs: cancel running %s: %w", id, err)
	}
	return n > 0, nil
}

// Requeue puts a finished run back on the queue as another attempt. It is a
// rerun of the same pinned job, not a new row: the unique index keeps one run per
// (repo, ref, sha, workflow, job), and attempts already have their own logs and
// attestations. Attempts is left alone so the cap still applies.
func (s *Store) Requeue(id, repo string, now time.Time) (bool, error) {
	res, err := s.db.Exec(`UPDATE runs SET status = ?, created = ?, started = 0, finished = 0,
		exit_code = -1, lease_owner = '', lease_until = 0, cancel_requested = 0, cancel_actor = '',
		superseded_by = '', next_attempt_at = 0
		WHERE id = ? AND repo = ? AND status IN (?, ?, ?, ?)`,
		StatusQueued, now.Unix(), id, repo, StatusSuccess, StatusFailed, StatusCanceled, StatusError)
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

// CancelSuperseded retires the runs of a ref that a newer tip replaced. A queued run
// is canceled outright; a running one is asked to stop, because the commit it is
// building is no longer what the ref names, and its runner learns on the next
// heartbeat. Only push runs are touched: an event run is a new occurrence, not a
// replacement. The caller decides when a push supersedes anything at all.
func (s *Store) CancelSuperseded(repo, ref, keep string, now time.Time) (int, error) {
	var queued, stopping int64
	err := s.writeTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE runs SET status = ?, finished = ?, lease_owner = '', lease_until = 0
			WHERE repo = ? AND ref = ? AND sha <> ? AND status = ?
			  AND trigger_kind IN ('', 'push')`,
			StatusCanceled, now.Unix(), repo, ref, keep, StatusQueued)
		if err != nil {
			return err
		}
		queued, err = res.RowsAffected()
		if err != nil {
			return err
		}
		// The lease stays with the runner, which still owns the process and will report
		// the partial attempt. RecordAttempt keeps the result canceled rather than failed.
		res, err = tx.Exec(`UPDATE runs SET cancel_requested = 1
			WHERE repo = ? AND ref = ? AND sha <> ? AND status = ?
			  AND trigger_kind IN ('', 'push')`,
			repo, ref, keep, StatusRunning)
		if err != nil {
			return err
		}
		stopping, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return 0, err
	}
	n := int(queued + stopping)
	if n > 0 {
		s.notify()
	}
	return n, nil
}

// CancelSupersededEvents retires the queued runs of an older event for the same
// subject: a change request, an issue, or one comment. Only waiting rows are touched;
// a handler that is already running finishes, because it is already acting on the
// event it received. keep names the occurrences the caller is queueing now, so the
// actions of one event (edited and assigned, say) do not cancel each other. The
// subject is a globally unique entity id, so the query needs no ref: a base branch
// that moved must not keep the older queued set alive.
func (s *Store) CancelSupersededEvents(repo, trigger, subject string, keep []string, now time.Time) (int, error) {
	if repo == "" || trigger == "" || subject == "" || len(keep) == 0 {
		return 0, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(keep)), ",")
	args := make([]any, 0, 6+len(keep))
	args = append(args, StatusCanceled, now.Unix(), repo, trigger, subject, StatusQueued)
	for _, occurrence := range keep {
		args = append(args, occurrence)
	}
	res, err := s.db.Exec(`UPDATE runs SET status = ?, finished = ?, lease_owner = '', lease_until = 0,
		next_attempt_at = 0
		WHERE repo = ? AND trigger_kind = ? AND subject = ? AND status = ?
		  AND occurrence NOT IN (`+placeholders+`)`, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n > 0 {
		s.notify()
	}
	return int(n), nil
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
	// Guests are the platform/architecture pairs this runner advertises (--guest or
	// the executor's own set), so the same page can say that no connected runner
	// offers the pair a queued job asks for.
	Guests []string
	// Network is the networking this runner can give a job: bridge when started
	// able to provide one, otherwise none (including older runners that do not
	// report the field). It is what makes a runner that cannot take a network:
	// bridge job visible on the page instead of looking idle for no reason.
	Network string
	// RepoFilter is the --repos narrowing this runner was started with. Empty means
	// the runner accepts every repository its account may run; a non-empty list is
	// what makes a runner waiting for paca jobs look idle beside a vole queue.
	RepoFilter []string
	// Version is the vole binary version the runner reported, so an instance can
	// tell an old agent from a current one when diagnosing protocol differences.
	Version string
	// Host is the machine name the runner runs on, and HostPlatform its OS/arch.
	// They tell apart the several sessions a shared account or pool has, and show
	// why a Windows host offers different guests from a Linux host.
	Host         string
	HostPlatform string
}

// SessionCapabilities is what a runner reports about itself. Nil slices and
// empty strings leave the recorded value alone, so a heartbeat with no opinion
// does not erase what the last ping or lease recorded; empty non-nil slices clear
// them.
type SessionCapabilities struct {
	Labels       []string
	Guests       []string
	RepoFilter   []string
	Network      string
	Version      string
	Host         string
	HostPlatform string
}

// TouchSession records that a runner is connected and alive. One row per channel, so
// a pool of three runners on one account shows as three rows rather than one.
//
// The capability fields follow the same rule as the rest of the presence row: an
// omitted value leaves what the last ping or lease recorded intact, while an empty
// non-nil list clears it. That keeps older runners and heartbeats from erasing the
// guest, network, repo, version, or host fields the page needs.
func (s *Store) TouchSession(session, name string, caps SessionCapabilities, now time.Time) error {
	encode := func(list []string) (any, error) {
		if list == nil {
			return nil, nil
		}
		b, err := json.Marshal(list)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	}
	encodedLabels, err := encode(caps.Labels)
	if err != nil {
		return err
	}
	encodedGuests, err := encode(caps.Guests)
	if err != nil {
		return err
	}
	encodedRepos, err := encode(caps.RepoFilter)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO runner_sessions
		(session, account, labels, guests, repo_filter, network, version, host, host_platform, connected, last_seen)
		VALUES (?,?,COALESCE(?, '[]'),COALESCE(?, '[]'),COALESCE(?, '[]'),?,?,?,?,?,?)
		ON CONFLICT(session) DO UPDATE SET account = excluded.account, last_seen = excluded.last_seen,
		  labels = COALESCE(?, runner_sessions.labels),
		  guests = COALESCE(?, runner_sessions.guests),
		  repo_filter = COALESCE(?, runner_sessions.repo_filter),
		  network = CASE WHEN ? <> '' THEN ? ELSE runner_sessions.network END,
		  version = CASE WHEN ? <> '' THEN ? ELSE runner_sessions.version END,
		  host = CASE WHEN ? <> '' THEN ? ELSE runner_sessions.host END,
		  host_platform = CASE WHEN ? <> '' THEN ? ELSE runner_sessions.host_platform END`,
		session, name, encodedLabels, encodedGuests, encodedRepos,
		caps.Network, caps.Version, caps.Host, caps.HostPlatform, now.Unix(), now.Unix(),
		encodedLabels, encodedGuests, encodedRepos,
		caps.Network, caps.Network,
		caps.Version, caps.Version,
		caps.Host, caps.Host,
		caps.HostPlatform, caps.HostPlatform)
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
	rows, err := s.db.Query(`SELECT session, account, repo, run_id, labels, guests, repo_filter, network, version, host, host_platform, connected, last_seen
		FROM runner_sessions WHERE last_seen >= ?
		ORDER BY (run_id = '') , last_seen DESC`, since.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var ses Session
		var labels, guests, repoFilter string
		var connected, seen int64
		if err := rows.Scan(&ses.ID, &ses.Name, &ses.Repo, &ses.RunID, &labels, &guests, &repoFilter,
			&ses.Network, &ses.Version, &ses.Host, &ses.HostPlatform, &connected, &seen); err != nil {
			return nil, err
		}
		if labels != "" {
			if err := json.Unmarshal([]byte(labels), &ses.Labels); err != nil {
				return nil, fmt.Errorf("runs: session %s: bad label list: %w", ses.ID, err)
			}
		}
		if guests != "" {
			if err := json.Unmarshal([]byte(guests), &ses.Guests); err != nil {
				return nil, fmt.Errorf("runs: session %s: bad guest list: %w", ses.ID, err)
			}
		}
		if repoFilter != "" {
			if err := json.Unmarshal([]byte(repoFilter), &ses.RepoFilter); err != nil {
				return nil, fmt.Errorf("runs: session %s: bad repo filter: %w", ses.ID, err)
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

// CIAllowedAny reports whether any maintainer allowed this exact commit, on any
// ref. A pinned head can outlive the contributor branch it was pushed from; the
// allow record is the durable statement that this code was approved to run.
func (s *Store) CIAllowedAny(repo, sha string) (bool, error) {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM ci_approvals WHERE repo=? AND sha=? LIMIT 1`,
		repo, sha).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("runs: read ci approval: %w", err)
	}
	return true, nil
}

// CIApprover returns the account that allowed this exact ref and commit, when one
// did. The combined result derived from a contributor tip reuses that decision, and
// the audit record names both sides.
func (s *Store) CIApprover(repo, ref, sha string) (string, bool, error) {
	var approver string
	err := s.db.QueryRow(`SELECT approver FROM ci_approvals WHERE repo=? AND ref=? AND sha=?`,
		repo, ref, sha).Scan(&approver)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("runs: read ci approval: %w", err)
	}
	return approver, true, nil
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
	if _, err := s.db.Exec(`DELETE FROM run_live_steps WHERE run_id IN
		(SELECT id FROM runs WHERE repo = ? AND status IN (?, ?))`,
		repo, StatusQueued, StatusRunning); err != nil {
		return err
	}
	for _, stmt := range []string{
		`DELETE FROM run_needs WHERE run_id IN (SELECT id FROM runs WHERE repo = ? AND status IN (?, ?))`,
		`DELETE FROM run_input_pins WHERE run_id IN (SELECT id FROM runs WHERE repo = ? AND status IN (?, ?))`,
		`DELETE FROM run_dispatch WHERE run_id IN (SELECT id FROM runs WHERE repo = ? AND status IN (?, ?))`,
	} {
		if _, err := s.db.Exec(stmt, repo, StatusQueued, StatusRunning); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`DELETE FROM runs WHERE repo = ? AND status IN (?, ?)`,
		repo, StatusQueued, StatusRunning); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM ci_approvals WHERE repo = ?`, repo); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM auto_merges WHERE repo = ?`, repo); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM run_skips WHERE repo = ?`, repo); err != nil {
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
	// narrow: the caller intersects it with what the account's roles grant, so
	// naming a repository here can never reach one the account may not run. Empty
	// means "no narrowing", which is what a runner without --repos sends and what
	// keeps its list following role edits instead of freezing at connect time.
	Repos []string
	// TTL is how long the lease lasts without a heartbeat.
	TTL time.Duration
	// Labels are what this runner carries. A job is only leased to a runner holding
	// every label the job asked for with `runs-on`, so a runner that is not the kind of
	// machine a job needs never sees it — the job waits for the right one instead.
	// Empty means an unlabelled runner, which only matches jobs that ask for nothing.
	Labels []string
	// Guests are the platform/architecture pairs this runner can execute, as
	// `linux/amd64` strings. A job is only leased to a runner advertising the pair
	// its `guest:` declared. Empty matches only runs queued before that field
	// existed, which have no pair.
	Guests []string
	// Network is the network this runner can give: NetworkBridge when it was started
	// able to provide one, otherwise NetworkNone. It is a capability rather than a
	// setting, because the job is what decides: a bridge job is only leased to a
	// runner that can bridge, and a job that asks for none gets none from either.
	Network string
	// Policy reports that this runner can enforce a host-side egress policy. A job
	// that declares a policy is only leased to a runner with this capability, so it
	// waits for a machine that can enforce it instead of running with unrestricted
	// NAT or failing on a machine that cannot.
	Policy bool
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
	if len(req.Repos) == 0 || s.draining.Load() {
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
		// The guest condition is the platform contract: a job asked for one pair, and a
		// runner that does not advertise it is not a candidate however idle it is. A run
		// with no pair predates the field and stays leasable by any runner.
		guestCond := `AND r.platform = ''`
		guestArgs := make([]any, 0, len(req.Guests)*2)
		if len(req.Guests) > 0 {
			pairs := make([]string, 0, len(req.Guests))
			for _, raw := range req.Guests {
				platform, arch, ok := strings.Cut(strings.TrimSpace(raw), "/")
				if !ok || platform == "" || arch == "" {
					continue
				}
				pairs = append(pairs, "(?,?)")
				guestArgs = append(guestArgs, platform, arch)
			}
			if len(pairs) > 0 {
				guestCond = `AND (r.platform = '' OR (r.platform, r.architecture) IN (` + strings.Join(pairs, ",") + `))`
			}
		}
		// The network condition is a capability check, not a preference: a job that asked
		// for the bridge cannot run in a container with no network, so it waits for a
		// runner that has one instead of failing on a machine that never could. A run
		// that asked for nothing, or for none, matches every runner — the runner knows
		// its own default and withholds what the job asked it to withhold.
		q := `SELECT r.id FROM runs r
		      LEFT JOIN (SELECT repo, COUNT(*) AS n FROM runs WHERE status = ? GROUP BY repo) busy
		        ON busy.repo = r.repo
		      WHERE r.status = ? AND r.repo IN (` + placeholders + `)
		        AND (? = 0 OR COALESCE(busy.n, 0) < ?)
		        ` + labelCond + `
		        ` + guestCond + `
		        AND (r.network <> 'bridge' OR ? = 'bridge')
		        AND ((r.policy = '' AND r.policy_definition = '') OR ?)
		        AND NOT EXISTS (
		          SELECT 1 FROM run_needs need
		          WHERE need.run_id = r.id
		            AND NOT EXISTS (
		              SELECT 1 FROM runs d
		              WHERE d.repo = r.repo AND d.ref = r.ref AND d.sha = r.sha
		                AND d.workflow = r.workflow AND d.job = need.job
		                AND d.occurrence = r.occurrence AND d.status = 'success'
		            )
		        )
		        AND (r.concurrency_group = '' OR NOT EXISTS (
		          SELECT 1 FROM runs active
		          WHERE active.repo = r.repo AND active.concurrency_group = r.concurrency_group
		            AND active.status = ?
		            AND NOT (
		              r.concurrency_scope = 'workflow' AND active.concurrency_scope = 'workflow'
		              AND active.workflow = r.workflow AND active.ref = r.ref
		              AND active.sha = r.sha AND active.occurrence = r.occurrence
		            )
		        ))
		        AND (r.next_attempt_at = 0 OR r.next_attempt_at <= ?)
		      ORDER BY COALESCE(busy.n, 0), r.created, r.id LIMIT 1`
		sel := make([]any, 0, len(req.Repos)+len(req.Labels)+len(guestArgs)+5)
		sel = append(sel, StatusRunning, StatusQueued)
		for _, repo := range req.Repos {
			sel = append(sel, repo)
		}
		sel = append(sel, req.MaxPerRepo, req.MaxPerRepo)
		for _, label := range req.Labels {
			sel = append(sel, label)
		}
		sel = append(sel, guestArgs...)
		sel = append(sel, req.Network)
		sel = append(sel, boolInt(req.Policy))
		sel = append(sel, StatusRunning)
		sel = append(sel, now.Unix())
		if err := s.db.QueryRow(q, sel...).Scan(&id); err != nil {
			if err == sql.ErrNoRows {
				return nil, nil
			}
			return nil, err
		}
		res, err := s.db.Exec(`UPDATE runs SET status = ?, lease_owner = ?, lease_until = ?,
			attempts = attempts + 1, started = CASE WHEN started = 0 THEN ? ELSE started END,
			finished = 0, next_attempt_at = 0
			WHERE id = ? AND status = ?`,
			StatusRunning, req.Owner, now.Add(req.TTL).Unix(), now.Unix(), id, StatusQueued)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // lost the race; try the next candidate
		}
		// A new attempt owns the live step view now. Anything left from an earlier
		// attempt is stale, even if its runner never reported a finish.
		if _, err := s.db.Exec(`DELETE FROM run_live_steps WHERE run_id = ?`, id); err != nil {
			return nil, err
		}
		return s.Get(id)
	}
	return nil, nil
}

// Heartbeat extends a lease and reports a stop request. It carries no output: a log
// is not streamed, because streaming would make the server the author of bytes the
// runner produced; the runner uploads its log when the job ends. held=false means the
// lease is gone, so the runner must stop: another runner may already have the job.
// cancelBy names the account that asked the run to stop, empty when nobody has, so
// the runner can say in the log why it is stopping.
func (s *Store) Heartbeat(id, owner string, ttl time.Duration, now time.Time) (held bool, cancelBy string, err error) {
	res, err := s.db.Exec(`UPDATE runs SET lease_until = ?
		WHERE id = ? AND lease_owner = ? AND status = ?`,
		now.Add(ttl).Unix(), id, owner, StatusRunning)
	if err != nil {
		return false, "", err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, "", err
	}
	var requested int
	var actor string
	if err := s.db.QueryRow(`SELECT cancel_requested, cancel_actor FROM runs WHERE id = ?`, id).
		Scan(&requested, &actor); err != nil {
		return false, "", err
	}
	if requested == 0 {
		return true, "", nil
	}
	return true, actor, nil
}

// Finish records the outcome. A runner whose lease was taken over cannot finish
// the run; its result is reported as ignored. A run that was asked to stop keeps the
// canceled status: the exit code describes how the process ended, not the decision a
// maintainer made.
func (s *Store) Finish(id, owner string, exit int, now time.Time) (bool, error) {
	status := StatusSuccess
	if exit != 0 {
		status = StatusFailed
	}
	res, err := s.db.Exec(`UPDATE runs SET status = CASE WHEN cancel_requested = 1 THEN ? ELSE ? END,
		exit_code = ?, finished = ?, lease_owner = ''
		WHERE id = ? AND lease_owner = ? AND status = ?`,
		StatusCanceled, status, exit, now.Unix(), id, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n > 0 {
		// A finish without a record still ends the live view. RecordAttempt normally
		// does this in its transaction; this path covers callers that only mark the
		// outcome.
		if _, err := s.db.Exec(`DELETE FROM run_live_steps WHERE run_id = ?`, id); err != nil {
			return false, err
		}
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
	return s.RecordAttemptWithCoverage(id, owner, rec, nil, now)
}

// RecordAttemptWithCoverage is RecordAttempt plus the parsed coverage derived from
// the raw report the record points at. The parsed value is derived evidence, not
// part of the record digest: the pointer in Record.Coverage is what the runner
// signed, and the same bytes always parse to the same summary.
func (s *Store) RecordAttemptWithCoverage(id, owner string, rec Record, cov *CoverageResult, now time.Time) (bool, error) {
	if err := rec.Validate(); err != nil {
		return false, err
	}
	stored := false
	if err := s.writeTx(func(tx *sql.Tx) error {
		var err error
		stored, err = recordAttemptTx(tx, id, owner, rec, cov, now)
		return err
	}); err != nil {
		return false, err
	}
	if stored {
		s.notify()
	}
	return stored, nil
}

// recordAttemptTx is the transaction body of RecordAttempt: it reads the lease,
// stores the attempt, its steps and artifacts, and moves the run to its result in
// one commit.
func recordAttemptTx(tx *sql.Tx, id, owner string, rec Record, cov *CoverageResult, now time.Time) (bool, error) {
	var repoName, ref, sha, workflow, workflowSHA, job, stepsSHA, occurrence string
	var image, imageFile, imageSHA, imageRepo, imagePath, imageRef, imageRequestedRef, status, leaseOwner, pinnedSecrets, secretSources string
	var libRepo, libPath, libRef, libRequestedRef, libWorkflowSHA, libWorkflowDigest, libDigest string
	var coveragePath, coverageFormat string
	var attempts, cancelRequested, retryMaxAttempts, retryBackoffSeconds int
	err := tx.QueryRow(`SELECT repo, ref, sha, workflow, workflow_sha, job, steps_sha, occurrence,
		image, image_file, image_sha, image_repo, image_path, image_ref, image_requested_ref, status, lease_owner, attempts, secrets, secret_sources, cancel_requested,
		library_repo, library_path, library_ref, library_requested_ref, library_workflow_sha, library_workflow_digest, library_digest,
		coverage_path, coverage_format, retry_max_attempts, retry_backoff
		FROM runs WHERE id = ?`, id).
		Scan(&repoName, &ref, &sha, &workflow, &workflowSHA, &job, &stepsSHA, &occurrence,
			&image, &imageFile, &imageSHA, &imageRepo, &imagePath, &imageRef, &imageRequestedRef, &status, &leaseOwner, &attempts, &pinnedSecrets, &secretSources,
			&cancelRequested, &libRepo, &libPath, &libRef, &libRequestedRef, &libWorkflowSHA, &libWorkflowDigest, &libDigest,
			&coveragePath, &coverageFormat, &retryMaxAttempts, &retryBackoffSeconds)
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
	var runSecrets []string
	if pinnedSecrets != "" {
		if err := json.Unmarshal([]byte(pinnedSecrets), &runSecrets); err != nil {
			return false, fmt.Errorf("runs: %s: bad secret list: %w", id, err)
		}
	}
	runSecretSources := map[string]string{}
	if secretSources != "" {
		if err := json.Unmarshal([]byte(secretSources), &runSecretSources); err != nil {
			return false, fmt.Errorf("runs: %s: bad secret sources: %w", id, err)
		}
	}
	// An older runner does not know about ImageRepo/ImagePath/ImageRef and reports
	// them empty. It still built the pinned definition and digest, so take the
	// provenance from the queued run instead of rejecting an honest record. A
	// partial or different provenance is still refused by checkRecord.
	if rec.ImageRepo == "" && rec.ImagePath == "" && rec.ImageRef == "" {
		rec.ImageRepo, rec.ImagePath, rec.ImageRef = imageRepo, imagePath, imageRef
		rec.ImageRequestedRef = imageRequestedRef
	} else if rec.ImageRequestedRef == "" && rec.ImageRef == imageRef && rec.ImageRepo == imageRepo && rec.ImagePath == imagePath {
		rec.ImageRequestedRef = imageRequestedRef
	}
	if rec.LibraryRequestedRef == "" && rec.LibraryRepo == libRepo && rec.LibraryPath == libPath && rec.LibraryRef == libRef {
		rec.LibraryRequestedRef = libRequestedRef
	}
	// Unlike the image provenance above, the job definition library fields are never inferred
	// when a runner omits them. A runner that does not understand the library
	// lease fields never materialized LibraryFiles or set VOLE_LIBRARY_ROOT, so
	// filling them in would record a pinned job definition as if it had run. checkRecord
	// below refuses such a record.
	digest := recordDigest(rec)
	already := storedErr == nil && stored == digest

	// A retry after the result was stored is a success even though the lease is
	// already closed. A different result for the same attempt is not.
	//
	// The runner may still report this attempt while it holds the lease, or after
	// the lease expired but before another runner has taken the job. In the second
	// case the run is queued and keeps the owner it had while it ran, so a finished
	// attempt is stored instead of being thrown away and run again for nothing.
	// Lease replaces the owner and increments attempts, and that is what closes the
	// window.
	held := status == StatusRunning && leaseOwner == owner
	late := status == StatusQueued && leaseOwner == owner
	if (!held && !late) || attempts != rec.Attempt {
		if already {
			return true, nil
		}
		return false, nil
	}
	if err := checkRecord(rec, repoName, ref, sha, workflow, workflowSHA, job, stepsSHA,
		image, imageFile, imageSHA, imageRepo, imagePath, imageRef, imageRequestedRef,
		libRepo, libPath, libRef, libRequestedRef, libWorkflowSHA, libWorkflowDigest, libDigest,
		owner, runSecrets, runSecretSources, coveragePath, coverageFormat); err != nil {
		return false, err
	}
	if storedErr == nil && !already {
		return false, fmt.Errorf("runs: %s attempt %d already has a different record",
			id, rec.Attempt)
	}
	// A stop request outlives the attempt: the runner's exit code says how the process
	// ended, and the run's status says that a maintainer stopped it. Mapping the exit
	// code here would turn a canceled run into a failed one, which is the wrong promise.
	result := StatusOfRecord(rec)
	if cancelRequested != 0 {
		result = StatusCanceled
	}
	// A failed attempt with retry budget left goes back to the queue after a delay
	// instead of becoming the run's final result. Canceled runs are never retried, and
	// the configured max-attempts is a total cap shared with lost-runner attempts.
	retryPending := false
	nextAttemptAt := int64(0)
	if cancelRequested == 0 && (result == StatusFailed || result == StatusError) &&
		retryMaxAttempts > 0 && attempts < retryMaxAttempts {
		retryPending = true
		delay := ci.RetryDelay(time.Duration(retryBackoffSeconds)*time.Second, attempts)
		nextAttemptAt = now.Add(delay).Unix()
		result = StatusQueued
	}

	if !already {
		secrets, err := json.Marshal(rec.Secrets)
		if err != nil {
			return false, err
		}
		if _, err := tx.Exec(`INSERT INTO run_attempts
			(run_id, attempt, repo, ref, sha, workflow, workflow_sha, job, steps_sha,
			 exit, finished, signer, os, arch, image, image_file, image_sha,
			 image_repo, image_path, image_ref, image_requested_ref, runtime,
			 library_repo, library_path, library_ref, library_requested_ref, library_workflow_sha, library_workflow_digest, library_digest,
			 secrets, log_size, failure, failure_message, digest, created)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, rec.Attempt, rec.Repo, rec.Ref, rec.SHA, rec.Workflow, rec.WorkflowSHA,
			rec.Job, rec.StepsSHA, rec.Exit, rec.Finished.Unix(), rec.Signer,
			rec.OS, rec.Arch, rec.Image, rec.ImageFile, rec.ImageSHA,
			rec.ImageRepo, rec.ImagePath, rec.ImageRef, rec.ImageRequestedRef, rec.Runtime,
			rec.LibraryRepo, rec.LibraryPath, rec.LibraryRef, rec.LibraryRequestedRef, rec.LibraryWorkflowSHA, rec.LibraryWorkflowDigest, rec.LibraryDigest,
			string(secrets), rec.LogSize, rec.Failure, rec.FailureMessage, digest, now.Unix()); err != nil {
			return false, err
		}
		if _, err := tx.Exec(`DELETE FROM run_steps WHERE run_id = ? AND attempt = ?`,
			id, rec.Attempt); err != nil {
			return false, err
		}
		if _, err := tx.Exec(`DELETE FROM run_live_steps WHERE run_id = ? AND attempt = ?`,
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
		if setup := rec.Setup; setup != nil {
			// Step 0 sorts before the workflow's steps and can never collide with
			// one: they are numbered from 1.
			if _, err := tx.Exec(`INSERT INTO run_steps
				(run_id, attempt, number, name, started, finished, exit, log_offset, log_size)
				VALUES (?,?,0,?,?,?,?,?,?)`,
				id, rec.Attempt, setup.Name, setup.Started.UnixNano(), setup.Finished.UnixNano(),
				setup.Exit, setup.LogOffset, setup.LogSize); err != nil {
				return false, err
			}
		}
		if _, err := tx.Exec(`DELETE FROM run_attempt_artifacts WHERE run_id = ? AND attempt = ?`,
			id, rec.Attempt); err != nil {
			return false, err
		}
		for _, a := range rec.Artifacts {
			if _, err := tx.Exec(`INSERT INTO run_attempt_artifacts
				(run_id, attempt, name, oid, size, mode) VALUES (?,?,?,?,?,?)`,
				id, rec.Attempt, a.Name, a.OID, a.Size, a.Mode); err != nil {
				return false, err
			}
		}
		if _, err := tx.Exec(`DELETE FROM run_artifact_sets WHERE run_id = ? AND attempt = ?`,
			id, rec.Attempt); err != nil {
			return false, err
		}
		if _, err := tx.Exec(`DELETE FROM run_artifact_set_files WHERE run_id = ? AND attempt = ?`,
			id, rec.Attempt); err != nil {
			return false, err
		}
		for _, set := range rec.ArtifactSets {
			digest := artifactSetDigest(set)
			var total int64
			for _, f := range set.Files {
				total += f.Size
				if _, err := tx.Exec(`INSERT INTO run_artifact_set_files
					(run_id, attempt, artifact, name, oid, size, mode) VALUES (?,?,?,?,?,?,?)`,
					id, rec.Attempt, set.Name, f.Name, f.OID, f.Size, f.Mode); err != nil {
					return false, err
				}
			}
			if _, err := tx.Exec(`INSERT INTO run_artifact_sets
				(run_id, attempt, name, digest, files, bytes, created) VALUES (?,?,?,?,?,?,?)`,
				id, rec.Attempt, set.Name, digest, len(set.Files), total, now.Unix()); err != nil {
				return false, err
			}
		}
		if err := writeCoverage(tx, id, rec.Attempt, rec.Coverage, cov); err != nil {
			return false, err
		}
		if rec.LogSize > 0 {
			if _, err := tx.Exec(`INSERT INTO run_logs(run_id, attempt, size, created, updated)
				VALUES (?,?,?,?,?) ON CONFLICT(run_id, attempt) DO UPDATE SET
				size = excluded.size, updated = excluded.updated`,
				id, rec.Attempt, rec.LogSize, now.Unix(), now.Unix()); err != nil {
				return false, err
			}
		} else if _, err := tx.Exec(`DELETE FROM run_logs WHERE run_id = ? AND attempt = ?`,
			id, rec.Attempt); err != nil {
			return false, err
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
		if _, err := tx.Exec(`INSERT INTO run_artifacts(run_id, name, oid, size, mode) VALUES (?,?,?,?,?)`,
			id, a.Name, a.OID, a.Size, a.Mode); err != nil {
			return false, err
		}
	}
	res, err := tx.Exec(`UPDATE runs SET status = ?, exit_code = ?, finished = ?,
		lease_owner = '', lease_until = 0, next_attempt_at = ?,
		os = ?, arch = ?, image = ?, image_file = ?, image_sha = ?,
		image_repo = ?, image_path = ?, image_ref = ?,
		runtime = ?, failure = ?, failure_message = ?
		WHERE id = ? AND attempts = ? AND lease_owner = ? AND status IN (?, ?)`,
		result, rec.Exit, now.Unix(), nextAttemptAt, rec.OS, rec.Arch, rec.Image,
		rec.ImageFile, rec.ImageSHA, rec.ImageRepo, rec.ImagePath, rec.ImageRef,
		rec.Runtime, rec.Failure, rec.FailureMessage,
		id, rec.Attempt, owner, StatusRunning, StatusQueued)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 0 {
		if already {
			return true, nil
		}
		return false, nil
	}
	if !retryPending {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO run_dispatch(run_id, status, created, done)
			VALUES (?, ?, ?, 0)`, id, result, now.Unix()); err != nil {
			return false, err
		}
		if result != StatusSuccess {
			if err := cancelDependentsTx(tx, repoName, ref, sha, workflow, occurrence, job, result, now); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

// artifactSetDigest is the canonical manifest digest pinned by a consumer. Files
// are sorted by their published name, so an upload order change does not alter it.
func artifactSetDigest(set ArtifactSet) string {
	files := append([]Artifact(nil), set.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	payload := struct {
		Version int        `json:"version"`
		Name    string     `json:"name"`
		Files   []Artifact `json:"files"`
	}{Version: 1, Name: set.Name, Files: files}
	data, _ := json.Marshal(payload)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// cancelDependentsTx cancels queued runs in the same workflow occurrence whose
// needed job failed, and cascades to their dependents because their own job will
// never succeed either.
func cancelDependentsTx(tx *sql.Tx, repo, ref, sha, workflow, occurrence, failedJob, result string, now time.Time) error {
	seen := map[string]bool{failedJob: true}
	work := []string{failedJob}
	for len(work) > 0 {
		job := work[len(work)-1]
		work = work[:len(work)-1]
		rows, err := tx.Query(`SELECT r.id, r.job FROM runs r
			JOIN run_needs n ON n.run_id = r.id
			WHERE r.repo = ? AND r.ref = ? AND r.sha = ? AND r.workflow = ?
			  AND r.occurrence = ? AND n.job = ? AND r.status = ?`,
			repo, ref, sha, workflow, occurrence, job, StatusQueued)
		if err != nil {
			return err
		}
		type queued struct{ id, job string }
		var list []queued
		for rows.Next() {
			var q queued
			if err := rows.Scan(&q.id, &q.job); err != nil {
				rows.Close()
				return err
			}
			list = append(list, q)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, q := range list {
			if _, err := tx.Exec(`UPDATE runs SET status = ?, finished = ?, lease_owner = '',
				lease_until = 0, cancel_actor = ? WHERE id = ? AND status = ?`,
				StatusCanceled, now.Unix(), "dependency:"+job, q.id, StatusQueued); err != nil {
				return err
			}
			if !seen[q.job] {
				seen[q.job] = true
				work = append(work, q.job)
			}
		}
	}
	return nil
}

// checkRecord keeps an attempt from describing a different job than the one the
// queue handed out, or a different account than the one holding the lease.
func checkRecord(rec Record, repoName, ref, sha, workflow, workflowSHA, job, stepsSHA,
	image, imageFile, imageSHA, imageRepo, imagePath, imageRef, imageRequestedRef,
	libRepo, libPath, libRef, libRequestedRef, libWorkflowSHA, libWorkflowDigest, libDigest string,
	owner string, secrets []string, secretSources map[string]string, coveragePath, coverageFormat string) error {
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
	case image != "" && (rec.Image != image || rec.ImageFile != imageFile || rec.ImageSHA != imageSHA ||
		rec.ImageRepo != imageRepo || rec.ImagePath != imagePath || rec.ImageRef != imageRef ||
		rec.ImageRequestedRef != imageRequestedRef):
		return fmt.Errorf("runs: the record describes a different image than the one queued")
	case (libRepo != "" || libPath != "" || libRef != "" || libWorkflowSHA != "" || libWorkflowDigest != "" || libDigest != "") &&
		(rec.LibraryRepo != libRepo || rec.LibraryPath != libPath || rec.LibraryRef != libRef ||
			rec.LibraryRequestedRef != libRequestedRef ||
			rec.LibraryWorkflowSHA != libWorkflowSHA || rec.LibraryWorkflowDigest != libWorkflowDigest || rec.LibraryDigest != libDigest):
		return fmt.Errorf("runs: the record describes a different job definition than the one queued")
	case libRepo == "" && libPath == "" && libRef == "" && libWorkflowSHA == "" && libWorkflowDigest == "" && libDigest == "" &&
		(rec.LibraryRepo != "" || rec.LibraryPath != "" || rec.LibraryRef != "" ||
			rec.LibraryWorkflowSHA != "" || rec.LibraryWorkflowDigest != "" || rec.LibraryDigest != ""):
		return fmt.Errorf("runs: the record names a job definition the job did not use")
	}
	if rec.Coverage != nil {
		if coveragePath == "" || coverageFormat == "" {
			return fmt.Errorf("runs: the record publishes coverage the job did not declare")
		}
		if rec.Coverage.Path != coveragePath || rec.Coverage.Format != coverageFormat {
			return fmt.Errorf("runs: the record publishes coverage %s (%s), not %s (%s)",
				rec.Coverage.Path, rec.Coverage.Format, coveragePath, coverageFormat)
		}
	}
	// A record may name fewer secrets than the job declared — an absent one leaves
	// the variable unset — but never one the job did not ask for.
	pinned := make(map[string]bool, len(secrets))
	for _, name := range secrets {
		pinned[name] = true
	}
	for _, ref := range rec.Secrets {
		if !pinned[ref.Name] {
			return fmt.Errorf("runs: the record names %s, which was not a secret this run declared", ref.Name)
		}
		if source, ok := secretSources[ref.Name]; ok && source != "" {
			if ref.Source != source {
				return fmt.Errorf("runs: the record names source %s for %s, not %s", ref.Source, ref.Name, source)
			}
			continue
		}
		if ref.Source != "" && ref.Source != ref.Name {
			return fmt.Errorf("runs: the record names source %s for %s, not %s", ref.Source, ref.Name, ref.Name)
		}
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
	var secrets string
	err := s.db.QueryRow(`SELECT repo, ref, sha, workflow, workflow_sha, job, steps_sha,
		exit, finished, signer, os, arch, image, image_file, image_sha,
		image_repo, image_path, image_ref, image_requested_ref, runtime,
		library_repo, library_path, library_ref, library_requested_ref, library_workflow_sha, library_workflow_digest, library_digest,
		secrets, log_size, failure, failure_message FROM run_attempts WHERE run_id = ? AND attempt = ?`,
		id, attempt).Scan(&rec.Repo, &rec.Ref, &rec.SHA, &rec.Workflow, &rec.WorkflowSHA,
		&rec.Job, &rec.StepsSHA, &rec.Exit, &finished, &rec.Signer, &rec.OS, &rec.Arch,
		&rec.Image, &rec.ImageFile, &rec.ImageSHA,
		&rec.ImageRepo, &rec.ImagePath, &rec.ImageRef, &rec.ImageRequestedRef, &rec.Runtime,
		&rec.LibraryRepo, &rec.LibraryPath, &rec.LibraryRef, &rec.LibraryRequestedRef, &rec.LibraryWorkflowSHA, &rec.LibraryWorkflowDigest, &rec.LibraryDigest,
		&secrets, &rec.LogSize,
		&rec.Failure, &rec.FailureMessage)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rec.RunID = id
	rec.Attempt = attempt
	rec.Finished = time.Unix(finished, 0).UTC()
	if secrets != "" {
		if err := json.Unmarshal([]byte(secrets), &rec.Secrets); err != nil {
			return nil, fmt.Errorf("runs: %s attempt %d: bad secret list: %w", id, attempt, err)
		}
	}
	rows, err := s.db.Query(`SELECT number, name, started, finished, exit, log_offset, log_size
		FROM run_steps WHERE run_id = ? AND attempt = ? ORDER BY number`, id, attempt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var step StepResult
		var number int
		var started, stepFinished int64
		if err := rows.Scan(&number, &step.Name, &started, &stepFinished, &step.Exit,
			&step.LogOffset, &step.LogSize); err != nil {
			return nil, err
		}
		step.Started = time.Unix(0, started).UTC()
		step.Finished = time.Unix(0, stepFinished).UTC()
		if number == 0 {
			// The setup step sorts before the workflow's steps, which keep their
			// 1-based numbers. A record from before this row existed has none.
			rec.Setup = &step
			continue
		}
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
	cov, err := s.attemptCoverageRef(id, attempt)
	if err != nil {
		return nil, err
	}
	rec.Coverage = cov
	return &rec, nil
}

// AttemptArtifacts lists one attempt's published files, oldest name first.
func (s *Store) attemptArtifacts(id string, attempt int) ([]Artifact, error) {
	rows, err := s.db.Query(`SELECT name, oid, size, mode FROM run_attempt_artifacts
		WHERE run_id = ? AND attempt = ? ORDER BY name`, id, attempt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Artifact
	for rows.Next() {
		var a Artifact
		if err := rows.Scan(&a.Name, &a.OID, &a.Size, &a.Mode); err != nil {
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

// LogRef is one attempt's log: a file under the instance's log directory.
type LogRef struct {
	Attempt int
	Size    int64
	Created time.Time
}

// RecordLogSize records how many bytes the streamed log holds. It is accepted while
// this runner still holds the lease, and while its expired lease waits to be taken
// again: that attempt still owns the run, and a log that grows until a late finish
// is the log of the result. Once another runner leases the job, attempts has moved
// on and the old stream is refused.
func (s *Store) RecordLogSize(id, owner string, attempt int, size int64, now time.Time) (bool, error) {
	res, err := s.db.Exec(`INSERT INTO run_logs(run_id, attempt, size, created, updated)
		SELECT id, attempts, ?, ?, ? FROM runs
		WHERE id = ? AND attempts = ? AND lease_owner = ? AND status IN (?, ?)
		ON CONFLICT(run_id, attempt) DO UPDATE SET size = excluded.size, updated = excluded.updated`,
		size, now.Unix(), now.Unix(), id, attempt, owner, StatusRunning, StatusQueued)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RecordStepEvent writes one live step transition. It is accepted only while the
// runner still holds the running lease, so a runner that lost the job cannot leave
// a step behind. The same row is upserted on start and finish; the finish record
// later replaces the whole live view with run_steps.
func (s *Store) RecordStepEvent(id, owner string, ev StepEvent, now time.Time) (bool, error) {
	res, err := s.db.Exec(`INSERT INTO run_live_steps
		(run_id, attempt, number, name, status, started, finished, exit, log_offset, log_size, updated)
		SELECT id, attempts, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM runs
		WHERE id = ? AND attempts = ? AND lease_owner = ? AND status = ?
		ON CONFLICT(run_id, attempt, number) DO UPDATE SET
			name = excluded.name,
			status = excluded.status,
			started = excluded.started,
			finished = excluded.finished,
			exit = excluded.exit,
			log_offset = excluded.log_offset,
			log_size = excluded.log_size,
			updated = excluded.updated`,
		ev.Number, ev.Name, ev.Status, unixNano(ev.Started), unixNano(ev.Finished),
		ev.Exit, ev.LogOffset, ev.LogSize, now.Unix(),
		id, ev.Attempt, owner, StatusRunning)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// LiveSteps reads the in-flight steps for one attempt, ordered as the workflow
// declared them. A step missing from this list has not started yet.
func (s *Store) LiveSteps(id string, attempt int) ([]StepEvent, error) {
	rows, err := s.db.Query(`SELECT attempt, number, name, status, started, finished,
		exit, log_offset, log_size FROM run_live_steps
		WHERE run_id = ? AND attempt = ? ORDER BY number`, id, attempt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StepEvent
	for rows.Next() {
		var ev StepEvent
		var started, finished int64
		if err := rows.Scan(&ev.Attempt, &ev.Number, &ev.Name, &ev.Status,
			&started, &finished, &ev.Exit, &ev.LogOffset, &ev.LogSize); err != nil {
			return nil, err
		}
		if started != 0 {
			ev.Started = time.Unix(0, started).UTC()
		}
		if finished != 0 {
			ev.Finished = time.Unix(0, finished).UTC()
		}
		out = append(out, ev)
	}
	return out, rows.Err()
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

// Attestation returns the newest attempt's attestation, or nil when the run was
// finished without one.
func (s *Store) Attestation(id string) (*Attestation, error) {
	var a Attestation
	var created int64
	err := s.db.QueryRow(`SELECT run_id, attempt, signer, created
		FROM run_attestations WHERE run_id = ? ORDER BY attempt DESC LIMIT 1`, id).
		Scan(&a.RunID, &a.Attempt, &a.Signer, &created)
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
	rows, err := s.db.Query(`SELECT attempt, size, created FROM run_logs
		WHERE run_id = ? ORDER BY attempt`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LogRef
	for rows.Next() {
		var l LogRef
		var created int64
		if err := rows.Scan(&l.Attempt, &l.Size, &created); err != nil {
			return nil, err
		}
		l.Created = unix(created)
		out = append(out, l)
	}
	return out, rows.Err()
}

// ValidArtifactPath rejects a path the run cannot publish. It is the same rule
// release attachments and the download routes use; a run artifact is named by a
// runner rather than by a person, so a malformed path is a bug in the caller, not
// a format to support.
func ValidArtifactPath(path string) error { return artifactpath.Valid(path) }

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
		if _, err := tx.Exec(`INSERT INTO run_artifacts (run_id, name, oid, size, mode) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(run_id, name) DO UPDATE SET oid = excluded.oid, size = excluded.size, mode = excluded.mode`,
			id, a.Name, a.OID, a.Size, a.Mode); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

// Artifacts lists what a run published, by name.
func (s *Store) Artifacts(id string) ([]Artifact, error) {
	rows, err := s.db.Query(`SELECT name, oid, size, mode FROM run_artifacts WHERE run_id = ? ORDER BY name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Artifact
	for rows.Next() {
		var a Artifact
		if err := rows.Scan(&a.Name, &a.OID, &a.Size, &a.Mode); err != nil {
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
	rows, err := s.db.Query(`SELECT r.repo, a.oid FROM run_artifacts a
		JOIN runs r ON r.id = a.run_id
		UNION
		SELECT r.repo, f.oid FROM run_artifact_set_files f
		JOIN runs r ON r.id = f.run_id`)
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
// keeps dying is failed instead of cycling forever. A job that was asked to stop and
// whose runner died first becomes canceled rather than leasable again: the decision
// was made, and running it a second time would undo it.
//
// The owner is kept on a requeued row. The attempt may still be running, and if it
// finishes before another runner takes the job, its record is the real result.
// Keeping the name is what lets RecordAttempt and RecordLogSize tell that runner
// apart from a stranger; Lease replaces it and increments attempts, which closes
// the window for good.
func (s *Store) RequeueExpired(now time.Time) (requeued, canceled, failed int, err error) {
	res, err := s.db.Exec(`UPDATE runs SET status = ?, finished = ?, lease_owner = '', lease_until = 0,
		next_attempt_at = 0
		WHERE status = ? AND lease_until < ? AND cancel_requested = 1`,
		StatusCanceled, now.Unix(), StatusRunning, now.Unix())
	if err != nil {
		return 0, 0, 0, err
	}
	n, _ := res.RowsAffected()
	stopped := int(n)
	// A job with a retry block uses its max-attempts as the total attempt cap; a job
	// without one keeps the original five-attempt lost-runner recovery cap.
	res, err = s.db.Exec(`UPDATE runs SET status = ?, lease_until = 0, next_attempt_at = 0, finished = 0
		WHERE status = ? AND lease_until < ?
		  AND attempts < CASE WHEN retry_max_attempts > 0 THEN retry_max_attempts ELSE ? END`,
		StatusQueued, StatusRunning, now.Unix(), MaxAttempts)
	if err != nil {
		return 0, stopped, 0, err
	}
	back, _ := res.RowsAffected()
	res, err = s.db.Exec(`UPDATE runs SET status = ?, lease_owner = '', lease_until = 0, finished = ?,
		next_attempt_at = 0
		WHERE status = ? AND lease_until < ?
		  AND attempts >= CASE WHEN retry_max_attempts > 0 THEN retry_max_attempts ELSE ? END`,
		StatusFailed, now.Unix(), StatusRunning, now.Unix(), MaxAttempts)
	if err != nil {
		return int(back), stopped, 0, err
	}
	n, _ = res.RowsAffected()
	// A retry whose backoff has elapsed becomes immediately leasable. Clearing the
	// timestamp once here keeps the scheduler idempotent and wakes any parked runner.
	res, err = s.db.Exec(`UPDATE runs SET next_attempt_at = 0
		WHERE status = ? AND next_attempt_at > 0 AND next_attempt_at <= ?`,
		StatusQueued, now.Unix())
	if err != nil {
		return int(back), stopped, int(n), err
	}
	due, _ := res.RowsAffected()
	if back > 0 || due > 0 {
		// A requeued job or an elapsed retry is work somebody can pick up right now,
		// and the runner that died is not around to poll for it.
		s.notify()
	}
	return int(back), stopped, int(n), nil
}

// Get returns one run.
func (s *Store) Get(id string) (*Run, error) {
	row := s.db.QueryRow(`SELECT `+runColumns+` FROM runs WHERE id = ?`, id)
	return scanRun(row)
}

// ForSHA returns the newest run per (workflow, job) for a commit, so a gate can
// ask "did every job pass for this exact sha".
func (s *Store) ForSHA(repo, sha string) (map[string]*Run, error) {
	all, err := s.ForSHAs(repo, []string{sha})
	if err != nil {
		return nil, err
	}
	return all[sha], nil
}

// ForSHAs is ForSHA for a list: one query for every commit under review, keyed by
// commit. A page of change requests asks about every head at once instead of once
// per row.
func (s *Store) ForSHAs(repo string, shas []string) (map[string]map[string]*Run, error) {
	out := map[string]map[string]*Run{}
	if len(shas) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(shas)+1)
	args = append(args, repo)
	for _, sha := range shas {
		args = append(args, sha)
	}
	rows, err := s.db.Query(`SELECT `+runColumns+` FROM runs
		WHERE repo = ? AND sha IN (?`+strings.Repeat(",?", len(shas)-1)+`)
		  AND (ref LIKE 'refs/heads/%' OR ref LIKE '`+CandidateRefRoot+`%')
		ORDER BY created`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		byKey := out[r.SHA]
		if byKey == nil {
			byKey = map[string]*Run{}
			out[r.SHA] = byKey
		}
		// Later runs win: a retried job's newest attempt decides.
		byKey[r.Workflow+"\x00"+r.Job] = r
	}
	return out, rows.Err()
}

// CombinedResultPassed reports whether the combined result for this branch already
// ran this job for this commit, and passed.
//
// A combined result is published under a candidate ref and is the same tree, the same
// workflow and the same job on the same branch as the run a push would queue. When a
// landing lands that commit, the push is not new work: the tree already ran for this
// branch before it landed. The caller decides what to do with the answer; the queue
// only reports it, because "already tested" is a fact about a commit and not a rule
// about refs.
func (s *Store) CombinedResultPassed(repo, branch, sha, workflow, job string) (bool, error) {
	var found int
	err := s.db.QueryRow(`SELECT 1 FROM runs
		WHERE repo = ? AND branch = ? AND sha = ? AND workflow = ? AND job = ?
		  AND status = ? AND ref LIKE ? LIMIT 1`,
		repo, branch, sha, workflow, job, StatusSuccess, CandidateRefRoot+"%").
		Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Key identifies a run within a commit.
func Key(workflow, job string) string { return workflow + "\x00" + job }

// RecordSkip records why a job was not queued for a commit occurrence. Repeating
// the same queue pass updates the reason rather than adding another row.
func (s *Store) RecordSkip(repo, ref, sha, workflow, job, occurrence, reason string, now time.Time) error {
	if reason == "" {
		return nil
	}
	_, err := s.db.Exec(`INSERT INTO run_skips
		(repo, ref, sha, workflow, job, occurrence, reason, created)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(repo, ref, sha, workflow, job, occurrence) DO UPDATE SET
			reason = excluded.reason, created = excluded.created`,
		repo, ref, sha, workflow, job, occurrence, reason, now.Unix())
	return err
}

// Skips returns the newest recorded skip reason per workflow job for a commit.
func (s *Store) Skips(repo, sha string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT workflow, job, reason FROM run_skips
		WHERE repo = ? AND sha = ? ORDER BY created`, repo, sha)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var workflow, job, reason string
		if err := rows.Scan(&workflow, &job, &reason); err != nil {
			return nil, err
		}
		out[Key(workflow, job)] = reason
	}
	return out, rows.Err()
}

// HasOccurrence reports whether a run with this event occurrence has already been
// queued for the repository. Occurrence is durable, so an event that is meant to
// fire once per key can check the queue after a restart instead of emitting again.
// The row's status does not matter: a finished or canceled run still records that
// the event happened.
func (s *Store) HasOccurrence(repo, occurrence string) (bool, error) {
	if repo == "" || occurrence == "" {
		return false, nil
	}
	var found int
	err := s.db.QueryRow(`SELECT 1 FROM runs WHERE repo = ? AND occurrence = ? LIMIT 1`,
		repo, occurrence).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// AutoMerge is one merger's request to land a change as soon as its combined result
// is green. It records who asked, because that account is the one the landing runs
// as and whose permission is rechecked when the branch finally moves.
type AutoMerge struct {
	Repo    string
	Request string
	Actor   string
	Created time.Time
}

// ArmAutoMerge records that actor wants request landed when it is ready. Arming
// twice keeps the first intent: the actor is the person who asked first, and the
// page shows the same state either way.
func (s *Store) ArmAutoMerge(repo, request, actor string, now time.Time) error {
	_, err := s.db.Exec(`INSERT INTO auto_merges(repo, request, actor, created) VALUES (?,?,?,?)
		ON CONFLICT(repo, request) DO NOTHING`, repo, request, actor, now.Unix())
	if err != nil {
		return err
	}
	// The landing worker publishes the combined result as its first step, so a
	// caller's click is the moment that work is owed; waiting for the sweep would
	// only add latency to something already decided.
	if s.OnArm != nil {
		s.OnArm()
	}
	return nil
}

// DisarmAutoMerge forgets one intent. It is a no-op when there was none.
func (s *Store) DisarmAutoMerge(repo, request string) error {
	_, err := s.db.Exec(`DELETE FROM auto_merges WHERE repo = ? AND request = ?`, repo, request)
	return err
}

// AutoMerges lists every armed request. The worker rechecks each one against the
// current repository and approvals, so a row is a hint to look, not an authorisation.
func (s *Store) AutoMerges() ([]AutoMerge, error) {
	rows, err := s.db.Query(`SELECT repo, request, actor, created FROM auto_merges ORDER BY created, repo, request`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AutoMerge
	for rows.Next() {
		var a AutoMerge
		var created int64
		if err := rows.Scan(&a.Repo, &a.Request, &a.Actor, &created); err != nil {
			return nil, err
		}
		a.Created = time.Unix(created, 0).UTC()
		out = append(out, a)
	}
	return out, rows.Err()
}

// AutoMerge returns one armed intent, or nil when the request is not armed.
func (s *Store) AutoMerge(repo, request string) (*AutoMerge, error) {
	var a AutoMerge
	var created int64
	err := s.db.QueryRow(`SELECT repo, request, actor, created FROM auto_merges
		WHERE repo = ? AND request = ?`, repo, request).Scan(&a.Repo, &a.Request, &a.Actor, &created)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.Created = time.Unix(created, 0).UTC()
	return &a, nil
}

// HasPending reports whether a commit still has a queued or running job. Candidate
// refs are deleted only after this is false: the runner fetches the commit by id,
// and a ref removed underneath a queued job turns it into a failure.
func (s *Store) HasPending(repo, sha string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM runs WHERE repo = ? AND sha = ? AND status IN (?, ?)`,
		repo, sha, StatusQueued, StatusRunning).Scan(&n)
	return n > 0, err
}

// Recent returns the newest runs for a repository.
func (s *Store) Recent(repo string, limit int) ([]*Run, error) {
	rows, err := s.db.Query(`SELECT `+runColumns+` FROM runs
		WHERE repo = ? ORDER BY created DESC LIMIT ?`, repo, limit)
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

// SearchFilter narrows a run listing. Empty fields are no filter; SHA is a prefix,
// which is how a command accepts the abbreviated commit a person copied rather than
// demanding all forty characters.
type SearchFilter struct {
	Status string
	Branch string
	SHA    string
	Limit  int
}

// Search returns a repository's runs newest first, narrowed by filter. It is the
// query behind `vole run list`: the same rows the runs page shows, without the
// pager, because a command that diagnoses one build is not reading page six.
func (s *Store) Search(repo string, f SearchFilter) ([]*Run, error) {
	if f.Limit < 1 {
		return nil, nil
	}
	query := `SELECT ` + runColumns + ` FROM runs WHERE repo = ?`
	args := []any{repo}
	if f.Status != "" {
		query += ` AND status = ?`
		args = append(args, f.Status)
	}
	if f.Branch != "" {
		query += ` AND branch = ?`
		args = append(args, f.Branch)
	}
	if f.SHA != "" {
		if len(f.SHA) == 40 {
			query += ` AND sha = ?`
			args = append(args, f.SHA)
		} else {
			query += ` AND sha LIKE ?`
			args = append(args, f.SHA+"%")
		}
	}
	query += ` ORDER BY created DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.db.Query(query, args...)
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

// RecentPage returns one page of a repository's runs, newest first. status filters
// to one value when it is not empty. A list page counts the rows first, so this
// query takes the offset the pager already calculated instead of a limit alone.
func (s *Store) RecentPage(repo, status string, limit, offset int) ([]*Run, error) {
	if limit < 1 {
		return nil, nil
	}
	query := `SELECT ` + runColumns + ` FROM runs WHERE repo = ?`
	args := []any{repo}
	if status != "" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY created DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.db.Query(query, args...)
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

// StatusCounts groups a repository's runs by status. The page sums the values for
// the unfiltered total, so one query feeds every chip and the pager. A status with
// no runs is absent; a caller treats a missing key as zero.
func (s *Store) StatusCounts(repo string) (map[string]int, error) {
	rows, err := s.db.Query(`SELECT status, COUNT(*) FROM runs WHERE repo = ? GROUP BY status`, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		out[status] = n
	}
	return out, rows.Err()
}

type scannable interface{ Scan(...any) error }

// Held reports whether owner may still speak for id: it holds the lease, or its
// lease expired and the job is waiting for another runner. In the second case this
// is still the last attempt, so a late log or finish belongs to it. Once Lease
// gives the job to somebody else, the owner and attempt change and the old runner
// is a stranger.
func (s *Store) Held(id, owner string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM runs
		WHERE id = ? AND lease_owner = ? AND status IN (?, ?)`,
		id, owner, StatusRunning, StatusQueued).Scan(&n)
	return n > 0, err
}

func scanRun(row scannable) (*Run, error) {
	var r Run
	var steps, artifacts, releaseArtifacts string
	var artifactDecls, needs, inputs string
	var tagAnnotated, cancelRequested, nonInterruptible, concurrencyCancel int
	var leaseUntil, created, started, finished, retryBackoff, nextAttemptAt int64
	var env, secrets, secretSources, libraryFiles string
	if err := row.Scan(&r.ID, &r.Repo, &r.Ref, &r.Branch, &r.SHA, &r.Workflow, &r.WorkflowSHA,
		&r.WorkflowName, &r.WorkflowDescription, &r.Job, &r.JobName, &r.JobDescription,
		&r.Trigger, &r.TriggerAction, &r.EventPayload, &r.Occurrence, &r.Subject,
		&steps, &r.StepsSHA, &artifacts, &releaseArtifacts, &r.PagesPath,
		&r.CoveragePath, &r.CoverageFormat, &r.Tag, &tagAnnotated,
		&secrets, &secretSources, &r.Status, &r.Attempts, &r.LeaseOwner, &leaseUntil,
		&created, &started, &finished, &r.ExitCode, &r.OS, &r.Arch,
		&r.Image, &r.ImageFile, &r.ImageDefinition, &r.ImageSHA,
		&r.ImageRepo, &r.ImagePath, &r.ImageRef, &r.ImageRequestedRef,
		&r.LibraryRepo, &r.LibraryPath, &r.LibraryRef, &r.LibraryRequestedRef, &r.LibraryWorkflowSHA, &r.LibraryWorkflowDigest, &r.LibraryDigest, &libraryFiles,
		&r.Platform, &r.Architecture,
		&r.Runtime, &r.Network, &r.Policy, &r.PolicyFile, &r.PolicyDefinition, &r.PolicySHA,
		&r.Timeout, &r.Bot, &env,
		&cancelRequested, &r.CancelActor, &r.Failure, &r.FailureMessage,
		&artifactDecls, &needs, &inputs, &r.TriggerRunID,
		&r.ConcurrencyGroup, &r.ConcurrencyPolicy, &r.ConcurrencyScope, &concurrencyCancel,
		&r.SupersededBy, &nonInterruptible,
		&r.RetryMaxAttempts, &retryBackoff, &nextAttemptAt,
		&r.HasLog); err != nil {
		return nil, err
	}
	if artifactDecls != "" {
		if err := json.Unmarshal([]byte(artifactDecls), &r.ArtifactDecls); err != nil {
			return nil, fmt.Errorf("runs: %s: bad artifact declarations: %w", r.ID, err)
		}
	}
	if needs != "" {
		if err := json.Unmarshal([]byte(needs), &r.Needs); err != nil {
			return nil, fmt.Errorf("runs: %s: bad needs: %w", r.ID, err)
		}
	}
	if inputs != "" {
		if err := json.Unmarshal([]byte(inputs), &r.Inputs); err != nil {
			return nil, fmt.Errorf("runs: %s: bad inputs: %w", r.ID, err)
		}
	}
	if env != "" {
		if err := json.Unmarshal([]byte(env), &r.Env); err != nil {
			return nil, fmt.Errorf("runs: %s: bad environment: %w", r.ID, err)
		}
	}
	if secrets != "" {
		if err := json.Unmarshal([]byte(secrets), &r.Secrets); err != nil {
			return nil, fmt.Errorf("runs: %s: bad secret list: %w", r.ID, err)
		}
	}
	if secretSources != "" {
		if err := json.Unmarshal([]byte(secretSources), &r.SecretSources); err != nil {
			return nil, fmt.Errorf("runs: %s: bad secret sources: %w", r.ID, err)
		}
	}
	if libraryFiles != "" && libraryFiles != "[]" && libraryFiles != "null" {
		if err := json.Unmarshal([]byte(libraryFiles), &r.LibraryFiles); err != nil {
			return nil, fmt.Errorf("runs: %s: bad library files: %w", r.ID, err)
		}
	}
	r.TagAnnotated = tagAnnotated != 0
	r.CancelRequested = cancelRequested != 0
	r.ConcurrencyCancelInProgress = concurrencyCancel != 0
	r.NonInterruptible = nonInterruptible != 0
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
	r.RetryBackoff = time.Duration(retryBackoff) * time.Second
	r.NextAttemptAt = unix(nextAttemptAt)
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

func unixNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func unix(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0).UTC()
}

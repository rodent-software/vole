package runs

// Artifact handoff: named artifact sets, dependency lookup, input pins, and the
// durable queue of finished runs whose workflow-run triggers are still owed.

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// JobRun returns the newest run for one job in a workflow occurrence. It is how a
// dependency and a from-job input find their producer without trusting a name from
// the workflow again at execution time.
func (s *Store) JobRun(repo, ref, sha, workflow, occurrence, job string) (*Run, error) {
	row := s.db.QueryRow(`SELECT `+runColumns+` FROM runs
		WHERE repo = ? AND ref = ? AND sha = ? AND workflow = ? AND occurrence = ? AND job = ?
		ORDER BY created DESC LIMIT 1`,
		repo, ref, sha, workflow, occurrence, job)
	r, err := scanRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

// LatestArtifactSet returns the newest attempt of runID that published the named
// artifact. The run must belong to repo.
func (s *Store) LatestArtifactSet(repo, runID, name string) (*ResolvedArtifactSet, error) {
	var set ResolvedArtifactSet
	var attempt int64
	err := s.db.QueryRow(`SELECT s.run_id, s.attempt, s.name, s.digest, r.job, r.workflow, r.ref, r.repo, r.sha
		FROM run_artifact_sets s JOIN runs r ON r.id = s.run_id
		WHERE s.run_id = ? AND r.repo = ? AND s.name = ?
		ORDER BY s.attempt DESC LIMIT 1`, runID, repo, name).
		Scan(&set.RunID, &attempt, &set.Name, &set.Digest, &set.Job, &set.Workflow, &set.Ref, &set.Repo, &set.SHA)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("runs: read artifact set %q of %s: %w", name, runID, err)
	}
	set.Attempt = int(attempt)
	files, err := s.artifactSetFiles(repo, runID, set.Attempt, name)
	if err != nil {
		return nil, err
	}
	set.Files = files
	return &set, nil
}

// ArtifactSetAt returns one exact attempt's named artifact set. Consumer pins use
// this rather than LatestArtifactSet so a rerun of the producer cannot change the
// bytes a retried consumer receives.
func (s *Store) ArtifactSetAt(repo, runID string, attempt int, name string) (*ResolvedArtifactSet, error) {
	var set ResolvedArtifactSet
	var attemptOut int64
	err := s.db.QueryRow(`SELECT s.run_id, s.attempt, s.name, s.digest, r.job, r.workflow, r.ref, r.repo, r.sha
		FROM run_artifact_sets s JOIN runs r ON r.id = s.run_id
		WHERE s.run_id = ? AND s.attempt = ? AND s.name = ? AND r.repo = ?`,
		runID, attempt, name, repo).
		Scan(&set.RunID, &attemptOut, &set.Name, &set.Digest, &set.Job, &set.Workflow, &set.Ref, &set.Repo, &set.SHA)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("runs: read artifact set %q of %s attempt %d: %w", name, runID, attempt, err)
	}
	set.Attempt = int(attemptOut)
	files, err := s.artifactSetFiles(repo, runID, set.Attempt, name)
	if err != nil {
		return nil, err
	}
	set.Files = files
	return &set, nil
}

func (s *Store) artifactSetFiles(repo, runID string, attempt int, name string) ([]Artifact, error) {
	rows, err := s.db.Query(`SELECT f.name, f.oid, f.size, f.mode
		FROM run_artifact_set_files f JOIN runs r ON r.id = f.run_id
		WHERE f.run_id = ? AND f.attempt = ? AND f.artifact = ? AND r.repo = ?
		ORDER BY f.name`, runID, attempt, name, repo)
	if err != nil {
		return nil, fmt.Errorf("runs: read artifact set files: %w", err)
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

// PinnedInputs lists the resolved inputs for a run, ordered by artifact name.
func (s *Store) PinnedInputs(runID string) ([]InputPin, error) {
	rows, err := s.db.Query(`SELECT artifact, input_from, path, producer_run,
		producer_attempt, producer_job, digest FROM run_input_pins
		WHERE run_id = ? ORDER BY artifact`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InputPin
	for rows.Next() {
		var p InputPin
		if err := rows.Scan(&p.Artifact, &p.From, &p.Path, &p.ProducerRun,
			&p.ProducerAttempt, &p.ProducerJob, &p.Digest); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PinInputs records exact producer artifact sets for a run. Existing pins are
// preserved: a requeue or rerun must keep the bytes the first attempt was given.
func (s *Store) PinInputs(runID string, pins []InputPin) error {
	if len(pins) == 0 {
		return nil
	}
	return s.writeTx(func(tx *sql.Tx) error {
		for _, p := range pins {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO run_input_pins
				(run_id, artifact, input_from, path, producer_run, producer_attempt, producer_job, digest)
				VALUES (?,?,?,?,?,?,?,?)`,
				runID, p.Artifact, p.From, p.Path, p.ProducerRun, p.ProducerAttempt, p.ProducerJob, p.Digest); err != nil {
				return err
			}
		}
		return nil
	})
}

// RunDispatch is one finished run waiting for workflow-run triggers to be
// evaluated. The row is inserted in the attempt transaction; the server loop marks
// it done after dispatching matching workflows.
type RunDispatch struct {
	RunID  string
	Status string
}

// PendingDispatches returns completed runs whose workflow-run triggers have not
// been dispatched, oldest first.
func (s *Store) PendingDispatches(limit int) ([]RunDispatch, error) {
	if limit < 1 {
		limit = 64
	}
	rows, err := s.db.Query(`SELECT run_id, status FROM run_dispatch
		WHERE done = 0 ORDER BY created, run_id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunDispatch
	for rows.Next() {
		var d RunDispatch
		if err := rows.Scan(&d.RunID, &d.Status); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// MarkDispatched records that the finished run's workflow-run triggers were
// evaluated. Marking even a failed dispatch prevents a poison workflow from
// retrying forever; the server logs the problem.
func (s *Store) MarkDispatched(runID string, now time.Time) error {
	_, err := s.db.Exec(`UPDATE run_dispatch SET done = 1 WHERE run_id = ? AND done = 0`, runID)
	return err
}

// ArtifactSets lists the named artifact sets published by the newest attempt of
// runID that has any, ordered by name. The caller must already have checked that
// runID belongs to repo.
func (s *Store) ArtifactSets(repo, runID string) ([]ResolvedArtifactSet, error) {
	rows, err := s.db.Query(`SELECT s.name, s.digest, r.job, r.workflow, r.ref, r.repo, r.sha, r.attempts
		FROM run_artifact_sets s JOIN runs r ON r.id = s.run_id
		WHERE s.run_id = ? AND s.attempt = r.attempts AND r.repo = ?
		ORDER BY s.name`, runID, repo)
	if err != nil {
		return nil, fmt.Errorf("runs: read artifact sets: %w", err)
	}
	var sets []ResolvedArtifactSet
	for rows.Next() {
		var set ResolvedArtifactSet
		var attempts int64
		if err := rows.Scan(&set.Name, &set.Digest, &set.Job, &set.Workflow, &set.Ref, &set.Repo, &set.SHA, &attempts); err != nil {
			rows.Close()
			return nil, fmt.Errorf("runs: read artifact set: %w", err)
		}
		set.RunID = runID
		set.Attempt = int(attempts)
		sets = append(sets, set)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range sets {
		files, err := s.artifactSetFiles(repo, runID, sets[i].Attempt, sets[i].Name)
		if err != nil {
			return nil, err
		}
		sets[i].Files = files
	}
	return sets, nil
}

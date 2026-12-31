package runs

import (
	"database/sql"
	"time"
)

// applyConcurrencyTx retires older queued runs in a latest-wins group and asks
// interruptible running jobs in it to stop. The group's active run still holds its
// lease until its runner reports the stopped attempt; Lease refuses a new run while
// any job in the group is running, so the successor cannot overlap the old work.
// Jobs in the same workflow occurrence (the same cohort) are never superseded by
// each other: one push's jobs share a group when the workflow declares it at the
// workflow level. Runs from the same repository event (the same EventBatch) are
// likewise one event's actions, not newer work superseding an older occurrence.
func applyConcurrencyTx(tx *sql.Tx, r Run, now time.Time) error {
	if r.ConcurrencyGroup == "" || r.ConcurrencyPolicy != "latest" {
		return nil
	}
	actor := "concurrency:" + r.ID
	type victim struct {
		id, job, workflow, ref, sha, occurrence string
	}
	rows, err := tx.Query(`SELECT id, job, workflow, ref, sha, occurrence FROM runs
		WHERE repo = ? AND concurrency_group = ? AND status = ?
		  AND NOT (workflow = ? AND ref = ? AND sha = ? AND occurrence = ?)
		  AND NOT (event_batch <> '' AND event_batch = ?)
		ORDER BY created, id`,
		r.Repo, r.ConcurrencyGroup, StatusQueued,
		r.Workflow, r.Ref, r.SHA, r.Occurrence, r.EventBatch)
	if err != nil {
		return err
	}
	var victims []victim
	for rows.Next() {
		var v victim
		if err := rows.Scan(&v.id, &v.job, &v.workflow, &v.ref, &v.sha, &v.occurrence); err != nil {
			rows.Close()
			return err
		}
		victims = append(victims, v)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, v := range victims {
		if _, err := tx.Exec(`UPDATE runs SET status = ?, finished = ?, lease_owner = '',
			lease_until = 0, cancel_requested = 0, cancel_actor = ?, superseded_by = ?
			WHERE id = ? AND status = ?`,
			StatusCanceled, now.Unix(), actor, r.ID, v.id, StatusQueued); err != nil {
			return err
		}
		// A queued job that never ran still has dependents in the same workflow
		// occurrence. Retire them now rather than leaving rows waiting for a
		// dependency that will never succeed.
		if err := cancelDependentsTx(tx, r.Repo, v.ref, v.sha, v.workflow, v.occurrence, v.job, StatusCanceled, now); err != nil {
			return err
		}
	}
	if !r.ConcurrencyCancelInProgress {
		return nil
	}
	if _, err := tx.Exec(`UPDATE runs SET cancel_requested = 1, cancel_actor = ?, superseded_by = ?
		WHERE repo = ? AND concurrency_group = ? AND status = ? AND non_interruptible = 0
		  AND cancel_requested = 0
		  AND NOT (workflow = ? AND ref = ? AND sha = ? AND occurrence = ?)
		  AND NOT (event_batch <> '' AND event_batch = ?)`,
		actor, r.ID, r.Repo, r.ConcurrencyGroup, StatusRunning,
		r.Workflow, r.Ref, r.SHA, r.Occurrence, r.EventBatch); err != nil {
		return err
	}
	return nil
}

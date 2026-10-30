package index

// The activity feed's state changes: closed, reopened and merged events.
//
// The event is a metadata commit subject, so the refresh derives it from the
// commits in the range it is applying. The rows are keyed by commit, which is
// what makes an interrupted refresh safe to retry: the work it already did is
// ignored rather than duplicated.

import (
	"database/sql"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/metadata"
)

// insertStateChanges records the events among a set of metadata commits, which
// arrive newest first. The ordinal is assigned oldest first so that two events in
// the same second keep the order the branch has them; commit times are seconds,
// and a close followed by a reopen often lands inside one.
func insertStateChanges(tx *sql.Tx, repoID string, commits []git.Commit) error {
	var next int
	if err := tx.QueryRow(
		`SELECT COALESCE(MAX(ordinal), 0) FROM state_changes WHERE repo_id=?`, repoID).Scan(&next); err != nil {
		return err
	}
	for i := len(commits) - 1; i >= 0; i-- {
		c := commits[i]
		kind, id, state, ok := metadata.ParseStateSubject(c.Subject)
		if !ok {
			continue
		}
		next++
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO state_changes(repo_id, sha, kind, id, state, actor, at, ordinal)
			 VALUES(?,?,?,?,?,?,?,?)`,
			repoID, c.SHA, kind, id, state, c.Author, c.When, next); err != nil {
			return err
		}
	}
	return nil
}

// StateChanges returns a repo's state changes newest first. A limit of zero
// returns all of them; the feed asks for a window, the rebuild needs none.
func (s *Store) StateChanges(repoID string, limit int) ([]metadata.StateChange, error) {
	q := `SELECT kind, id, state, actor, at FROM state_changes
	      WHERE repo_id=? ORDER BY ordinal DESC`
	args := []any{repoID}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []metadata.StateChange
	for rows.Next() {
		var (
			sc metadata.StateChange
			at int64
		)
		if err := rows.Scan(&sc.Kind, &sc.ID, &sc.State, &sc.Actor, &at); err != nil {
			return nil, err
		}
		sc.Time = time.Unix(at, 0).UTC()
		out = append(out, sc)
	}
	return out, rows.Err()
}

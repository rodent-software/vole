// Package pin stores the repositories an instance admin has pinned to the
// landing page.
//
// A pin is instance configuration, not a property of the repository or of its
// derived index. It lives in the instance database beside the roster, access
// rules, and release channels, so rebuilding the index cannot discard it and a
// repository rename keeps the pin because the key is the stable repository id.
package pin

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"

	"rodent.software/vole/internal/sqlstore"
)

// Store is the authoritative pinned-repository table.
type Store struct{ db *sql.DB }

// Open opens the pin table in an existing instance database. Nothing here may
// create the database: a missing file is an instance that was never initialised.
func Open(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("pin: %s is missing; run vole admin init", path)
	}
	db, err := sqlstore.Open(path, sqlstore.Options{MaxConns: 4})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS pinned_repos (
  repo_id   TEXT PRIMARY KEY,
  pinned_by TEXT NOT NULL,
  pinned_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS pinned_repos_order ON pinned_repos(pinned_at, repo_id);
`); err != nil {
		db.Close()
		return nil, fmt.Errorf("pin: create schema: %w", err)
	}
	return s, nil
}

// Close releases the database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// List returns the pinned repository ids in the order they were pinned, oldest
// first. An empty list is a valid instance with nothing pinned.
func (s *Store) List() ([]string, error) {
	rows, err := s.db.Query(`SELECT repo_id FROM pinned_repos ORDER BY pinned_at, repo_id`)
	if err != nil {
		return nil, fmt.Errorf("pin: list: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Pin adds a repository to the home page. Pinning one already pinned leaves its
// position and timestamp alone, so a repeated click is idempotent.
func (s *Store) Pin(repoID, actor string, at time.Time) error {
	if strings.TrimSpace(repoID) == "" {
		return fmt.Errorf("pin: a repository id is required")
	}
	if strings.TrimSpace(actor) == "" {
		return fmt.Errorf("pin: an actor is required")
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err := s.db.Exec(`
INSERT INTO pinned_repos(repo_id, pinned_by, pinned_at)
VALUES (?,?,?)
ON CONFLICT(repo_id) DO NOTHING`, repoID, actor, at.UTC().Unix())
	if err != nil {
		return fmt.Errorf("pin: pin %s: %w", repoID, err)
	}
	return nil
}

// Unpin removes a repository from the home page. The bool reports whether a pin
// existed.
func (s *Store) Unpin(repoID string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM pinned_repos WHERE repo_id=?`, repoID)
	if err != nil {
		return false, fmt.Errorf("pin: unpin %s: %w", repoID, err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

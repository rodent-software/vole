// Package channel stores release channels: server-side pointers from a stable
// name to one release, which stays frozen while the channel names it.
//
// A channel is consumed from the instance's public URL, not cloned, so the source
// of truth is the instance database rather than the repository's metadata branch.
// It lives beside the roster in instance.db, not in the derived index, because a
// channel move has no Git worktree to touch and an index rebuild must not be able
// to discard one. The target tag name and tag object are recorded; the web and
// the SSH verbs resolve the tag in the repository and report a dangling channel
// when it no longer matches.
package channel

import (
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"rodent.software/vole/internal/sqlstore"
)

const (
	// MaxNameLen bounds the URL segment.
	MaxNameLen = 32
	// MaxTagLen is generous for a tag name and still bounds a row.
	MaxTagLen = 200
	// MaxDescription bounds the prose shown on the releases page.
	MaxDescription = 8 << 10
)

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Channel is one mutable alias for a release.
type Channel struct {
	Name          string
	Release       string
	ReleaseObject string
	UpdatedBy     string
	UpdatedAt     time.Time
	Description   string
}

// ValidName checks the URL segment. Lowercase keeps the URL and the database key
// from differing by case.
func ValidName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("a channel needs a name")
	case len(name) > MaxNameLen:
		return fmt.Errorf("channel name is %d bytes, limit %d", len(name), MaxNameLen)
	case !nameRE.MatchString(name):
		return fmt.Errorf("channel name %q must be lowercase letters, digits, and dashes, starting with a letter or digit", name)
	}
	return nil
}

func validObjectID(id string) error {
	if len(id) != 40 && len(id) != 64 {
		return fmt.Errorf("release_object %q is not a 40- or 64-character object id", id)
	}
	if _, err := hex.DecodeString(id); err != nil {
		return fmt.Errorf("release_object %q is not hexadecimal", id)
	}
	return nil
}

func validate(ch *Channel) error {
	switch {
	case ValidName(ch.Name) != nil:
		return ValidName(ch.Name)
	case ch.Release == "":
		return fmt.Errorf("a channel needs a release tag")
	case len(ch.Release) > MaxTagLen:
		return fmt.Errorf("release tag is %d bytes, limit %d", len(ch.Release), MaxTagLen)
	case strings.ContainsAny(ch.Release, "\x00\n\r\t"):
		return fmt.Errorf("release tag %q contains a control character", ch.Release)
	}
	if err := validObjectID(ch.ReleaseObject); err != nil {
		return err
	}
	if strings.TrimSpace(ch.UpdatedBy) == "" {
		return fmt.Errorf("updated_by is required")
	}
	if ch.UpdatedAt.IsZero() {
		return fmt.Errorf("updated_at is required")
	}
	if len(ch.Description) > MaxDescription {
		return fmt.Errorf("description is %d bytes, limit %d", len(ch.Description), MaxDescription)
	}
	return nil
}

// Store is the authoritative channel table. It lives in the instance database
// with the roster: a channel is source state, not a row an index rebuild may
// discard.
type Store struct{ db *sql.DB }

// Open opens the channel table in an existing instance database. The file is the
// one the roster, sessions and access rules already use, so nothing here may
// create it: a missing database is an instance that was never initialised.
func Open(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("channel: %s is missing; run vole admin init", path)
	}
	db, err := sqlstore.Open(path, sqlstore.Options{MaxConns: 4})
	if err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS release_channels (
  repo_id     TEXT NOT NULL,
  name        TEXT NOT NULL,
  tag         TEXT NOT NULL,
  tag_object  TEXT NOT NULL,
  updated_by  TEXT NOT NULL,
  updated_at  INTEGER NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (repo_id, name)
);
CREATE INDEX IF NOT EXISTS release_channels_tag ON release_channels(repo_id, tag);
`); err != nil {
		db.Close()
		return nil, fmt.Errorf("channel: create schema: %w", err)
	}
	return s, nil
}

// Close releases the database.
// OpenReader opens the channel table for a caller that only reads. The push
// hook decides whether a release may change, and a push must not be the reason a
// schema is written.
func OpenReader(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("channel: %s is missing; run vole admin init", path)
	}
	d, err := sqlstore.Open(path, sqlstore.Options{MaxConns: 4, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return &Store{db: d}, nil
}

func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Set creates or moves a channel. One row per (repository, name); a move replaces
// the target and metadata in one statement.
func (s *Store) Set(repoID string, ch Channel) error {
	if err := validate(&ch); err != nil {
		return err
	}
	_, err := s.db.Exec(`
INSERT INTO release_channels(repo_id, name, tag, tag_object, updated_by, updated_at, description)
VALUES (?,?,?,?,?,?,?)
ON CONFLICT(repo_id, name) DO UPDATE SET
  tag=excluded.tag,
  tag_object=excluded.tag_object,
  updated_by=excluded.updated_by,
  updated_at=excluded.updated_at,
  description=excluded.description`,
		repoID, ch.Name, ch.Release, ch.ReleaseObject, ch.UpdatedBy, ch.UpdatedAt.Unix(), ch.Description)
	if err != nil {
		return fmt.Errorf("channel: set %s: %w", ch.Name, err)
	}
	return nil
}

// Clear removes a channel. The bool reports whether a row existed.
func (s *Store) Clear(repoID, name string) (bool, error) {
	if err := ValidName(name); err != nil {
		return false, err
	}
	res, err := s.db.Exec(`DELETE FROM release_channels WHERE repo_id=? AND name=?`, repoID, name)
	if err != nil {
		return false, fmt.Errorf("channel: clear %s: %w", name, err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// Get returns one channel.
func (s *Store) Get(repoID, name string) (Channel, bool, error) {
	var ch Channel
	var at int64
	err := s.db.QueryRow(`
SELECT name, tag, tag_object, updated_by, updated_at, description
FROM release_channels WHERE repo_id=? AND name=?`, repoID, name).
		Scan(&ch.Name, &ch.Release, &ch.ReleaseObject, &ch.UpdatedBy, &at, &ch.Description)
	if errors.Is(err, sql.ErrNoRows) {
		return Channel{}, false, nil
	}
	if err != nil {
		return Channel{}, false, err
	}
	ch.UpdatedAt = time.Unix(at, 0).UTC()
	return ch, true, nil
}

// List returns every channel for a repository, sorted by name.
func (s *Store) List(repoID string) ([]Channel, error) {
	rows, err := s.db.Query(`
SELECT name, tag, tag_object, updated_by, updated_at, description
FROM release_channels WHERE repo_id=? ORDER BY name`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		var ch Channel
		var at int64
		if err := rows.Scan(&ch.Name, &ch.Release, &ch.ReleaseObject, &ch.UpdatedBy, &at, &ch.Description); err != nil {
			return nil, err
		}
		ch.UpdatedAt = time.Unix(at, 0).UTC()
		out = append(out, ch)
	}
	return out, rows.Err()
}

// ForTag returns the channel names that currently name a tag, sorted.
func (s *Store) ForTag(repoID, tag string) ([]string, error) {
	rows, err := s.db.Query(
		`SELECT name FROM release_channels WHERE repo_id=? AND tag=? ORDER BY name`, repoID, tag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

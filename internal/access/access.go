// Package access stores each repository's access rules.
//
// The rules live in the instance database beside the roster, not in the repository.
// They are configuration: only the instance writes them, only the instance reads them,
// and they are keyed by account id — so a copy in a clone means nothing without the
// roster that gives those ids names. Keeping them in git bought a commit, a
// compare-and-swap retry and a rev-parse per read to store a handful of rows, and that
// is the same argument that moved the roster out of data/system.git.
//
// What the repository used to carry is imported once (repo.Store.ImportACLs), so an
// instance that has refs/vole/acl keeps its rules when it upgrades.
package access

import (
	"database/sql"
	"fmt"
	"os"
	"time"

	"github.com/rodent-software/vole/internal/acl"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
	// AuditPath receives one line per change. Empty means no audit sink, which is only
	// acceptable for tests: an access change is the one administrative act that must
	// leave a trace, since the old copy was a commit message.
	AuditPath string
}

// Open opens (and creates) the access table in the instance database. It is the same
// file as the roster: access rules are keyed by account id, so the two have to be
// backed up and restored together or the ids stop resolving.
func Open(path string) (*Store, error) {
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS repo_acl (
  repo_id    TEXT PRIMARY KEY,
  acl        TEXT NOT NULL,
  updated    INTEGER NOT NULL,
  updated_by TEXT NOT NULL DEFAULT ''
);`); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Get returns a repository's rules, or nil when it has none — which callers must treat
// as deny-everything, the same as a repository that never had an ACL.
func (s *Store) Get(repoID string) (*acl.ACL, error) {
	var raw string
	err := s.db.QueryRow(`SELECT acl FROM repo_acl WHERE repo_id = ?`, repoID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a, err := acl.Parse([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("access: %s: %w", repoID, err)
	}
	return a, nil
}

// Set replaces a repository's rules. The row keeps who changed them and when, because
// the git copy used to keep that in the commit and losing it would make an access
// change the one thing nobody can look up afterwards.
func (s *Store) Set(repoID string, a *acl.ACL, actor string, now time.Time) error {
	raw, err := a.Bytes()
	if err != nil {
		return err
	}
	if _, err := s.db.Exec(`INSERT INTO repo_acl (repo_id, acl, updated, updated_by) VALUES (?,?,?,?)
		ON CONFLICT(repo_id) DO UPDATE SET acl = excluded.acl,
		  updated = excluded.updated, updated_by = excluded.updated_by`,
		repoID, string(raw), now.UTC().Unix(), actor); err != nil {
		return err
	}
	s.audit(fmt.Sprintf("acl %s updated by %s", repoID, actorOr(actor)))
	return nil
}

// Delete forgets a repository's rules, which is what deleting the repository does.
func (s *Store) Delete(repoID string) error {
	var actor string
	_ = s.db.QueryRow(`SELECT updated_by FROM repo_acl WHERE repo_id = ?`, repoID).Scan(&actor)
	if _, err := s.db.Exec(`DELETE FROM repo_acl WHERE repo_id = ?`, repoID); err != nil {
		return err
	}
	s.audit(fmt.Sprintf("acl %s deleted with the repository (last changed by %s)", repoID, actorOr(actor)))
	return nil
}

// audit is best-effort: failing to write the log must not change policy.
func (s *Store) audit(line string) {
	if s.AuditPath == "" {
		return
	}
	f, err := os.OpenFile(s.AuditPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s\t%s\n", time.Now().UTC().Format(time.RFC3339), line)
}

func actorOr(actor string) string {
	if actor == "" {
		return "unknown"
	}
	return actor
}

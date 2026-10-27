// Package access stores each repository's access rules.
//
// The rules live in the instance database beside the roster, not in the repository.
// They are configuration: only the instance writes them, only the instance reads them,
// and they are keyed by account name — so a copy in a clone means nothing without the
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
	"time"

	_ "modernc.org/sqlite"

	"github.com/rodent-software/vole/internal/audit"
)

type Store struct {
	db *sql.DB
	// AuditPath receives one line per change. It is required in practice: an
	// access change is the one administrative act that must leave a trace, so a
	// change that cannot be recorded is refused rather than applied silently.
	AuditPath string
	// InstanceRole, when set, resolves an account's instance-wide role. The
	// roster owns it; the store attaches it to every ACL it returns so RoleFor
	// can apply the global grant without every caller having to pass it in.
	InstanceRole func(string) Role
}

// Open opens (and creates) the access table in the instance database. It is the same
// file as the roster: access rules are keyed by account name, so the two have to be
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
func (s *Store) Get(repoID string) (*ACL, error) {
	var raw string
	err := s.db.QueryRow(`SELECT acl FROM repo_acl WHERE repo_id = ?`, repoID).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a, err := Parse([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("access: %s: %w", repoID, err)
	}
	return s.Attach(a), nil
}

// Attach wires the roster's instance-role lookup into an ACL. It is exported for
// the one path that has to build an empty rule set itself: a repository with no
// row still needs the instance-wide rules to apply.
func (s *Store) Attach(a *ACL) *ACL {
	if a != nil && s != nil {
		a.instanceRole = s.InstanceRole
	}
	return a
}

// Set replaces a repository's rules. The row keeps who changed them and when, because
// the git copy used to keep that in the commit and losing it would make an access
// change the one thing nobody can look up afterwards.
func (s *Store) Set(repoID string, a *ACL, actor string, now time.Time) error {
	raw, err := a.Bytes()
	if err != nil {
		return err
	}
	// Recorded before the write, so a rule set that cannot be audited is not
	// applied. A failed insert leaves an extra line, which is the safe direction.
	if err := s.audit(audit.Record{Action: "acl.update", Actor: actor, Subject: repoID}); err != nil {
		return err
	}
	if _, err := s.db.Exec(`INSERT INTO repo_acl (repo_id, acl, updated, updated_by) VALUES (?,?,?,?)
		ON CONFLICT(repo_id) DO UPDATE SET acl = excluded.acl,
		  updated = excluded.updated, updated_by = excluded.updated_by`,
		repoID, string(raw), now.UTC().Unix(), actor); err != nil {
		return err
	}
	return nil
}

// RecordDelete writes the audit line for a repository deletion and reports
// whether it was written. Deleting a repository is a two-step operation on
// purpose: the line is recorded, the content is removed, and only then are the
// rules forgotten. A deletion that cannot be recorded therefore never starts,
// and a removal that fails leaves the rules in place rather than a repository
// nobody can administer.
func (s *Store) RecordDelete(repoID, actor string) error {
	var lastChangedBy string
	_ = s.db.QueryRow(`SELECT updated_by FROM repo_acl WHERE repo_id = ?`, repoID).Scan(&lastChangedBy)
	detail := "repository deleted"
	if lastChangedBy != "" {
		detail += "; last changed by " + lastChangedBy
	}
	return s.audit(audit.Record{Action: "acl.delete", Actor: actor, Subject: repoID, Detail: detail})
}

// Delete forgets a repository's rules, which is what deleting the repository
// does. RecordDelete has already recorded the change.
func (s *Store) Delete(repoID string) error {
	_, err := s.db.Exec(`DELETE FROM repo_acl WHERE repo_id = ?`, repoID)
	return err
}

// audit appends one access change. The error is returned to the caller: a rule set
// that cannot be audited is not changed.
func (s *Store) audit(r audit.Record) error {
	return audit.Append(s.AuditPath, r)
}

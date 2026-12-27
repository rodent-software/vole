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
	"errors"
	"fmt"
	"time"

	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/sqlstore"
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
	// Active, when set, answers whether an account is still active. The store
	// attaches it to every ACL so an entry does not
	// outlive retirement: the row stays after the account is retired, and a
	// permission nobody revoked is worse than one that is merely forgotten.
	Active func(string) bool
	// Bot, when set, answers whether an account is an automation identity. It is
	// attached beside Active so path rules that require human approval cannot be
	// satisfied by a bot account holding a maintainer role.
	Bot func(string) bool
}

// ErrConflict means the rules changed between the read and the write. It is not an
// error to retry blindly: the caller's rule set is stale, and reapplying it would
// undo whatever the other writer did. Anything that owns one field should use
// Update, which reads again; anything replacing the whole document should ask the
// person to reload.
var ErrConflict = errors.New("access: the rules changed since they were read; reload and try again")

// Open opens (and creates) the access table in the instance database. It is the same
// file as the roster: access rules are keyed by account name, so the two have to be
// backed up and restored together or the ids stop resolving.
func Open(path string) (*Store, error) {
	db, err := sqlstore.Open(path, sqlstore.Options{MaxConns: 2})
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS repo_acl (
  repo_id    TEXT PRIMARY KEY,
  acl        TEXT NOT NULL,
  updated    INTEGER NOT NULL,
  updated_by TEXT NOT NULL DEFAULT '',
  revision   INTEGER NOT NULL DEFAULT 0
);`); err != nil {
		db.Close()
		return nil, err
	}
	// Instances created before optimistic concurrency have the table without the
	// column. Adding it is what makes their next write a compare-and-swap instead
	// of a blind replace, so it is migration rather than a schema anyone chooses.
	if err := addRevisionColumn(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// OpenReader opens the rules for a caller that only reads. The push hook asks
// whether an account may write a path; it never changes the rules, and a push
// must not be the reason a schema is written.
func OpenReader(path string) (*Store, error) {
	d, err := sqlstore.Open(path, sqlstore.Options{MaxConns: 2, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return &Store{db: d}, nil
}

// addRevisionColumn adds repo_acl.revision to a table that predates it. SQLite has
// no ADD COLUMN IF NOT EXISTS, so the column list is read first.
func addRevisionColumn(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(repo_acl)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid        int
			name, typ  string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultVal, &pk); err != nil {
			return err
		}
		if name == "revision" {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	_, err = db.Exec(`ALTER TABLE repo_acl ADD COLUMN revision INTEGER NOT NULL DEFAULT 0`)
	return err
}
func (s *Store) Close() error { return s.db.Close() }

// Get returns a repository's rules, or nil when it has none — which callers must treat
// as deny-everything, the same as a repository that never had an ACL.
func (s *Store) Get(repoID string) (*ACL, error) {
	var (
		raw string
		rev int64
	)
	err := s.db.QueryRow(`SELECT acl, revision FROM repo_acl WHERE repo_id = ?`, repoID).Scan(&raw, &rev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a, err := Parse([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("access: %s: %w", repoID, err)
	}
	a.revision = rev
	return s.Attach(a), nil
}

// Attach wires the roster's instance-role lookup into an ACL. It is exported for
// the one path that has to build an empty rule set itself: a repository with no
// row still needs the instance-wide rules to apply.
func (s *Store) Attach(a *ACL) *ACL {
	if a != nil && s != nil {
		a.instanceRole = s.InstanceRole
		a.active = s.Active
		a.isBot = s.Bot
	}
	return a
}

// Set replaces a repository's rules. The row keeps who changed them and when, because
// the git copy used to keep that in the commit and losing it would make an access
// change the one thing nobody can look up afterwards.
//
// A rule set read through Get carries the revision it was read at, and the write is
// refused with ErrConflict if the row has moved since: otherwise two people editing
// one page would silently overwrite each other, and a repository admin's stale save
// could restore a role an instance admin had just revoked. A rule set built from
// scratch (revision zero) is a create: it inserts, and refuses if a row appeared
// in the meantime rather than replacing it.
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
	if a.revision == 0 {
		res, err := s.db.Exec(`INSERT INTO repo_acl (repo_id, acl, updated, updated_by, revision)
			VALUES (?,?,?,?,1) ON CONFLICT(repo_id) DO NOTHING`,
			repoID, string(raw), now.UTC().Unix(), actor)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrConflict
		}
		a.revision = 1
		return nil
	}
	res, err := s.db.Exec(`UPDATE repo_acl SET acl = ?, updated = ?, updated_by = ?, revision = revision + 1
		WHERE repo_id = ? AND revision = ?`,
		string(raw), now.UTC().Unix(), actor, repoID, a.revision)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrConflict
	}
	a.revision++
	return nil
}

// Update applies one change to a repository's current rules and returns the result. It
// reads the row, applies fn, and writes it back under the compare-and-swap; a write
// that lost a race is retried against the row as it now is, so a change that owns one
// field cannot undo another writer's change to a different field.
//
// fn must therefore be a decision about the rule set it is handed, not a replay of one
// it read earlier: "make this account a maintainer", not "write back this map".
func (s *Store) Update(repoID, actor string, fn func(*ACL) error) (*ACL, error) {
	const attempts = 8
	var last error
	for i := 0; i < attempts; i++ {
		cur, err := s.Get(repoID)
		if err != nil {
			return nil, err
		}
		if cur == nil {
			cur = s.Attach(Empty(""))
		}
		if err := fn(cur); err != nil {
			return nil, err
		}
		if err := s.Set(repoID, cur, actor, time.Now().UTC()); err != nil {
			if errors.Is(err, ErrConflict) {
				last = err
				continue
			}
			return nil, err
		}
		return cur, nil
	}
	if last == nil {
		last = ErrConflict
	}
	return nil, last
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

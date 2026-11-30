// The lock table stores the advisory file locks of the Git LFS locking API.
//
// A lock is a claim on one path, held by one account, until its holder releases it.
// It exists because git can merge text and cannot merge binaries: two people pushing
// changes to the same design file or asset leaves one version and discards the other,
// and "discarded" is not a conflict anybody can resolve. So before editing such a file
// a person takes the lock, and a push that touches a path somebody else holds is
// refused rather than silently applied.
//
// Three things follow from that, and they shape this package:
//
//   - Locks are instance state, not repository content. They are not derived from
//     anything and must not be, so they live beside the roster and the access rules in
//     data/instance.db: the file that holds what git cannot rebuild. A lock resurrected
//     from history would be wrong — the whole point is that it is released.
//   - A lock names an account, never a name. The lock survives a rename, and the
//     account name is what a push is checked against, the same as an ACL entry.
//   - Locks are advisory. They do not stop anybody editing; they stop a *push*. An
//     admin may override one, and that override is audited, for the same reason a
//     force-push is: the alternative to an audited override is an unrepairable
//     repository once the lock holder leaves.
package lfs

import (
	"database/sql"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"rodent.software/vole/core/id"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/sqlstore"
)

// MaxLockPathBytes bounds a lock path. A path is a repository path, not a document.
const MaxLockPathBytes = 1024

// Limits on List. A forge has tens of locks, not millions, but a client may ask.
const (
	LockDefaultLimit = 100
	LockMaxLimit     = 1000
)

var (
	// ErrLockNotFound is a lock that does not exist (or was released first).
	ErrLockNotFound = errors.New("locks: no such lock")
	// ErrLockNotOwner is a release by somebody the lock is not held by, without force.
	ErrLockNotOwner = errors.New("locks: the lock belongs to another account")
	// ErrLockConflict is Create's "somebody already holds this path". The existing lock is
	// returned with it, because the client shows the holder's name.
	ErrLockConflict = errors.New("locks: path is already locked")
)

// Lock is one held path.
type Lock struct {
	ID     string
	RepoID string
	// Path is slash-separated and relative to the repository root, cleaned.
	Path string
	// Ref is the ref the lock was taken on, when the client said (git-lfs sends the
	// current branch). It is recorded for display and for verify; single-branch
	// locking is the only model the API version here defines, so it does not partition
	// the lock: one path is held by one account at a time.
	Ref string
	// Owner is an account name.
	Owner    string
	LockedAt time.Time
}

// LockStore holds the locks in the instance database.
type LockStore struct {
	db *sql.DB
	// AuditPath receives one line when a lock is released by somebody other than its
	// holder. A forced release that cannot be recorded is refused.
	AuditPath string
}

// Open opens (and creates) the lock table in the instance database. It is the same
// file as the roster and the access rules: all three are keyed by account name, so they
// have to be backed up and restored together or the ids stop resolving.
func OpenLocks(dbPath string) (*LockStore, error) {
	db, err := sqlstore.Open(dbPath, sqlstore.Options{MaxConns: 2})
	if err != nil {
		return nil, err
	}
	// The unique index is the confirmation the API describes: a path is held
	// exclusively, so two simultaneous claims cannot both win.
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS lfs_locks (
  id        TEXT PRIMARY KEY,
  repo_id   TEXT NOT NULL,
  path      TEXT NOT NULL,
  ref       TEXT NOT NULL DEFAULT '',
  owner     TEXT NOT NULL,
  locked_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS lfs_locks_path ON lfs_locks(repo_id, path);
CREATE INDEX IF NOT EXISTS lfs_locks_owner ON lfs_locks(repo_id, owner);`); err != nil {
		db.Close()
		return nil, err
	}
	return &LockStore{db: db}, nil
}

func (s *LockStore) Close() error { return s.db.Close() }

// OpenLocksReader opens the lock table for a caller that only reads. The push
// hook verifies a write against the locks; it must not write to the database it
// is checked against.
func OpenLocksReader(dbPath string) (*LockStore, error) {
	d, err := sqlstore.Open(dbPath, sqlstore.Options{MaxConns: 2, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	return &LockStore{db: d}, nil
}

// NormalizeLockPath is how a path is stored, and the only form the rest of the package
// accepts. The client sends whatever the person typed at `git lfs lock`, so `./art.psd`
// and `art.psd` have to become one lock rather than two, and a path that climbs out of
// the tree is refused instead of being stored as something that looks like a lock and
// guards nothing.
func NormalizeLockPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	switch {
	case p == "":
		return "", fmt.Errorf("locks: a lock needs a path")
	case len(p) > MaxLockPathBytes:
		return "", fmt.Errorf("locks: path is %d bytes, limit %d", len(p), MaxLockPathBytes)
	case strings.ContainsAny(p, "\\\x00\n\r"):
		// Git paths are slash-separated; a backslash is a filename byte, not a
		// separator, and accepting it as one would let two spellings share a lock.
		return "", fmt.Errorf("locks: %q contains a character a repository path cannot", p)
	case strings.HasPrefix(p, "/"):
		return "", fmt.Errorf("locks: %q must be relative to the repository root", p)
	}
	clean := path.Clean(p)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("locks: %q climbs out of the repository", p)
	}
	return clean, nil
}

// Create takes a lock on p for owner. When somebody else already holds it, Create
// returns the existing lock and ErrLockConflict — the client shows the holder's name, so
// the answer has to carry it.
func (s *LockStore) Create(repoID, p, ref, owner string, now time.Time) (Lock, error) {
	clean, err := NormalizeLockPath(p)
	if err != nil {
		return Lock{}, err
	}
	if strings.TrimSpace(owner) == "" {
		return Lock{}, errors.New("locks: a lock needs an owner")
	}
	lockID, err := id.New(now)
	if err != nil {
		return Lock{}, err
	}
	l := Lock{
		ID: lockID, RepoID: repoID, Path: clean, Ref: strings.TrimSpace(ref),
		Owner: owner, LockedAt: now.UTC(),
	}
	if _, err := s.db.Exec(`INSERT INTO lfs_locks(id, repo_id, path, ref, owner, locked_at)
		VALUES (?,?,?,?,?,?)`,
		l.ID, l.RepoID, l.Path, l.Ref, l.Owner, l.LockedAt.Unix()); err != nil {
		// The unique index decides a race between two claims. Re-reading rather than
		// matching on the error string keeps this correct whatever the driver says.
		if existing, gerr := s.byPath(repoID, clean); gerr == nil && existing != nil {
			return *existing, ErrLockConflict
		}
		return Lock{}, err
	}
	return l, nil
}

// Get returns one lock by id.
func (s *LockStore) Get(repoID, lockID string) (*Lock, error) {
	return s.scanOne(`SELECT id, repo_id, path, ref, owner, locked_at
		FROM lfs_locks WHERE repo_id = ? AND id = ?`, repoID, lockID)
}

func (s *LockStore) byPath(repoID, p string) (*Lock, error) {
	return s.scanOne(`SELECT id, repo_id, path, ref, owner, locked_at
		FROM lfs_locks WHERE repo_id = ? AND path = ?`, repoID, p)
}

type lockScannable interface{ Scan(...any) error }

func (s *LockStore) scanOne(q string, args ...any) (*Lock, error) {
	l, err := scanLock(s.db.QueryRow(q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

func scanLock(row lockScannable) (Lock, error) {
	var l Lock
	var at int64
	if err := row.Scan(&l.ID, &l.RepoID, &l.Path, &l.Ref, &l.Owner, &at); err != nil {
		return Lock{}, err
	}
	l.LockedAt = time.Unix(at, 0).UTC()
	return l, nil
}

// Filter is the query the list endpoint accepts. Empty fields do not filter, which is
// what the API means by an empty query value.
type LockFilter struct {
	Path    string
	ID      string
	Refspec string
	// Cursor is the last id of the previous page. Ids are ULIDs, so they sort by
	// creation: a cursor is just "after this one", with no offset to drift.
	Cursor string
	Limit  int
}

// List returns the locks matching f, and the cursor for the next page (empty when this
// is the last one).
func (s *LockStore) List(repoID string, f LockFilter) ([]Lock, string, error) {
	limit := f.Limit
	switch {
	case limit <= 0:
		limit = LockDefaultLimit
	case limit > LockMaxLimit:
		limit = LockMaxLimit
	}
	var (
		where []string
		args  []any
	)
	where = append(where, "repo_id = ?")
	args = append(args, repoID)
	if f.Path != "" {
		clean, err := NormalizeLockPath(f.Path)
		if err != nil {
			return nil, "", err
		}
		where = append(where, "path = ?")
		args = append(args, clean)
	}
	if f.ID != "" {
		where = append(where, "id = ?")
		args = append(args, f.ID)
	}
	if f.Refspec != "" {
		// A lock taken without a ref is not bound to one, so it matches any ref.
		where = append(where, "(ref = ? OR ref = '')")
		args = append(args, f.Refspec)
	}
	if f.Cursor != "" {
		where = append(where, "id > ?")
		args = append(args, f.Cursor)
	}
	// One extra row tells us whether there is another page without a second query.
	args = append(args, limit+1)
	rows, err := s.db.Query(`SELECT id, repo_id, path, ref, owner, locked_at FROM lfs_locks
		WHERE `+strings.Join(where, " AND ")+` ORDER BY id LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	out := make([]Lock, 0, limit)
	for rows.Next() {
		l, err := scanLock(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[len(out)-1].ID
	}
	return out, next, nil
}

// Verify answers the question a push asks: which locks does this account hold, and
// which belong to somebody else.
func (s *LockStore) Verify(repoID, owner, refspec string) (ours, theirs []Lock, err error) {
	locks, _, err := s.List(repoID, LockFilter{Refspec: refspec, Limit: LockMaxLimit})
	if err != nil {
		return nil, nil, err
	}
	for _, l := range locks {
		if l.Owner == owner {
			ours = append(ours, l)
			continue
		}
		theirs = append(theirs, l)
	}
	return ours, theirs, nil
}

// Unlock releases a lock. actor is the account asking; force is whether the caller has
// already decided that account may override ownership (an admin). The decision is the
// caller's because it is an ACL question, and this package does not read ACLs.
func (s *LockStore) Unlock(repoID, lockID, actor string, force bool, now time.Time) (Lock, error) {
	l, err := s.Get(repoID, lockID)
	if err != nil {
		return Lock{}, err
	}
	if l == nil {
		return Lock{}, ErrLockNotFound
	}
	overridden := false
	if l.Owner != actor {
		if !force {
			return Lock{}, ErrLockNotOwner
		}
		overridden = true
	}
	if overridden {
		if err := s.audit(audit.Record{
			Action:  "lock.override",
			Actor:   actor,
			Subject: repoID,
			Detail:  fmt.Sprintf("unlocked %s, held by %s", l.Path, l.Owner),
		}); err != nil {
			return Lock{}, err
		}
	}
	res, err := s.db.Exec(`DELETE FROM lfs_locks WHERE repo_id = ? AND id = ?`, repoID, lockID)
	if err != nil {
		return Lock{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Lock{}, ErrLockNotFound
	}
	return *l, nil
}

// Release removes a lock by path for its holder. It is not part of the LFS API; it
// exists so a repository's locks can be cleared when the repository is deleted.
func (s *LockStore) Release(repoID, p, owner string) error {
	clean, err := NormalizeLockPath(p)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM lfs_locks WHERE repo_id = ? AND path = ? AND owner = ?`,
		repoID, clean, owner)
	return err
}

// ForgetRepo drops every lock a deleted repository left behind. A lock on a repository
// that no longer exists can never be released through the API, so nothing else would.
func (s *LockStore) ForgetRepo(repoID string) (int, error) {
	res, err := s.db.Exec(`DELETE FROM lfs_locks WHERE repo_id = ?`, repoID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// Paths is the map a push is checked against: every locked path in the repository, by
// path. It is one query rather than one per changed file, because a push can touch
// thousands of paths and the lock table is tiny.
func (s *LockStore) Paths(repoID string) (map[string]Lock, error) {
	rows, err := s.db.Query(`SELECT id, repo_id, path, ref, owner, locked_at
		FROM lfs_locks WHERE repo_id = ?`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Lock{}
	for rows.Next() {
		l, err := scanLock(rows)
		if err != nil {
			return nil, err
		}
		out[l.Path] = l
	}
	return out, rows.Err()
}

// OnRef is what a client is shown next to a lock, and it is deliberately allowed to
// fail: a lock whose ref is a branch that was deleted is still a lock.
func (l Lock) OwnerName(name string) string {
	if strings.TrimSpace(name) == "" {
		return l.Owner
	}
	return name
}

// audit records a forced unlock. It is written before the lock is removed: an
// override nobody can trace is exactly the case the log exists for, so a failure
// is returned and the override is refused.
func (s *LockStore) audit(r audit.Record) error {
	return audit.Append(s.AuditPath, r)
}

// Package identity stores the user roster in SQLite.
//
// It is the one authoritative database next to the derived index (index.db). The
// CI queue and the sealed secret store live in the same file, so a backup of the
// instance is one database plus the key. A roster is small and written by a handful
// of operator commands, so the whole thing is a handful of rows:
//
//	users            one row per account: fixed name, status, instance role, created
//	user_keys        one row per authorized SSH key, unique by fingerprint
//	user_credentials one row per passkey: the browser credential's public half
//	user_invites     one-time enrollment tokens, stored only as hashes
//	sessions         browser sessions, stored only as token hashes
//
// An account is identified by its registered name, which is fixed the moment it
// is created. The name is what contributor branches and metadata authors are
// written in, so it can never move: a rename would strand every ref under the old
// folder. It is also what ACL entries, approvals, locks and CI records are keyed
// by. Because the users row is kept after retirement, the UNIQUE constraint on the
// name stops a retired name being handed to a second account — which is what stops
// a new user from inheriting an old one's access and approvals.
//
// The credentials anchor the account. An SSH key is resolved at the SSH
// handshake; a passkey is resolved in the browser login ceremony. Both yield the
// same account name, and every authorization decision downstream uses that name
// rather than a second internal identifier.
//
// Nothing stored here is a usable secret: public keys and public credential
// halves, plus hashes of session and invite tokens. The database file can still
// be copied as a backup, but it carries authentication state, so restoring an
// old copy should be followed by `vole admin account revoke-sessions`. Copy it with
// Backup rather than cp: the database runs in WAL mode, so the newest committed
// rows may still be in the -wal file.
package identity

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/secure"
	"rodent.software/vole/internal/sqlstore"
)

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

// ValidateName reports whether s may be an account name. Names are also branch
// path components (refs/heads/contrib/<name>/...), which is why they are limited
// to the characters git accepts in a ref component.
func ValidateName(s string) error {
	if !nameRE.MatchString(s) {
		return fmt.Errorf("name %q is not valid: 2-32 characters, lowercase letters, digits, - and _", s)
	}
	return nil
}

type Key struct {
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	Line        string `json:"line"`
	// Comment is the key's editable label. The authorized_keys line keeps its
	// original inline comment, while this is the display name the account owner
	// can change later.
	Comment string `json:"comment,omitempty"`
	// Created and LastUsed are zero for keys imported from an older roster that
	// did not record them. LastUsed is updated after a successful SSH handshake.
	Created  time.Time `json:"created,omitempty"`
	LastUsed time.Time `json:"last_used,omitempty"`
}

// Kinds of account. A bot is an automation identity: it holds repository roles and
// keys like a person, but it has no browser sign-in and cannot be an instance admin,
// because nothing it does needs either. The kind is fixed at creation for the same
// reason the name is — branches, audit lines and access rules already refer to the
// account — and there is no command that changes one.
const (
	KindPerson = "person"
	KindBot    = "bot"
)

// ValidKind reports whether a value is an account kind.
func ValidKind(kind string) error {
	switch kind {
	case KindPerson, KindBot:
		return nil
	}
	return fmt.Errorf("%q is not an account kind; use %q or %q", kind, KindPerson, KindBot)
}

// MaxBio is the longest profile bio an account may store, counted in characters
// rather than bytes so non-ASCII prose is not penalised.
const MaxBio = 2000

// MaxKeyLabel bounds the editable label shown beside an SSH key. It matches the
// passkey label cap because both live in the same credentials table.
const MaxKeyLabel = 128

// ValidateKeyLabel trims an SSH key label and checks its byte length. An empty
// label is allowed and means the key has no display name yet.
func ValidateKeyLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if len(label) > MaxKeyLabel {
		return "", fmt.Errorf("identity: SSH key label is %d bytes, limit %d", len(label), MaxKeyLabel)
	}
	return label, nil
}

// ValidateBio trims a bio and checks its length. The trimmed value is returned
// so a bio that is only whitespace is stored as an empty profile.
func ValidateBio(bio string) (string, error) {
	bio = strings.TrimSpace(bio)
	if n := utf8.RuneCountInString(bio); n > MaxBio {
		return "", fmt.Errorf("identity: bio is %d characters, limit %d", n, MaxBio)
	}
	return bio, nil
}

type Account struct {
	Name string // fixed at creation; contributor branches are named after it
	// Kind is KindPerson or KindBot, fixed at creation. An account read from a
	// roster that predates the column is a person.
	Kind   string
	Status string // active | retired
	Keys   []Key
	// Bio is the public profile text the account wrote for itself, rendered as
	// Markdown on its profile. It is not identity and not a credential.
	Bio string
	// Role is the account's instance-wide role. It applies to public
	// repositories; Admin applies to every repository, private ones included.
	// Admin is kept as a derived convenience for callers that only ask whether
	// the account may use the instance-admin surfaces.
	Role    access.Role
	Admin   bool
	Created time.Time
}

func (a *Account) Active() bool { return a.Status == "active" }

// Bot reports whether this account is an automation identity. A zero Kind is a
// person: every roster before the column existed held people.
func (a *Account) Bot() bool { return a.Kind == KindBot }

// Snapshot is an immutable view of the roster, swapped atomically so the SSH
// auth callback stays a map lookup.
type Snapshot struct {
	// ByKey maps a key fingerprint to an active account name. Retired accounts
	// are absent, so revoking is immediate.
	ByKey map[string]string
	// ByName maps a name to its account, including retired accounts: a name is
	// fixed at creation and remains attached to the account that took it.
	ByName map[string]*Account

	Count int // active accounts
}

func (s *Snapshot) Lookup(fingerprint string) (string, bool) {
	if s == nil {
		return "", false
	}
	name, ok := s.ByKey[fingerprint]
	return name, ok
}

type Store struct {
	// AuditPath receives one line per roster change. A change that cannot be
	// recorded is refused, because this file is the only history of the roster.
	AuditPath string
	db        *sql.DB
	path      string
	snap      atomic.Pointer[Snapshot]
}

const schema = `
CREATE TABLE IF NOT EXISTS users (
  name          TEXT PRIMARY KEY,
  kind          TEXT NOT NULL DEFAULT 'person' CHECK (kind IN ('person','bot')),
  status        TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','retired')),
  created       INTEGER NOT NULL,
  instance_role TEXT NOT NULL DEFAULT 'none',
  bio           TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS user_keys (
  fingerprint TEXT PRIMARY KEY,
  user_name   TEXT NOT NULL REFERENCES users(name) ON DELETE CASCADE,
  type        TEXT NOT NULL,
  line        TEXT NOT NULL,
  comment     TEXT NOT NULL DEFAULT '',
  created     INTEGER NOT NULL DEFAULT 0,
  last_used   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS user_keys_owner ON user_keys(user_name);
CREATE TABLE IF NOT EXISTS user_credentials (
  credential_id    TEXT PRIMARY KEY,
  user_name        TEXT NOT NULL REFERENCES users(name) ON DELETE CASCADE,
  public_key       BLOB NOT NULL,
  attestation_type TEXT NOT NULL DEFAULT '',
  transports       TEXT NOT NULL DEFAULT '[]',
  flags            INTEGER NOT NULL DEFAULT 0,
  aaguid           BLOB,
  sign_count       INTEGER NOT NULL DEFAULT 0,
  clone_warning    INTEGER NOT NULL DEFAULT 0,
  attachment       TEXT NOT NULL DEFAULT '',
  label            TEXT NOT NULL DEFAULT '',
  created          INTEGER NOT NULL,
  last_used        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS user_credentials_owner ON user_credentials(user_name);
CREATE TABLE IF NOT EXISTS user_invites (
  token_hash TEXT PRIMARY KEY,
  user_name  TEXT NOT NULL REFERENCES users(name) ON DELETE CASCADE,
  created    INTEGER NOT NULL,
  expires    INTEGER NOT NULL,
  used_at    INTEGER,
  created_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS user_invites_owner ON user_invites(user_name);
CREATE TABLE IF NOT EXISTS sessions (
  token_hash    TEXT PRIMARY KEY,
  user_name     TEXT NOT NULL REFERENCES users(name) ON DELETE CASCADE,
  credential_id TEXT REFERENCES user_credentials(credential_id) ON DELETE CASCADE,
  created       INTEGER NOT NULL,
  last_seen     INTEGER NOT NULL,
  expires       INTEGER NOT NULL,
  user_agent    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS sessions_user ON sessions(user_name);
CREATE INDEX IF NOT EXISTS sessions_expiry ON sessions(expires);
`

// openDB opens the roster with the instance's write policy. Foreign keys are on
// because the roster's schema declares them: a session or a key must not outlive
// the account it belongs to.
func openDB(path string) (*sql.DB, error) {
	return sqlstore.Open(path, sqlstore.Options{MaxConns: 4, ForeignKeys: true})
}

// openDBReader opens the roster for a caller that only reads: sshd runs the key
// lookup before it knows who is connecting, and applying a schema there would be
// a write on a path that must only read.
func openDBReader(path string) (*sql.DB, error) {
	return sqlstore.Open(path, sqlstore.Options{MaxConns: 4, ReadOnly: true, ForeignKeys: true})
}

// Init creates the roster database if it is missing. Running it on an existing
// roster only re-applies the schema, which is how an upgrade adds a table.
func Init(path string) error {
	// The roster's directory is created the way the roster itself is created:
	// reachable by the service account and nobody else.
	if err := secure.Mkdir(filepath.Dir(path)); err != nil {
		return err
	}
	db, err := openDB(path)
	if err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	defer db.Close()
	if err := migrate(db); err != nil {
		return fmt.Errorf("identity: migrate roster: %w", err)
	}
	if err := migrateInstanceRoles(db); err != nil {
		return fmt.Errorf("identity: migrate instance roles: %w", err)
	}
	if err := migrateAccountKind(db); err != nil {
		return fmt.Errorf("identity: migrate account kind: %w", err)
	}
	if err := migrateBio(db); err != nil {
		return fmt.Errorf("identity: migrate bio: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("identity: create roster: %w", err)
	}
	return nil
}

// migrate upgrades a roster written by an older build in place. It is idempotent
// and runs on every open, so an operator who restores an old backup does not
// have to remember which version produced it.
//
// Rosters used to key accounts by an internal id and carry a display label.
// Both are gone: the registered name is the identity. A roster with the old
// shape is rebuilt around the name, copying every row through the account it
// belonged to, so no key, passkey, invite, session or admin grant is lost.
func migrate(db *sql.DB) error {
	hasUsers, err := tableExists(db, "users")
	if err != nil {
		return err
	}
	if !hasUsers {
		return nil
	}
	hasID, err := columnExists(db, "users", "id")
	if err != nil {
		return err
	}
	if !hasID {
		// A name-keyed roster is current. The alias table from an even older
		// build is redundant: the users row itself reserves the name.
		_, err := db.Exec(`DROP TABLE IF EXISTS user_names`)
		return err
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Build the replacement tables first, then copy through the old id so a
	// reference becomes the name it resolved to.
	for _, name := range []string{"users_new", "user_keys_new", "instance_admins_new",
		"user_credentials_new", "user_invites_new", "sessions_new"} {
		if _, err := tx.Exec(`DROP TABLE IF EXISTS ` + name); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`
CREATE TABLE users_new (
  name          TEXT PRIMARY KEY,
  status        TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','retired')),
  created       INTEGER NOT NULL,
  instance_role TEXT NOT NULL DEFAULT 'none'
);
CREATE TABLE user_keys_new (
  fingerprint TEXT PRIMARY KEY,
  user_name   TEXT NOT NULL REFERENCES users_new(name) ON DELETE CASCADE,
  type        TEXT NOT NULL,
  line        TEXT NOT NULL,
  comment     TEXT NOT NULL DEFAULT '',
  created     INTEGER NOT NULL DEFAULT 0,
  last_used   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE instance_admins_new (
  user_name TEXT PRIMARY KEY REFERENCES users_new(name) ON DELETE CASCADE
);
CREATE TABLE user_credentials_new (
  credential_id    TEXT PRIMARY KEY,
  user_name        TEXT NOT NULL REFERENCES users_new(name) ON DELETE CASCADE,
  public_key       BLOB NOT NULL,
  attestation_type TEXT NOT NULL DEFAULT '',
  transports       TEXT NOT NULL DEFAULT '[]',
  flags            INTEGER NOT NULL DEFAULT 0,
  aaguid           BLOB,
  sign_count       INTEGER NOT NULL DEFAULT 0,
  clone_warning    INTEGER NOT NULL DEFAULT 0,
  attachment       TEXT NOT NULL DEFAULT '',
  label            TEXT NOT NULL DEFAULT '',
  created          INTEGER NOT NULL,
  last_used        INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE user_invites_new (
  token_hash TEXT PRIMARY KEY,
  user_name  TEXT NOT NULL REFERENCES users_new(name) ON DELETE CASCADE,
  created    INTEGER NOT NULL,
  expires    INTEGER NOT NULL,
  used_at    INTEGER,
  created_by TEXT NOT NULL DEFAULT ''
);
CREATE TABLE sessions_new (
  token_hash    TEXT PRIMARY KEY,
  user_name     TEXT NOT NULL REFERENCES users_new(name) ON DELETE CASCADE,
  credential_id TEXT REFERENCES user_credentials_new(credential_id) ON DELETE CASCADE,
  created       INTEGER NOT NULL,
  last_seen     INTEGER NOT NULL,
  expires       INTEGER NOT NULL,
  user_agent    TEXT NOT NULL DEFAULT ''
);`); err != nil {
		return err
	}

	if _, err := tx.Exec(`INSERT INTO users_new(name, status, created) SELECT name, status, created FROM users`); err != nil {
		return err
	}
	if err := copyIfTable(tx, "user_keys", `INSERT INTO user_keys_new(fingerprint, user_name, type, line, comment)
SELECT k.fingerprint, u.name, k.type, k.line, k.comment FROM user_keys k JOIN users u ON u.id = k.user_id`); err != nil {
		return err
	}
	if err := copyIfTable(tx, "instance_admins", `INSERT INTO instance_admins_new(user_name)
SELECT u.name FROM instance_admins ia JOIN users u ON u.id = ia.user_id`); err != nil {
		return err
	}
	if err := copyIfTable(tx, "user_credentials", `INSERT INTO user_credentials_new(
credential_id, user_name, public_key, attestation_type, transports, flags, aaguid,
sign_count, clone_warning, attachment, label, created, last_used)
SELECT c.credential_id, u.name, c.public_key, c.attestation_type, c.transports, c.flags, c.aaguid,
c.sign_count, c.clone_warning, c.attachment, c.label, c.created, c.last_used
FROM user_credentials c JOIN users u ON u.id = c.user_id`); err != nil {
		return err
	}
	if err := copyIfTable(tx, "user_invites", `INSERT INTO user_invites_new(token_hash, user_name, created, expires, used_at, created_by)
SELECT i.token_hash, u.name, i.created, i.expires, i.used_at, i.created_by
FROM user_invites i JOIN users u ON u.id = i.user_id`); err != nil {
		return err
	}
	if err := copyIfTable(tx, "sessions", `INSERT INTO sessions_new(token_hash, user_name, credential_id, created, last_seen, expires, user_agent)
SELECT s.token_hash, u.name, s.credential_id, s.created, s.last_seen, s.expires, s.user_agent
FROM sessions s JOIN users u ON u.id = s.account_id`); err != nil {
		return err
	}

	// Access rules and file locks live in the same database and name accounts by
	// the old id. Rewrite them through the same mapping before the ids disappear.
	if err := migrateUserReferences(tx); err != nil {
		return err
	}

	// Drop the old tables children-first, then put the replacements in place.
	for _, name := range []string{"sessions", "user_invites", "user_credentials",
		"instance_admins", "user_keys", "user_names", "users"} {
		if _, err := tx.Exec(`DROP TABLE IF EXISTS ` + name); err != nil {
			return err
		}
	}
	for _, rename := range [][2]string{
		{"users_new", "users"},
		{"user_credentials_new", "user_credentials"},
		{"user_keys_new", "user_keys"},
		{"instance_admins_new", "instance_admins"},
		{"user_invites_new", "user_invites"},
		{"sessions_new", "sessions"},
	} {
		if _, err := tx.Exec(`ALTER TABLE ` + rename[0] + ` RENAME TO ` + rename[1]); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`
CREATE INDEX user_keys_owner ON user_keys(user_name);
CREATE INDEX user_credentials_owner ON user_credentials(user_name);
CREATE INDEX user_invites_owner ON user_invites(user_name);
CREATE INDEX sessions_user ON sessions(user_name);
CREATE INDEX sessions_expiry ON sessions(expires);`); err != nil {
		return err
	}
	return tx.Commit()
}

// migrateAccountKind adds the kind column to a roster that predates bots. Every
// existing account is a person, which is the default: a column that defaulted to
// anything else would turn every operator into an automation on upgrade.
func migrateAccountKind(db *sql.DB) error {
	hasUsers, err := tableExists(db, "users")
	if err != nil || !hasUsers {
		return err
	}
	hasKind, err := columnExists(db, "users", "kind")
	if err != nil {
		return err
	}
	if hasKind {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE users ADD COLUMN kind TEXT NOT NULL DEFAULT 'person'`)
	return err
}

// migrateBio adds the bio column to a roster that predates profile bios. Existing
// accounts start with an empty bio, not a fabricated introduction.
func migrateBio(db *sql.DB) error {
	hasUsers, err := tableExists(db, "users")
	if err != nil || !hasUsers {
		return err
	}
	hasBio, err := columnExists(db, "users", "bio")
	if err != nil {
		return err
	}
	if hasBio {
		return nil
	}
	_, err = db.Exec(`ALTER TABLE users ADD COLUMN bio TEXT NOT NULL DEFAULT ''`)
	return err
}

// migrateKeyUsage adds timestamps to SSH keys from a roster that predates them.
// Existing keys start at zero, which the account page shows as unknown/never
// rather than inventing a creation time.
func migrateKeyUsage(db *sql.DB) error {
	hasKeys, err := tableExists(db, "user_keys")
	if err != nil || !hasKeys {
		return err
	}
	for _, column := range []string{"created", "last_used"} {
		has, err := columnExists(db, "user_keys", column)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := db.Exec(`ALTER TABLE user_keys ADD COLUMN ` + column + ` INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	return nil
}

// migrateInstanceRoles turns the old instance_admins table into the instance_role
// column on users. An instance admin is now the Admin role in the same ladder as
// every other instance-wide grant, so there is one answer to "what may this
// account do here". The old rows are copied and then cleared: leaving them would
// re-grant admin on the next open after somebody revoked it.
func migrateInstanceRoles(db *sql.DB) error {
	hasUsers, err := tableExists(db, "users")
	if err != nil || !hasUsers {
		return err
	}
	hasRole, err := columnExists(db, "users", "instance_role")
	if err != nil {
		return err
	}
	if !hasRole {
		if _, err := db.Exec(`ALTER TABLE users ADD COLUMN instance_role TEXT NOT NULL DEFAULT 'none'`); err != nil {
			return err
		}
	}
	// contributor was the historical spelling of contribute. Normalise the
	// stored value so a raw look at the roster shows the same role the UI and
	// CLI do.
	if _, err := db.Exec(`UPDATE users SET instance_role='contribute' WHERE instance_role IN ('contributor','contrib')`); err != nil {
		return err
	}
	hasAdmins, err := tableExists(db, "instance_admins")
	if err != nil || !hasAdmins {
		return err
	}
	if _, err := db.Exec(`UPDATE users SET instance_role='admin'
WHERE instance_role='none' AND name IN (SELECT user_name FROM instance_admins)`); err != nil {
		return err
	}
	_, err = db.Exec(`DELETE FROM instance_admins`)
	return err
}

// migrateUserReferences rewrites the tables that store an account key as plain
// text rather than a foreign key. Only access rules and locks live that way; a
// missing table is normal on a database that never used those features.
func migrateUserReferences(tx *sql.Tx) error {
	tableExists := func(name string) (bool, error) {
		var n int
		err := tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
		return n > 0, err
	}
	hasACL, err := tableExists("repo_acl")
	if err != nil {
		return err
	}
	hasLocks, err := tableExists("lfs_locks")
	if err != nil {
		return err
	}
	if !hasACL && !hasLocks {
		return nil
	}
	if _, err := tx.Exec(`DROP TABLE IF EXISTS _user_id_map;
CREATE TABLE _user_id_map(old_id TEXT PRIMARY KEY, name TEXT NOT NULL);
INSERT INTO _user_id_map(old_id, name) SELECT id, name FROM users`); err != nil {
		return err
	}
	if hasACL {
		type aclRow struct {
			repoID string
			raw    string
		}
		rows, err := tx.Query(`SELECT repo_id, acl FROM repo_acl`)
		if err != nil {
			return err
		}
		var updates []aclRow
		for rows.Next() {
			var r aclRow
			if err := rows.Scan(&r.repoID, &r.raw); err != nil {
				rows.Close()
				return err
			}
			updates = append(updates, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, u := range updates {
			rewritten, err := rewriteACLNames(tx, u.raw)
			if err != nil {
				return err
			}
			if rewritten == u.raw {
				continue
			}
			if _, err := tx.Exec(`UPDATE repo_acl SET acl=? WHERE repo_id=?`, rewritten, u.repoID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE repo_acl SET updated_by=COALESCE(
(SELECT name FROM _user_id_map WHERE old_id=repo_acl.updated_by), updated_by)`); err != nil {
			return err
		}
	}
	if hasLocks {
		if _, err := tx.Exec(`UPDATE lfs_locks SET owner=COALESCE(
(SELECT name FROM _user_id_map WHERE old_id=lfs_locks.owner), owner)
WHERE owner IN (SELECT old_id FROM _user_id_map)`); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`DROP TABLE _user_id_map`)
	return err
}

// rewriteACLNames replaces account ids with names inside an access-rule document.
// The fields are handled generically so a rule set written by a newer build keeps
// every setting this one does not know about.
func rewriteACLNames(tx *sql.Tx, raw string) (string, error) {
	var doc map[string]any
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return "", fmt.Errorf("identity: read access rules during migration: %w", err)
	}
	lookup := func(id string) string {
		var name string
		// The mapping is in the transaction's table; a small query per key is
		// fine because an ACL has a handful of entries.
		if err := tx.QueryRow(`SELECT name FROM _user_id_map WHERE old_id=?`, id).Scan(&name); err == nil && name != "" {
			return name
		}
		return id
	}
	if entries, ok := doc["entries"].(map[string]any); ok {
		next := make(map[string]any, len(entries))
		for id, role := range entries {
			next[lookup(id)] = role
		}
		doc["entries"] = next
	}
	// The runner allowlist is retired, but a row written before the role
	// migration can still carry ids, so they are rewritten too. Parse folds the
	// names into the runner role on the next read.
	if runners, ok := doc["runners"].([]any); ok {
		for i, r := range runners {
			if id, ok := r.(string); ok {
				runners[i] = lookup(id)
			}
		}
		doc["runners"] = runners
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", err
	}
	return string(out) + "\n", nil
}

func tableExists(db *sql.DB, table string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n)
	return n > 0, err
}

func columnExists(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notnull int
			dflt    any
			pk      int
		)
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func copyIfTable(tx *sql.Tx, table, statement string) error {
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	_, err := tx.Exec(statement)
	return err
}

// Open loads the roster. An empty roster is valid: it means nobody can write yet.
// A roster that does not parse is a hard error, because booting with a partial
// roster would silently change who can authenticate.
func Open(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("identity: %s is missing; run vole admin init", path)
	}
	db, err := openDB(path)
	if err != nil {
		return nil, fmt.Errorf("identity: %w", err)
	}
	// Applying the schema here keeps an existing roster usable when a new table
	// is added; every statement is CREATE IF NOT EXISTS. Migration runs first so
	// the new indexes are only applied to tables that already have the new shape.
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("identity: %w", err)
	}
	if err := migrateInstanceRoles(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("identity: %w", err)
	}
	if err := migrateAccountKind(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("identity: %w", err)
	}
	if err := migrateBio(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("identity: %w", err)
	}
	if err := migrateKeyUsage(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("identity: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("identity: %w", err)
	}
	s := &Store{db: db, path: path}
	if err := s.Reload(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// OpenReader loads the roster without touching it. It is for the two commands
// that run outside `vole serve`: sshd's AuthorizedKeysCommand, which answers
// before it knows who is connecting, and a read-only inspection. Neither may
// apply a schema or a migration, because a write on the authentication path is a
// write nobody is watching for.
func OpenReader(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("identity: %s is missing; run vole admin init", path)
	}
	db, err := openDBReader(path)
	if err != nil {
		return nil, fmt.Errorf("identity: %w", err)
	}
	s := &Store{db: db, path: path}
	if err := s.Reload(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Snapshot() *Snapshot { return s.snap.Load() }

// Path is the roster database's path.
func (s *Store) Path() string { return s.path }

// Backup writes a consistent copy of the roster to dst. VACUUM INTO takes a read
// transaction, so it is safe against a running instance and the copy is one file
// with no -wal to lose.
func (s *Store) Backup(dst string) error {
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	if _, err := s.db.Exec(`VACUUM INTO ?`, dst); err != nil {
		return err
	}
	// VACUUM INTO creates the file with the process umask, and this copy holds
	// every account, SSH key and passkey in the roster.
	_, err := secure.HardenFile(dst)
	return err
}

// Reload re-reads the roster, keeping the previous snapshot if the new one does
// not parse: a half-finished edit must not lock everybody out.
func (s *Store) Reload() error {
	snap, err := s.load()
	if err != nil {
		return err
	}
	s.snap.Store(snap)
	return nil
}

func (s *Store) load() (*Snapshot, error) {
	snap := &Snapshot{
		ByKey:  map[string]string{},
		ByName: map[string]*Account{},
	}
	rows, err := s.db.Query(`SELECT name, kind, status, created, instance_role, bio FROM users ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("identity: read roster: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a Account
		var status, role string
		var created int64
		if err := rows.Scan(&a.Name, &a.Kind, &status, &created, &role, &a.Bio); err != nil {
			return nil, fmt.Errorf("identity: read roster: %w", err)
		}
		if a.Kind == "" {
			a.Kind = KindPerson
		}
		if err := ValidKind(a.Kind); err != nil {
			return nil, fmt.Errorf("identity: account %s: %w", a.Name, err)
		}
		if err := ValidateName(a.Name); err != nil {
			return nil, fmt.Errorf("identity: account %s: %w", a.Name, err)
		}
		switch status {
		case "", "active":
			status = "active"
		case "retired":
		default:
			return nil, fmt.Errorf("identity: account %s: status must be active or retired", a.Name)
		}
		r, err := access.ParseRole(role)
		if err != nil {
			return nil, fmt.Errorf("identity: account %s: instance role: %w", a.Name, err)
		}
		a.Status = status
		a.Role = r
		a.Admin = r.AtLeast(access.Admin)
		a.Created = time.Unix(created, 0).UTC()
		snap.ByName[a.Name] = &a
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	keys, err := s.db.Query(`SELECT fingerprint, user_name, type, line, comment, created, last_used FROM user_keys ORDER BY fingerprint`)
	if err != nil {
		return nil, fmt.Errorf("identity: read roster: %w", err)
	}
	defer keys.Close()
	for keys.Next() {
		var k Key
		var owner string
		var created, lastUsed int64
		if err := keys.Scan(&k.Fingerprint, &owner, &k.Type, &k.Line, &k.Comment, &created, &lastUsed); err != nil {
			return nil, fmt.Errorf("identity: read roster: %w", err)
		}
		if created > 0 {
			k.Created = time.Unix(created, 0).UTC()
		}
		if lastUsed > 0 {
			k.LastUsed = time.Unix(lastUsed, 0).UTC()
		}
		a, ok := snap.ByName[owner]
		if !ok {
			return nil, fmt.Errorf("identity: key %s belongs to unknown account %s", k.Fingerprint, owner)
		}
		if other, taken := snap.ByKey[k.Fingerprint]; taken && other != owner {
			return nil, fmt.Errorf("identity: key %s appears under both %s and %s", k.Fingerprint, other, owner)
		}
		a.Keys = append(a.Keys, k)
		if a.Active() {
			snap.ByKey[k.Fingerprint] = owner
		}
	}
	if err := keys.Err(); err != nil {
		return nil, err
	}

	for _, a := range snap.ByName {
		sort.Slice(a.Keys, func(i, j int) bool { return a.Keys[i].Fingerprint < a.Keys[j].Fingerprint })
		if a.Active() {
			snap.Count++
		}
	}
	return snap, nil
}

// InstanceRole returns an account's instance-wide role. Retired and unknown
// accounts have none, so a revoked account cannot keep a public repository open.
func (s *Store) InstanceRole(name string) access.Role {
	snap := s.Snapshot()
	if snap == nil {
		return access.None
	}
	a, ok := snap.ByName[name]
	if !ok || !a.Active() {
		return access.None
	}
	return a.Role
}

// Active reports whether the account exists and has not been retired. Rules that
// outlive an account — an ACL entry, an approval — ask this before counting it.
func (s *Store) Active(name string) bool {
	snap := s.Snapshot()
	if snap == nil {
		return false
	}
	a, ok := snap.ByName[name]
	return ok && a.Active()
}

// IsAdmin reports whether an active account has the instance-wide Admin role,
// which is also the remote administration API's gate.
func (s *Store) IsAdmin(name string) bool {
	return s.InstanceRole(name).AtLeast(access.Admin)
}

// IsBot reports whether an account exists, is active, and is an automation
// identity. Path rules that require human approval consult it through the ACL.
func (s *Store) IsBot(name string) bool {
	snap := s.Snapshot()
	if snap == nil {
		return false
	}
	a, ok := snap.ByName[name]
	return ok && a.Active() && a.Bot()
}

func (s *Store) setInstanceRole(name string, role access.Role, actor, action, detail string) (*Account, error) {
	if role < access.None || role > access.Admin {
		return nil, fmt.Errorf("identity: invalid role %d", role)
	}
	err := s.mutate(action, actor, name, detail, func(tx *sql.Tx) error {
		a, err := findTx(tx, name)
		if err != nil {
			return err
		}
		if !a.Active() {
			return fmt.Errorf("identity: %s is retired", a.Name)
		}
		if a.Bot() && role.AtLeast(access.Admin) {
			return fmt.Errorf("identity: %s is a bot account and cannot be an instance admin", a.Name)
		}
		if a.Role.AtLeast(access.Admin) && role < access.Admin {
			var activeAdmins int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE status='active' AND instance_role='admin'`).Scan(&activeAdmins); err != nil {
				return err
			}
			if activeAdmins <= 1 {
				return fmt.Errorf("identity: %s is the last instance admin; grant another admin before revoking this one", a.Name)
			}
		}
		_, err = tx.Exec(`UPDATE users SET instance_role=? WHERE name=?`, role.String(), a.Name)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Find(name)
}

// SetInstanceRole changes an account's instance-wide role. It refuses to remove
// the last active instance admin, so a remote mistake cannot lock everybody out.
func (s *Store) SetInstanceRole(name string, role access.Role, actor string) (*Account, error) {
	return s.setInstanceRole(name, role, actor, "identity.set-role", "role="+role.String())
}

// SetAdmin is the historical spelling of setting or clearing the Admin role. It
// stays so existing CLI scripts and remote callers keep working.
func (s *Store) SetAdmin(name string, admin bool, actor string) (*Account, error) {
	if admin {
		return s.setInstanceRole(name, access.Admin, actor, "identity.grant-admin", "role=admin")
	}
	a, err := s.Find(name)
	if err != nil {
		return nil, err
	}
	if !a.Role.AtLeast(access.Admin) {
		return nil, fmt.Errorf("identity: %s is not an instance admin", a.Name)
	}
	return s.setInstanceRole(name, access.None, actor, "identity.revoke-admin", "role=none")
}

// SetBio changes an account's public profile bio. The text is trimmed and bounded
// by ValidateBio; an empty bio clears the profile section. The change is audited
// like every other roster edit. It is not an access change.
func (s *Store) SetBio(name, bio, actor string) (*Account, error) {
	bio, err := ValidateBio(bio)
	if err != nil {
		return nil, err
	}
	err = s.mutate("identity.set-bio", actor, name,
		fmt.Sprintf("%d characters", utf8.RuneCountInString(bio)), func(tx *sql.Tx) error {
			a, err := findTx(tx, name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE users SET bio=? WHERE name=?`, bio, a.Name); err != nil {
				return fmt.Errorf("identity: set bio: %w", err)
			}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return s.Find(name)
}

// Lookup resolves a key fingerprint to an active account name.
func (s *Store) Lookup(fingerprint string) (name string, ok bool) {
	return s.Snapshot().Lookup(fingerprint)
}

// Find resolves a name, including the name of a retired account.
func (s *Store) Find(name string) (*Account, error) {
	if a, ok := s.Snapshot().ByName[name]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("identity: no account %q", name)
}

// All returns every account, active first, then by name.
func (s *Store) All() []*Account {
	snap := s.Snapshot()
	out := make([]*Account, 0, len(snap.ByName))
	for _, a := range snap.ByName {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active() != out[j].Active() {
			return out[i].Active()
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Roster returns the active account names, sorted. The SSH server serves this to
// authenticated clients so `vole change` can check that a name is a real account.
func (s *Store) Roster() []string {
	var out []string
	for _, a := range s.All() {
		if a.Active() {
			out = append(out, a.Name)
		}
	}
	return out
}

// ---------- mutations ----------
//
// Each change is one transaction, and SQLite enforces the two invariants that
// matter: a name is issued once and a key belongs to one account. The audit log
// is the only history — there is no commit trail behind the rows any more.

func (s *Store) mutate(action, actor, account, detail string, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	// The record is written before the commit, so a roster change that cannot be
	// recorded does not happen either. A failed commit leaves an extra line; a
	// line nobody could write would leave a change nobody can explain.
	if err := s.audit(action, actor, account, detail); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	if err := s.Reload(); err != nil {
		return err
	}
	return nil
}

// Create adds an account with a fixed name and its first SSH key. The account,
// the name and the key are written in one transaction, so a name is never claimed
// by an account that cannot authenticate.
//
// An account that will use a passkey instead is created with CreateWithInvite;
// the invite is the credential-shaped way in.
func (s *Store) Create(name, authorizedKey, actor string) (*Account, error) {
	return s.CreateWithRole(name, access.None, authorizedKey, actor)
}

// CreateWithRole creates an account with an instance-wide role and its first SSH
// key in one transaction. The role is account standing, not a repository rule:
// it applies to public repositories, while Admin applies to every repository.
func (s *Store) CreateWithRole(name string, role access.Role, authorizedKey, actor string) (*Account, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	key, err := parseKey(authorizedKey)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	err = s.mutate("identity.create", actor, name, name+" "+key.Fingerprint+" role="+role.String(), func(tx *sql.Tx) error {
		return createAccount(tx, name, KindPerson, role, now, &key, nil)
	})
	if err != nil {
		return nil, err
	}
	return s.Find(name)
}

// CreateBot creates an automation account: an identity that can be assigned work,
// mentioned, and attributed, but cannot sign in to the browser. The role is the
// account's instance-wide standing, and the same rule as for a person applies: a
// bot may not be an instance admin. Repository roles are granted separately, by the
// admin who decides what this automation may do.
//
// A bot may be created without a key. That account cannot act until one is added or
// until the instance issues it a per-run credential, which is the point: a key is a
// long-lived grant and a per-run credential is not.
func (s *Store) CreateBot(name string, role access.Role, authorizedKey, actor string) (*Account, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	var key *Key
	if strings.TrimSpace(authorizedKey) != "" {
		parsed, err := parseKey(authorizedKey)
		if err != nil {
			return nil, err
		}
		key = &parsed
	}
	now := time.Now().UTC()
	detail := "kind=bot role=" + role.String()
	if key != nil {
		detail = key.Fingerprint + " " + detail
	}
	err := s.mutate("identity.create-bot", actor, name, detail, func(tx *sql.Tx) error {
		return createAccount(tx, name, KindBot, role, now, key, nil)
	})
	if err != nil {
		return nil, err
	}
	return s.Find(name)
}

// pendingInvite is the row half of an enrollment link. The plaintext token is
// returned to the caller once and never stored.
type pendingInvite struct {
	tokenHash string
	expires   time.Time
	createdBy string
}

func createAccount(tx *sql.Tx, name, kind string, role access.Role, now time.Time, key *Key, invite *pendingInvite) error {
	if role < access.None || role > access.Admin {
		return fmt.Errorf("identity: invalid role %d", role)
	}
	if err := ValidKind(kind); err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	// An instance admin reaches every repository and every admin surface; a bot
	// exists to act in repositories, so admin is not a role it may hold. Repository
	// roles are unaffected: a bot may be a maintainer of one repository.
	if kind == KindBot && role.AtLeast(access.Admin) {
		return fmt.Errorf("identity: %s would be an instance admin; a bot account cannot hold that role", name)
	}
	if owner, err := nameOwner(tx, name); err != nil {
		return err
	} else if owner != "" {
		return fmt.Errorf("identity: the name %q belongs to %s and cannot be reused; a name is never handed out twice", name, owner)
	}
	if key != nil {
		if owner, err := keyOwner(tx, key.Fingerprint); err != nil {
			return err
		} else if owner != "" {
			return fmt.Errorf("identity: that key is already registered to %s", owner)
		}
	}
	if _, err := tx.Exec(`INSERT INTO users(name, kind, status, created, instance_role) VALUES(?, ?, 'active', ?, ?)`,
		name, kind, now.Unix(), role.String()); err != nil {
		return fmt.Errorf("identity: create %s: %w", name, err)
	}
	if key != nil {
		if _, err := tx.Exec(`INSERT INTO user_keys(fingerprint, user_name, type, line, comment, created, last_used) VALUES(?,?,?,?,?,?,0)`,
			key.Fingerprint, name, key.Type, key.Line, key.Comment, now.Unix()); err != nil {
			return fmt.Errorf("identity: create %s: %w", name, err)
		}
	}
	return insertInvite(tx, name, invite, now)
}

func insertInvite(tx *sql.Tx, name string, invite *pendingInvite, now time.Time) error {
	if invite == nil {
		return nil
	}
	if _, err := tx.Exec(`INSERT INTO user_invites(token_hash, user_name, created, expires, created_by) VALUES(?,?,?,?,?)`,
		invite.tokenHash, name, now.Unix(), invite.expires.Unix(), invite.createdBy); err != nil {
		return fmt.Errorf("identity: create invite: %w", err)
	}
	return nil
}

// Retire disables an account. Its keys stop authenticating at the next reload and
// its name is never reissued.
func (s *Store) Retire(name, actor string) (*Account, error) {
	err := s.mutate("identity.retire", actor, name, "", func(tx *sql.Tx) error {
		a, err := findTx(tx, name)
		if err != nil {
			return err
		}
		if a.Status == "retired" {
			return fmt.Errorf("identity: %s is already retired", a.Name)
		}
		if a.Role.AtLeast(access.Admin) {
			var activeAdmins int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE status='active' AND instance_role='admin'`).Scan(&activeAdmins); err != nil {
				return err
			}
			if activeAdmins <= 1 {
				return fmt.Errorf("identity: %s is the last instance admin; grant another admin before retiring this one", a.Name)
			}
		}
		if _, err := tx.Exec(`UPDATE users SET status='retired' WHERE name=?`, a.Name); err != nil {
			return fmt.Errorf("identity: retire %s: %w", a.Name, err)
		}
		// Retiring is the one act that must end a browser session immediately.
		// The session lookup checks status too, but deleting here also clears the
		// rows and any outstanding enrollment links.
		if _, err := tx.Exec(`DELETE FROM sessions WHERE user_name=?`, a.Name); err != nil {
			return fmt.Errorf("identity: retire %s: %w", a.Name, err)
		}
		if _, err := tx.Exec(`DELETE FROM user_invites WHERE user_name=?`, a.Name); err != nil {
			return fmt.Errorf("identity: retire %s: %w", a.Name, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Find(name)
}

// parseKey validates one authorized_keys line and extracts what the roster stores.
func parseKey(authorizedKey string) (Key, error) {
	line := strings.TrimSpace(authorizedKey)
	if line == "" {
		return Key{}, errors.New("identity: no public key given")
	}
	pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return Key{}, fmt.Errorf("identity: not an SSH public key: %w", err)
	}
	return Key{
		Fingerprint: ssh.FingerprintSHA256(pub),
		Type:        pub.Type(),
		Line:        line,
		Comment:     comment,
	}, nil
}

// keyOwner returns the account name already holding a fingerprint, or "" when
// the key is unclaimed.
func keyOwner(tx *sql.Tx, fingerprint string) (string, error) {
	var owner string
	err := tx.QueryRow(`SELECT user_name FROM user_keys WHERE fingerprint=?`, fingerprint).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("identity: read keys: %w", err)
	}
	return owner, nil
}

// Keys lists an account's SSH keys from the roster with their labels and
// timestamps. The snapshot keeps authentication fast, while the account page
// reads this so a last-used update is visible without reloading the roster.
func (s *Store) Keys(name string) ([]Key, error) {
	a, err := s.Find(name)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT fingerprint, type, line, comment, created, last_used FROM user_keys WHERE user_name=? ORDER BY fingerprint`, a.Name)
	if err != nil {
		return nil, fmt.Errorf("identity: read keys: %w", err)
	}
	defer rows.Close()
	var keys []Key
	for rows.Next() {
		var k Key
		var created, lastUsed int64
		if err := rows.Scan(&k.Fingerprint, &k.Type, &k.Line, &k.Comment, &created, &lastUsed); err != nil {
			return nil, fmt.Errorf("identity: read keys: %w", err)
		}
		if created > 0 {
			k.Created = time.Unix(created, 0).UTC()
		}
		if lastUsed > 0 {
			k.LastUsed = time.Unix(lastUsed, 0).UTC()
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return keys, nil
}

// AddKey attaches an authorized_keys line to an account and returns its
// fingerprint. Creation requires a key; this is for adding another one.
func (s *Store) AddKey(name, authorizedKey, actor string) (string, error) {
	return s.AddKeyWithLabel(name, authorizedKey, "", actor)
}

// AddKeyWithLabel is AddKey with an optional display label. When label is
// empty the comment parsed from the key line is kept, matching the way
// authorized_keys has always named keys.
func (s *Store) AddKeyWithLabel(name, authorizedKey, label, actor string) (string, error) {
	key, err := parseKey(authorizedKey)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(label) != "" {
		key.Comment, err = ValidateKeyLabel(label)
		if err != nil {
			return "", err
		}
	}
	now := time.Now().UTC()
	err = s.mutate("identity.add-key", actor, name, key.Fingerprint+" "+key.Comment, func(tx *sql.Tx) error {
		a, err := findTx(tx, name)
		if err != nil {
			return err
		}
		owner, err := keyOwner(tx, key.Fingerprint)
		if err != nil {
			return err
		}
		switch {
		case owner == a.Name:
			return fmt.Errorf("identity: %s already has that key", a.Name)
		case owner != "":
			return fmt.Errorf("identity: that key is already registered to %s", owner)
		}
		if _, err := tx.Exec(`INSERT INTO user_keys(fingerprint, user_name, type, line, comment, created, last_used) VALUES(?,?,?,?,?,?,0)`,
			key.Fingerprint, a.Name, key.Type, key.Line, key.Comment, now.Unix()); err != nil {
			return fmt.Errorf("identity: add key: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return key.Fingerprint, nil
}

// RenameKey changes the display label on one of an account's SSH keys. The
// authorized_keys line and fingerprint stay untouched, so this is display text
// only, like a passkey label.
func (s *Store) RenameKey(name, fingerprint, label, actor string) error {
	label, err := ValidateKeyLabel(label)
	if err != nil {
		return err
	}
	return s.mutate("identity.key-rename", actor, name, fingerprint+" "+label, func(tx *sql.Tx) error {
		a, err := findTx(tx, name)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE user_keys SET comment=? WHERE fingerprint=? AND user_name=?`, label, fingerprint, a.Name)
		if err != nil {
			return fmt.Errorf("identity: rename key: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("identity: %s has no key %s", a.Name, fingerprint)
		}
		return nil
	})
}

// UpdateKeyLastUsed records when an SSH key last completed a handshake. It is
// deliberately not audited and does not reload the snapshot: this runs on the
// authentication path, and the account page reads fresh key rows.
func (s *Store) UpdateKeyLastUsed(fingerprint string, lastUsed time.Time) error {
	res, err := s.db.Exec(`UPDATE user_keys SET last_used=? WHERE fingerprint=?`, unixOrZero(lastUsed), fingerprint)
	if err != nil {
		return fmt.Errorf("identity: update key last used: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("identity: no SSH key %s", fingerprint)
	}
	return nil
}

// RemoveKey revokes one key. An exact fingerprint or a unique prefix is accepted.
func (s *Store) RemoveKey(name, fingerprint, actor string) error {
	return s.mutate("identity.remove-key", actor, name, fingerprint, func(tx *sql.Tx) error {
		a, err := findTx(tx, name)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT fingerprint FROM user_keys WHERE user_name=?`, a.Name)
		if err != nil {
			return fmt.Errorf("identity: read keys: %w", err)
		}
		var matched []string
		for rows.Next() {
			var fp string
			if err := rows.Scan(&fp); err != nil {
				rows.Close()
				return fmt.Errorf("identity: read keys: %w", err)
			}
			if fp == fingerprint || strings.HasPrefix(fp, fingerprint) {
				matched = append(matched, fp)
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		switch {
		case len(matched) == 0:
			return fmt.Errorf("identity: %s has no key %s", a.Name, fingerprint)
		case len(matched) > 1:
			return fmt.Errorf("identity: %q matches %d keys of %s; give more of the fingerprint", fingerprint, len(matched), a.Name)
		}
		if _, err := tx.Exec(`DELETE FROM user_keys WHERE fingerprint=?`, matched[0]); err != nil {
			return fmt.Errorf("identity: remove key: %w", err)
		}
		return nil
	})
}

// nameOwner returns the account name when it is taken, or "" when it is unused.
// Retired accounts count: their row is the reservation that stops a name being
// reissued.
func nameOwner(tx *sql.Tx, name string) (string, error) {
	var owner string
	err := tx.QueryRow(`SELECT name FROM users WHERE name=?`, name).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("identity: read names: %w", err)
	}
	return owner, nil
}

// findTx resolves a name inside a transaction, including a retired one. Callers
// that require an active account check the status themselves.
func findTx(tx *sql.Tx, name string) (*Account, error) {
	var a Account
	var created int64
	var role string
	err := tx.QueryRow(`SELECT name, kind, status, created, instance_role, bio FROM users WHERE name=?`, name).
		Scan(&a.Name, &a.Kind, &a.Status, &created, &role, &a.Bio)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("identity: no account %q", name)
	}
	if err != nil {
		return nil, fmt.Errorf("identity: read roster: %w", err)
	}
	if a.Kind == "" {
		a.Kind = KindPerson
	}
	r, err := access.ParseRole(role)
	if err != nil {
		return nil, fmt.Errorf("identity: account %s: instance role: %w", a.Name, err)
	}
	a.Role = r
	a.Admin = r.AtLeast(access.Admin)
	a.Created = time.Unix(created, 0).UTC()
	return &a, nil
}

// audit appends one line describing a roster change. The database holds the
// roster; this file is the only record of who changed it and when, so a failure
// to write it is returned to the caller and the change is refused.
func (s *Store) audit(action, actor, account, detail string) error {
	return audit.Append(s.AuditPath, audit.Record{
		Action:  action,
		Actor:   actor,
		Subject: account,
		Detail:  detail,
	})
}

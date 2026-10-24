// Package identity stores the user roster in SQLite.
//
// It is the one authoritative database next to the derived index (index.db) and
// the CI queue (runs.db). A roster is small and written by a handful of operator
// commands, so the whole thing is a handful of rows:
//
//	users            one row per account: stable id, fixed name, display, status, created
//	user_keys        one row per authorized SSH key, unique by fingerprint
//	user_credentials one row per passkey: the browser credential's public half
//	user_invites     one-time enrollment tokens, stored only as hashes
//	sessions         browser sessions, stored only as token hashes
//
// An account has a stable id and a name that is fixed the moment it is created.
// The name is what contributor branches and metadata authors are written in, so
// it can never move: a rename would strand every ref under the old folder. The
// id is what ACL entries and approval files are keyed by. Because the users row
// is kept after retirement, the UNIQUE constraint on the name stops a retired
// name being handed to a second account — which is what stops a new user from
// inheriting an old one's access and approvals.
//
// A display name is optional and mutable. It is a label for people, never an
// identity: nothing is authorized by it and nothing on disk is keyed by it.
//
// The credentials anchor the account. An SSH key is resolved at the SSH
// handshake; a passkey is resolved in the browser login ceremony. Both yield the
// same account id, and every authorization decision downstream uses that id
// rather than a name somebody chose to type.
//
// Nothing stored here is a usable secret: public keys and public credential
// halves, plus hashes of session and invite tokens. The database file can still
// be copied as a backup, but it carries authentication state, so restoring an
// old copy should be followed by `vole admin user revoke-sessions`. Copy it with
// Backup rather than cp: the database runs in WAL mode, so the newest committed
// rows may still be in the -wal file.
package identity

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"github.com/rodent-software/vole/core/id"
	"golang.org/x/crypto/ssh"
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

// maxDisplayRunes bounds a display name. It is a label, not an identity, so the
// limit only has to keep a page or a table readable.
const maxDisplayRunes = 64

// ValidateDisplay reports whether s may be a display name. Anything printable is
// allowed, including spaces, capitals and non-Latin scripts; control characters
// are not, because a newline or tab would break the one-line listings a display
// name shows up in.
func ValidateDisplay(s string) error {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if n := utf8.RuneCountInString(s); n > maxDisplayRunes {
		return fmt.Errorf("display name is %d characters; the limit is %d", n, maxDisplayRunes)
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return fmt.Errorf("display name %q contains a control character", s)
		}
	}
	return nil
}

type Key struct {
	Fingerprint string `json:"fingerprint"`
	Type        string `json:"type"`
	Line        string `json:"line"`
	Comment     string `json:"comment,omitempty"`
}

type Account struct {
	ID      string
	Name    string // fixed at creation; contributor branches are named after it
	Display string // optional human-friendly label; may change
	Status  string // active | retired
	Keys    []Key
	Admin   bool
	Created time.Time
}

func (a *Account) Active() bool { return a.Status == "active" }

// Label is what a person is shown: the display name when one is set, the
// immutable name otherwise.
func (a *Account) Label() string {
	if a == nil {
		return ""
	}
	if a.Display != "" {
		return a.Display
	}
	return a.Name
}

// Snapshot is an immutable view of the roster, swapped atomically so the SSH
// auth callback stays a map lookup.
type Snapshot struct {
	ByID map[string]*Account
	// ByKey maps a key fingerprint to an active account id. Retired accounts are
	// absent, so revoking is immediate.
	ByKey map[string]string
	// ByName maps a name to its account, including retired accounts: a name is
	// fixed at creation and remains attached to the account that took it.
	ByName map[string]*Account

	// Admins holds the account ids that may use the remote administration API.
	Admins map[string]bool

	Count int // active accounts
}

func (s *Snapshot) Lookup(fingerprint string) (string, bool) {
	if s == nil {
		return "", false
	}
	a, ok := s.ByKey[fingerprint]
	return a, ok
}

type Store struct {
	// AuditPath, when set, receives one line per roster change.
	AuditPath string
	db        *sql.DB
	path      string
	snap      atomic.Pointer[Snapshot]
}

const schema = `
CREATE TABLE IF NOT EXISTS users (
  id      TEXT PRIMARY KEY,
  name    TEXT NOT NULL UNIQUE,
  display TEXT NOT NULL DEFAULT '',
  status  TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','retired')),
  created INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS user_keys (
  fingerprint TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  type        TEXT NOT NULL,
  line        TEXT NOT NULL,
  comment     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS user_keys_owner ON user_keys(user_id);
CREATE TABLE IF NOT EXISTS instance_admins (
  user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS user_credentials (
  credential_id    TEXT PRIMARY KEY,
  user_id          TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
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
CREATE INDEX IF NOT EXISTS user_credentials_owner ON user_credentials(user_id);
CREATE TABLE IF NOT EXISTS user_invites (
  token_hash TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created    INTEGER NOT NULL,
  expires    INTEGER NOT NULL,
  used_at    INTEGER,
  created_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS user_invites_owner ON user_invites(user_id);
CREATE TABLE IF NOT EXISTS sessions (
  token_hash    TEXT PRIMARY KEY,
  account_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  credential_id TEXT REFERENCES user_credentials(credential_id) ON DELETE CASCADE,
  created       INTEGER NOT NULL,
  last_seen     INTEGER NOT NULL,
  expires       INTEGER NOT NULL,
  user_agent    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS sessions_account ON sessions(account_id);
CREATE INDEX IF NOT EXISTS sessions_expiry ON sessions(expires);
`

func openDB(path string) (*sql.DB, error) {
	// _txlock=immediate makes every write transaction take the write lock up
	// front, so a second `vole admin user` process waits on busy_timeout instead of
	// failing when it tries to upgrade a read lock mid-transaction.
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	return db, nil
}

// Init creates the roster database if it is missing. Running it on an existing
// roster only re-applies the schema, which is how an upgrade adds a table.
func Init(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	db, err := openDB(path)
	if err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	defer db.Close()
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("identity: create roster: %w", err)
	}
	if err := migrate(db); err != nil {
		return fmt.Errorf("identity: migrate roster: %w", err)
	}
	return nil
}

// migrate upgrades a roster written by an older build in place. It is idempotent
// and runs on every open, so an operator who restores an old backup does not
// have to remember which version produced it.
func migrate(db *sql.DB) error {
	// Display names were added after the first release. A roster without the
	// column is upgraded rather than rejected; a roster that already has it keeps
	// its values.
	if _, err := db.Exec(`ALTER TABLE users ADD COLUMN display TEXT NOT NULL DEFAULT ''`); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
		return err
	}
	// Names used to be mutable, so every name an account had ever held was kept
	// in a separate table to stop it being reissued. A name is now fixed at
	// creation and the users row outlives retirement, so that table is redundant
	// and its contents would otherwise be a list of aliases nothing resolves.
	_, err := db.Exec(`DROP TABLE IF EXISTS user_names`)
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
	// is added; every statement is CREATE IF NOT EXISTS.
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("identity: %w", err)
	}
	if err := migrate(db); err != nil {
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
	_, err := s.db.Exec(`VACUUM INTO ?`, dst)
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
		ByID:   map[string]*Account{},
		ByKey:  map[string]string{},
		ByName: map[string]*Account{},
		Admins: map[string]bool{},
	}
	rows, err := s.db.Query(`SELECT id, name, display, status, created FROM users ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("identity: read roster: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a Account
		var status string
		var created int64
		if err := rows.Scan(&a.ID, &a.Name, &a.Display, &status, &created); err != nil {
			return nil, fmt.Errorf("identity: read roster: %w", err)
		}
		if !id.Valid(a.ID) {
			return nil, fmt.Errorf("identity: %q is not a valid account id", a.ID)
		}
		if err := ValidateName(a.Name); err != nil {
			return nil, fmt.Errorf("identity: account %s: %w", a.ID, err)
		}
		if err := ValidateDisplay(a.Display); err != nil {
			return nil, fmt.Errorf("identity: account %s: %w", a.ID, err)
		}
		switch status {
		case "", "active":
			status = "active"
		case "retired":
		default:
			return nil, fmt.Errorf("identity: account %s: status must be active or retired", a.ID)
		}
		a.Status = status
		a.Created = time.Unix(created, 0).UTC()
		snap.ByID[a.ID] = &a
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	keys, err := s.db.Query(`SELECT fingerprint, user_id, type, line, comment FROM user_keys ORDER BY fingerprint`)
	if err != nil {
		return nil, fmt.Errorf("identity: read roster: %w", err)
	}
	defer keys.Close()
	for keys.Next() {
		var k Key
		var owner string
		if err := keys.Scan(&k.Fingerprint, &owner, &k.Type, &k.Line, &k.Comment); err != nil {
			return nil, fmt.Errorf("identity: read roster: %w", err)
		}
		a, ok := snap.ByID[owner]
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

	admins, err := s.db.Query(`SELECT user_id FROM instance_admins`)
	if err != nil {
		return nil, fmt.Errorf("identity: read instance admins: %w", err)
	}
	defer admins.Close()
	for admins.Next() {
		var accountID string
		if err := admins.Scan(&accountID); err != nil {
			return nil, fmt.Errorf("identity: read instance admins: %w", err)
		}
		if _, ok := snap.ByID[accountID]; !ok {
			return nil, fmt.Errorf("identity: instance admin %s is not an account", accountID)
		}
		snap.Admins[accountID] = true
	}
	if err := admins.Err(); err != nil {
		return nil, err
	}

	for _, a := range snap.ByID {
		a.Admin = snap.Admins[a.ID]
		sort.Slice(a.Keys, func(i, j int) bool { return a.Keys[i].Fingerprint < a.Keys[j].Fingerprint })
		// Every account, retired or not, keeps its name: the users row is the
		// reservation, so a name can never be issued twice.
		if other, ok := snap.ByName[a.Name]; ok {
			return nil, fmt.Errorf("identity: two accounts are called %q (%s and %s)", a.Name, other.ID, a.ID)
		}
		snap.ByName[a.Name] = a
		if a.Active() {
			snap.Count++
		}
	}
	return snap, nil
}

// IsAdmin reports whether an active account may use the remote admin API.
func (s *Store) IsAdmin(accountID string) bool {
	snap := s.Snapshot()
	if snap == nil {
		return false
	}
	a, ok := snap.ByID[accountID]
	return ok && a.Active() && snap.Admins[accountID]
}

// SetAdmin grants or revokes instance-admin access. It refuses to remove the
// last active instance admin, so a remote mistake cannot lock everybody out of
// the remote API.
func (s *Store) SetAdmin(idOrName string, admin bool, actor string) (*Account, error) {
	action := "identity.revoke-admin"
	if admin {
		action = "identity.grant-admin"
	}
	var accountID string
	err := s.mutate(action, actor, idOrName, "", func(tx *sql.Tx) error {
		a, err := findTx(tx, idOrName)
		if err != nil {
			return err
		}
		if !a.Active() {
			return fmt.Errorf("identity: %s is retired", a.Name)
		}
		accountID = a.ID
		if admin {
			_, err := tx.Exec(`INSERT OR IGNORE INTO instance_admins(user_id) VALUES(?)`, a.ID)
			return err
		}
		var existing int
		if err := tx.QueryRow(`SELECT 1 FROM instance_admins WHERE user_id=?`, a.ID).Scan(&existing); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("identity: %s is not an instance admin", a.Name)
		} else if err != nil {
			return err
		}
		var activeAdmins int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM instance_admins ia JOIN users u ON u.id=ia.user_id WHERE u.status='active'`).Scan(&activeAdmins); err != nil {
			return err
		}
		if activeAdmins <= 1 {
			return fmt.Errorf("identity: %s is the last instance admin; grant another admin before revoking this one", a.Name)
		}
		_, err = tx.Exec(`DELETE FROM instance_admins WHERE user_id=?`, a.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.Find(accountID)
}

// Lookup resolves a key fingerprint to an active account id and name.
func (s *Store) Lookup(fingerprint string) (accountID, name string, ok bool) {
	a, ok := s.Snapshot().ByID[s.Snapshot().ByKey[fingerprint]]
	if !ok {
		return "", "", false
	}
	return a.ID, a.Name, true
}

// ResolveID maps an active name to its account id. A retired name resolves to
// nothing: the account is still known, but it is not a principal any more.
func (s *Store) ResolveID(name string) (string, bool) {
	a, ok := s.Snapshot().ByName[name]
	if !ok || !a.Active() {
		return "", false
	}
	return a.ID, true
}

// Name returns the immutable name for an account id, or the id itself when the
// account is unknown. This is the identifier that may be written into a ref or a
// metadata file.
func (s *Store) Name(accountID string) string {
	if a, ok := s.Snapshot().ByID[accountID]; ok {
		return a.Name
	}
	return accountID
}

// Label returns the human-friendly form for an account id: the display name when
// one is set, the immutable name otherwise, and the id when the account is
// unknown. Nothing is authorized by the result, so it is only used for output.
func (s *Store) Label(accountID string) string {
	if a, ok := s.Snapshot().ByID[accountID]; ok {
		return a.Label()
	}
	return accountID
}

// Find resolves an id or a name, including the name of a retired account.
func (s *Store) Find(idOrName string) (*Account, error) {
	snap := s.Snapshot()
	if a, ok := snap.ByID[idOrName]; ok {
		return a, nil
	}
	if a, ok := snap.ByName[idOrName]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("identity: no account %q", idOrName)
}

// All returns every account, active first, then by name.
func (s *Store) All() []*Account {
	snap := s.Snapshot()
	out := make([]*Account, 0, len(snap.ByID))
	for _, a := range snap.ByID {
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

// Roster returns the active accounts as id/name pairs, sorted by name. The SSH
// server serves this to authenticated clients so `vole change` can turn a name
// into the account id that ACLs and approvals store.
func (s *Store) Roster() []Account {
	var out []Account
	for _, a := range s.All() {
		if a.Active() {
			out = append(out, Account{ID: a.ID, Name: a.Name})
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
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("identity: %w", err)
	}
	if err := s.Reload(); err != nil {
		return err
	}
	s.audit(action, actor, account, detail)
	return nil
}

// Create adds an account with a fresh id, a fixed name, an optional display name
// and its first SSH key. The account, the name and the key are written in one
// transaction, so a name is never claimed by an account that cannot authenticate.
//
// An account that will use a passkey instead is created with CreateWithInvite;
// the invite is the credential-shaped way in.
func (s *Store) Create(name, display, authorizedKey, actor string) (*Account, error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	display = strings.TrimSpace(display)
	if err := ValidateDisplay(display); err != nil {
		return nil, err
	}
	key, err := parseKey(authorizedKey)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	accountID, err := id.New(now)
	if err != nil {
		return nil, err
	}
	err = s.mutate("identity.create", actor, accountID, name+" "+key.Fingerprint, func(tx *sql.Tx) error {
		return createAccount(tx, name, display, accountID, now, &key, nil)
	})
	if err != nil {
		return nil, err
	}
	return s.Find(accountID)
}

// pendingInvite is the row half of an enrollment link. The plaintext token is
// returned to the caller once and never stored.
type pendingInvite struct {
	tokenHash string
	expires   time.Time
	createdBy string
}

func createAccount(tx *sql.Tx, name, display, accountID string, now time.Time, key *Key, invite *pendingInvite) error {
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
	if _, err := tx.Exec(`INSERT INTO users(id, name, display, status, created) VALUES(?,?,?, 'active', ?)`,
		accountID, name, display, now.Unix()); err != nil {
		return fmt.Errorf("identity: create %s: %w", name, err)
	}
	if key != nil {
		if _, err := tx.Exec(`INSERT INTO user_keys(fingerprint, user_id, type, line, comment) VALUES(?,?,?,?,?)`,
			key.Fingerprint, accountID, key.Type, key.Line, key.Comment); err != nil {
			return fmt.Errorf("identity: create %s: %w", name, err)
		}
	}
	return insertInvite(tx, accountID, invite, now)
}

func insertInvite(tx *sql.Tx, accountID string, invite *pendingInvite, now time.Time) error {
	if invite == nil {
		return nil
	}
	if _, err := tx.Exec(`INSERT INTO user_invites(token_hash, user_id, created, expires, created_by) VALUES(?,?,?,?,?)`,
		invite.tokenHash, accountID, now.Unix(), invite.expires.Unix(), invite.createdBy); err != nil {
		return fmt.Errorf("identity: create invite: %w", err)
	}
	return nil
}

// SetDisplay replaces the human-friendly label shown next to an account's fixed
// name. An empty display clears it and the name is shown instead. The name is
// not touched: it is what refs and metadata files were written with.
func (s *Store) SetDisplay(idOrName, display, actor string) (*Account, error) {
	display = strings.TrimSpace(display)
	if err := ValidateDisplay(display); err != nil {
		return nil, err
	}
	var accountID string
	err := s.mutate("identity.display", actor, idOrName, display, func(tx *sql.Tx) error {
		a, err := findTx(tx, idOrName)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE users SET display=? WHERE id=?`, display, a.ID); err != nil {
			return fmt.Errorf("identity: display %s: %w", a.ID, err)
		}
		accountID = a.ID
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Find(accountID)
}

// Retire disables an account. Its keys stop authenticating at the next reload and
// its name is never reissued.
func (s *Store) Retire(idOrName, actor string) (*Account, error) {
	var accountID string
	err := s.mutate("identity.retire", actor, idOrName, "", func(tx *sql.Tx) error {
		a, err := findTx(tx, idOrName)
		if err != nil {
			return err
		}
		if a.Status == "retired" {
			return fmt.Errorf("identity: %s is already retired", a.Name)
		}
		var isAdmin bool
		if err := tx.QueryRow(`SELECT 1 FROM instance_admins WHERE user_id=?`, a.ID).Scan(&isAdmin); err == nil && isAdmin {
			var activeAdmins int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM instance_admins ia JOIN users u ON u.id=ia.user_id WHERE u.status='active'`).Scan(&activeAdmins); err != nil {
				return err
			}
			if activeAdmins <= 1 {
				return fmt.Errorf("identity: %s is the last instance admin; grant another admin before retiring this one", a.Name)
			}
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(`UPDATE users SET status='retired' WHERE id=?`, a.ID); err != nil {
			return fmt.Errorf("identity: retire %s: %w", a.ID, err)
		}
		// Retiring is the one act that must end a browser session immediately.
		// The session lookup checks status too, but deleting here also clears the
		// rows and any outstanding enrollment links.
		if _, err := tx.Exec(`DELETE FROM sessions WHERE account_id=?`, a.ID); err != nil {
			return fmt.Errorf("identity: retire %s: %w", a.ID, err)
		}
		if _, err := tx.Exec(`DELETE FROM user_invites WHERE user_id=?`, a.ID); err != nil {
			return fmt.Errorf("identity: retire %s: %w", a.ID, err)
		}
		accountID = a.ID
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Find(accountID)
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
	err := tx.QueryRow(`SELECT u.name FROM user_keys k JOIN users u ON u.id=k.user_id WHERE k.fingerprint=?`, fingerprint).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("identity: read keys: %w", err)
	}
	return owner, nil
}

// AddKey attaches an authorized_keys line to an account and returns its
// fingerprint. Creation requires a key; this is for adding another one.
func (s *Store) AddKey(idOrName, authorizedKey, actor string) (string, error) {
	key, err := parseKey(authorizedKey)
	if err != nil {
		return "", err
	}
	err = s.mutate("identity.add-key", actor, idOrName, key.Fingerprint+" "+key.Comment, func(tx *sql.Tx) error {
		a, err := findTx(tx, idOrName)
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
		if _, err := tx.Exec(`INSERT INTO user_keys(fingerprint, user_id, type, line, comment) VALUES(?,?,?,?,?)`,
			key.Fingerprint, a.ID, key.Type, key.Line, key.Comment); err != nil {
			return fmt.Errorf("identity: add key: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return key.Fingerprint, nil
}

// RemoveKey revokes one key. An exact fingerprint or a unique prefix is accepted.
func (s *Store) RemoveKey(idOrName, fingerprint, actor string) error {
	return s.mutate("identity.remove-key", actor, idOrName, fingerprint, func(tx *sql.Tx) error {
		a, err := findTx(tx, idOrName)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT fingerprint FROM user_keys WHERE user_id=?`, a.ID)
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

// nameOwner returns the account id holding name, or "" when the name is unused.
// Retired accounts count: their row is the reservation that stops a name being
// reissued.
func nameOwner(tx *sql.Tx, name string) (string, error) {
	var owner string
	err := tx.QueryRow(`SELECT id FROM users WHERE name=?`, name).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("identity: read names: %w", err)
	}
	return owner, nil
}

// findTx resolves an id (any status) or an active name inside a transaction.
func findTx(tx *sql.Tx, idOrName string) (*Account, error) {
	var a Account
	var created int64
	err := tx.QueryRow(`SELECT id, name, status, created FROM users WHERE id=?`, idOrName).
		Scan(&a.ID, &a.Name, &a.Status, &created)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRow(`SELECT id, name, status, created FROM users WHERE name=? AND status='active'`, idOrName).
			Scan(&a.ID, &a.Name, &a.Status, &created)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("identity: no active account %q", idOrName)
	}
	if err != nil {
		return nil, fmt.Errorf("identity: read roster: %w", err)
	}
	a.Created = time.Unix(created, 0).UTC()
	return &a, nil
}

// audit appends one line describing a roster change. The database holds the
// roster; this file is the only record of who changed it and when.
func (s *Store) audit(action, actor, account, detail string) {
	if s.AuditPath == "" {
		return
	}
	if actor == "" {
		actor = "unknown"
	}
	f, err := os.OpenFile(s.AuditPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s\t%s\t%s\t%s\t%s\n", time.Now().UTC().Format(time.RFC3339), action, actor, account, detail)
	f.Close()
}

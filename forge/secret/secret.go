// Package secret stores one encrypted value per name, per repository.
//
// A repository's secrets are the values its jobs read and its maintainers share:
// a deploy key, a registry token, a staging password. They live in
// data/secrets.db rather than in Git, because a value committed to a clone is a
// value every clone has, and a rotation is then a commit that every branch has to
// be rebased onto.
//
// Each value is sealed with AES-256-GCM under the key in data/secrets.key. The
// file mode is the real boundary: the key sits beside the database by default, so
// what the encryption protects is a copy of the data directory that leaves the
// host — a backup, an rsync, a stray tarball. It does not protect a host somebody
// already owns, and saying so here keeps the guarantee from growing into a claim
// it cannot meet.
//
// Rows are keyed by the repository's stable id, not its name, so a rename keeps
// the secrets and a new repository that takes the old name does not inherit them.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "github.com/mattn/go-sqlite3"

	"github.com/rodent-software/vole/internal/audit"
	"github.com/rodent-software/vole/internal/secure"
)

const (
	// KeyBytes is the size of the key file: one AES-256 key.
	KeyBytes = 32
	// MaxEntryBytes is the most one NAME=value pair may hold. It is the kernel's
	// MAX_ARG_STRLEN — 32 pages — which is the limit on a single string in a
	// process's environment. A longer value could never reach a step, so refusing
	// it here says why instead of failing deep inside a container.
	MaxEntryBytes = 32 * 4096
	// formatVersion is the first byte of a sealed value. It names the cipher and
	// the layout, so a later key or algorithm can be recognised without guessing.
	formatVersion = 1
	nameLimit     = 64
)

// ErrNotFound means the repository has no secret with that name. Callers decide
// what it looks like: the CLI refuses the command, and a job runs without the
// variable.
var ErrNotFound = errors.New("secret: no such secret")

var nameRE = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// Info is one secret's metadata. It never holds a value: the settings page and
// `vole secret list` show what a secret is, not what it says.
type Info struct {
	Name      string
	Version   int
	CreatedBy string
	Created   time.Time
	UpdatedBy string
	Updated   time.Time
	// LastRead is when a value was last handed to a job or a person. The zero time
	// means never.
	LastRead time.Time
}

// Store is a repository's secrets, sealed at rest and recorded on every read.
type Store struct {
	db *sql.DB
	// key is the AES-256 key every value is sealed with, and KeyPath is where it
	// came from, so a restore that paired the database with a new key can say which
	// file was wrong. The key is held for the life of the process, so a copy of the
	// database file in a backup is not enough to read a value.
	key     []byte
	KeyPath string
	// AuditPath receives one line per read and per change. A read that cannot be
	// recorded is refused, the same as an access change: reading a value is the
	// privileged act this log exists for.
	AuditPath string
	// mu serialises writes, because a version is read before the row that carries
	// it is written. One instance is one process, so this is the whole concurrency
	// control a secret needs; the database's own lock would otherwise be enough to
	// make a concurrent read observe a version that does not match its value.
	mu sync.Mutex
}

// Open opens (and creates) the secret database and its key.
func Open(dbPath, keyPath string) (*Store, error) {
	key, err := loadKey(keyPath)
	if err != nil {
		return nil, err
	}
	dsn := dbPath + "?_busy_timeout=5000&_journal_mode=WAL"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS secrets (
  repo_id    TEXT NOT NULL,
  name       TEXT NOT NULL,
  version    INTEGER NOT NULL,
  sealed     BLOB NOT NULL,
  created_by TEXT NOT NULL,
  created    INTEGER NOT NULL,
  updated_by TEXT NOT NULL,
  updated    INTEGER NOT NULL,
  last_read  INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (repo_id, name)
);`); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, key: key, KeyPath: keyPath}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// ValidateName reports why a name cannot be a secret. A name is an environment
// variable's name, so a step reads it as $NAME with nothing to translate.
func ValidateName(name string) error {
	switch {
	case name == "":
		return errors.New("a secret needs a name")
	case len(name) > nameLimit:
		return fmt.Errorf("%q is %d bytes; a secret name is at most %d", name, len(name), nameLimit)
	case !nameRE.MatchString(name):
		return fmt.Errorf("%q is not a secret name (upper-case letters, digits and _, starting with a letter)", name)
	}
	return nil
}

// checkValue reports why a value cannot be stored. Both rules come from what a
// container environment can carry: a NUL ends a string in execve, and a value
// that is not UTF-8 would be corrupted by the JSON that carries it to a runner.
func checkValue(name, value string) error {
	if name == "" {
		return errors.New("a secret needs a name")
	}
	if !utf8.ValidString(value) {
		return errors.New("the value is not text; a secret has to be valid UTF-8 to reach a step unchanged")
	}
	if strings.ContainsRune(value, 0) {
		return errors.New("the value contains a NUL byte, which no process environment can carry")
	}
	if len(name)+1+len(value) > MaxEntryBytes {
		return fmt.Errorf("%s would be %d bytes; one environment variable is at most %d bytes "+
			"(32 pages, the kernel's limit for a single NAME=value string). "+
			"Store a path to the material and read it in the step instead.",
			name, len(name)+1+len(value), MaxEntryBytes)
	}
	return nil
}

// Set stores a value and returns its new version. Every write bumps the version,
// so a run record that names a version says which value it used.
func (s *Store) Set(repoID, name, value, actor string) (int, error) {
	if err := ValidateName(name); err != nil {
		return 0, err
	}
	if err := checkValue(name, value); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	version, err := s.version(repoID, name)
	if err != nil {
		return 0, err
	}
	version++
	sealed, err := seal(s.key, aad(repoID, name, version), []byte(value))
	if err != nil {
		return 0, err
	}
	now := time.Now().UTC().Unix()
	if err := s.audit(audit.Record{
		Action:  "secret.write",
		Actor:   actor,
		Subject: repoID,
		Detail:  fmt.Sprintf("%s v%d", name, version),
	}); err != nil {
		return 0, err
	}
	_, err = s.db.Exec(`
INSERT INTO secrets (repo_id, name, version, sealed, created_by, created, updated_by, updated, last_read)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0)
ON CONFLICT (repo_id, name) DO UPDATE SET
  version    = excluded.version,
  sealed     = excluded.sealed,
  updated_by = excluded.updated_by,
  updated    = excluded.updated,
  last_read  = 0`,
		repoID, name, version, sealed, actor, now, actor, now)
	if err != nil {
		return 0, err
	}
	return version, nil
}

// version answers which version a name is at, or zero when it does not exist.
func (s *Store) version(repoID, name string) (int, error) {
	var v int
	err := s.db.QueryRow(`SELECT version FROM secrets WHERE repo_id = ? AND name = ?`, repoID, name).Scan(&v)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, nil
	case err != nil:
		return 0, err
	}
	return v, nil
}

// Read returns a value and its version, stamps the read, and records it. The
// detail says who asked and why: "run=<id>" for a job, "cli" or "web" for a
// person.
func (s *Store) Read(repoID, name, actor, detail string) (string, int, error) {
	if err := ValidateName(name); err != nil {
		return "", 0, err
	}
	var (
		version int
		sealed  []byte
	)
	err := s.db.QueryRow(`SELECT version, sealed FROM secrets WHERE repo_id = ? AND name = ?`,
		repoID, name).Scan(&version, &sealed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", 0, ErrNotFound
	case err != nil:
		return "", 0, err
	}
	value, err := s.unseal(sealed, aad(repoID, name, version))
	if err != nil {
		return "", 0, err
	}
	if err := s.audit(audit.Record{
		Action:  "secret.read",
		Actor:   actor,
		Subject: repoID,
		Detail:  fmt.Sprintf("%s v%d %s", name, version, detail),
	}); err != nil {
		return "", 0, err
	}
	if _, err := s.db.Exec(`UPDATE secrets SET last_read = ? WHERE repo_id = ? AND name = ?`,
		time.Now().UTC().Unix(), repoID, name); err != nil {
		return "", 0, err
	}
	return value, version, nil
}

// List returns a repository's secrets, ordered by name.
func (s *Store) List(repoID string) ([]Info, error) {
	rows, err := s.db.Query(`SELECT name, version, created_by, created, updated_by, updated, last_read
FROM secrets WHERE repo_id = ? ORDER BY name`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Info
	for rows.Next() {
		var (
			info                       Info
			created, updated, lastRead int64
		)
		if err := rows.Scan(&info.Name, &info.Version, &info.CreatedBy, &created,
			&info.UpdatedBy, &updated, &lastRead); err != nil {
			return nil, err
		}
		info.Created = unix(created)
		info.Updated = unix(updated)
		info.LastRead = unix(lastRead)
		out = append(out, info)
	}
	return out, rows.Err()
}

// Delete forgets one secret. It is recorded before the row goes, so a deletion
// that cannot be logged does not happen.
func (s *Store) Delete(repoID, name, actor string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	// The name is checked before the line is written, so a deletion that removes
	// nothing is not recorded as one that did.
	version, err := s.version(repoID, name)
	if err != nil {
		return err
	}
	if version == 0 {
		return ErrNotFound
	}
	if err := s.audit(audit.Record{
		Action:  "secret.delete",
		Actor:   actor,
		Subject: repoID,
		Detail:  name,
	}); err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM secrets WHERE repo_id = ? AND name = ?`, repoID, name)
	return err
}

// RecordRepoDelete writes the line for a repository deletion before anything is
// removed. Deleting a repository is the one act that cannot be undone, so a
// deletion that cannot be recorded does not start.
func (s *Store) RecordRepoDelete(repoID, actor string) error {
	return s.audit(audit.Record{
		Action:  "secret.delete",
		Actor:   actor,
		Subject: repoID,
		Detail:  "repository deleted",
	})
}

// DeleteRepo forgets every secret a repository had. RecordRepoDelete has already
// recorded the deletion, and the rows go only once the content is gone, so a
// removal that fails leaves a repository that can still be read against them.
func (s *Store) DeleteRepo(repoID string) error {
	_, err := s.db.Exec(`DELETE FROM secrets WHERE repo_id = ?`, repoID)
	return err
}

func (s *Store) audit(r audit.Record) error { return audit.Append(s.AuditPath, r) }

// aad binds a sealed value to one repository, one name and one version, so a row
// copied to another name, or replayed as an older version, does not decrypt.
func aad(repoID, name string, version int) []byte {
	return []byte(repoID + "\x00" + name + "\x00" + strconv.Itoa(version))
}

// seal encrypts a value for one row. The first byte names the format so a future
// key or cipher can be recognised without a schema change.
func seal(key, additional, plaintext []byte) ([]byte, error) {
	gcm, err := aead(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 1+gcm.NonceSize(), 1+gcm.NonceSize()+len(plaintext)+gcm.Overhead())
	out[0] = formatVersion
	nonce := out[1:]
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(out, nonce, plaintext, additional), nil
}

// unseal decrypts one value, reporting a key that does not match rather than a
// generic authentication failure: a restored database with a newly generated key
// is the likely cause, and the message should say so.
func (s *Store) unseal(sealed []byte, additional []byte) (string, error) {
	if len(sealed) < 1 || sealed[0] != formatVersion {
		return "", errors.New("the stored value is not in a format this instance understands")
	}
	gcm, err := aead(s.key)
	if err != nil {
		return "", err
	}
	body := sealed[1:]
	if len(body) < gcm.NonceSize() {
		return "", errors.New("the stored value is truncated")
	}
	nonce, ciphertext := body[:gcm.NonceSize()], body[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, additional)
	if err != nil {
		return "", fmt.Errorf("the value cannot be decrypted with this instance's key; "+
			"the key in %s is not the one it was sealed with", s.KeyPath)
	}
	return string(plain), nil
}

func aead(key []byte) (cipher.AEAD, error) {
	if len(key) != KeyBytes {
		return nil, fmt.Errorf("secret key is %d bytes, expected %d", len(key), KeyBytes)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// loadKey reads the key file, creating it the first time. Creation is exclusive:
// two instances starting against the same directory must agree on one key, not
// overwrite each other's.
func loadKey(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, secure.FileMode)
	if err == nil {
		key := make([]byte, KeyBytes)
		if _, err := io.ReadFull(rand.Reader, key); err != nil {
			f.Close()
			return nil, err
		}
		if _, err := f.Write(key); err != nil {
			f.Close()
			// A half-written key file would fail the next start in a way that looks
			// like a restore problem, so it is removed rather than left behind.
			os.Remove(path)
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
		if _, err := secure.HardenFile(path); err != nil {
			return nil, err
		}
		return key, nil
	}
	if !os.IsExist(err) {
		return nil, err
	}
	key, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(key) != KeyBytes {
		return nil, fmt.Errorf("%s holds %d bytes; a secret key is %d bytes. Restore the original key, "+
			"or the values it sealed cannot be read", path, len(key), KeyBytes)
	}
	return key, nil
}

func unix(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0).UTC()
}

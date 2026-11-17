// Package sshsession holds the one-use tokens that carry an authenticated SSH
// key from sshd to `vole serve`.
//
// The front door authenticates with the system sshd, which runs
// `vole ssh-authorized-keys` while it is still deciding whether to let the key
// in. That command is the only place that can read the roster and the run
// credentials on this path, and it is not the process that may serve a request.
// So it mints a capability: a random token, a row describing whose session it
// is, and sixty seconds in which it must be spent. The forced command
// `vole ssh-exec` presents the token, and `vole serve` consumes it — once.
//
// Only the token's hash is stored. The row records the account, the credential
// fingerprint when the key was a job's, the client endpoint the token was minted
// for, and the expiry; the token itself exists on one command line and in one
// request.
package sshsession

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

const (
	// Lifetime bounds a token: minted while sshd authenticates, spent by the
	// forced command that follows within the same handshake. A minute absorbs a
	// slow connection without leaving a usable capability behind.
	Lifetime = 60 * time.Second
	// tokenBytes is the capability's size. It is a bearer value that only has to
	// survive one handshake, and 256 bits is past guessing.
	tokenBytes = 32
)

// Token is what a session token says about the session it opens. It is the row
// without the secret.
type Token struct {
	// Account is the Vole account the key resolved to.
	Account string
	// Credential is the fingerprint of the run credential the key was, when the
	// key was one. Empty means the key is the account's own.
	Credential string
	// Key is the fingerprint sshd authenticated. It travels with the session so
	// the service reports the same identity detail the built-in listener reports:
	// the hook environment, the audit detail, and the run-credential lookup all
	// key off it.
	Key string
	// Repo and RunID scope a credential session to the job it was minted for.
	Repo  string
	RunID string
	// Client is the connection the token was minted for, canonicalized by
	// NormalizeClient. A token presented from anywhere else is refused: the value
	// is visible in the forced command's argv, and another local user reading
	// /proc must not be able to spend it.
	Client string
	// Expires is when the token stops working.
	Expires time.Time
}

// Store is the token table. It lives in the instance database, beside the roster
// it answers for, so a backup does not grow a file to forget.
type Store struct {
	db *sql.DB
}

// Open prepares the token table. It is idempotent, so the service and the
// authentication command can both open the same file.
func Open(path string) (*Store, error) {
	dsn := path + "?_busy_timeout=5000&_journal_mode=WAL&_txlock=immediate"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("sshsession: %w", err)
	}
	db.SetMaxOpenConns(2)
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS ssh_sessions (
  token_hash TEXT PRIMARY KEY,
  account    TEXT NOT NULL,
  credential TEXT NOT NULL DEFAULT '',
  key_fp     TEXT NOT NULL DEFAULT '',
  repo       TEXT NOT NULL DEFAULT '',
  run_id     TEXT NOT NULL DEFAULT '',
  client     TEXT NOT NULL,
  expires    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS ssh_sessions_expires ON ssh_sessions(expires);`); err != nil {
		db.Close()
		return nil, fmt.Errorf("sshsession: create token table: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Mint records a token for t and returns it. The expiry is this package's
// decision, not the caller's, and the client endpoint is required: a token that
// is not bound to the connection that asked for it is a token any local process
// could spend.
//
// Expired rows are dropped in the same transaction, so the table stays bounded
// by the tokens minted in the last minute rather than by every key ever offered.
func (s *Store) Mint(t Token, now time.Time) (string, error) {
	if t.Account == "" {
		return "", errors.New("sshsession: a token needs an account")
	}
	client, err := NormalizeClient(t.Client)
	if err != nil {
		return "", err
	}
	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sshsession: generate a token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := now.Add(Lifetime)

	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM ssh_sessions WHERE expires <= ?`, now.Unix()); err != nil {
		return "", fmt.Errorf("sshsession: drop expired tokens: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO ssh_sessions
		(token_hash, account, credential, key_fp, repo, run_id, client, expires)
		VALUES (?,?,?,?,?,?,?,?)`,
		hash(token), t.Account, t.Credential, t.Key, t.Repo, t.RunID, client, expires.Unix()); err != nil {
		return "", fmt.Errorf("sshsession: store token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

// Consume resolves a token once. It reports nil when the token is unknown, has
// expired, or was minted for a different client endpoint — one answer for every
// way a token can fail to be a session.
//
// The row is deleted whichever way it goes. A token that was presented at all is
// spent: the only party that can know the value is the connection it was minted
// for, so a wrong endpoint means the capability has leaked, and leaving it alive
// for the rest of its minute would let whoever has it keep trying.
func (s *Store) Consume(token, client string, now time.Time) (*Token, error) {
	if token == "" {
		return nil, nil
	}
	want, err := NormalizeClient(client)
	if err != nil {
		// A request whose connection cannot be read is not the connection the
		// token was minted for.
		want = ""
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var t Token
	var gotClient string
	var expires int64
	err = tx.QueryRow(`SELECT account, credential, key_fp, repo, run_id, client, expires
		FROM ssh_sessions WHERE token_hash = ?`, hash(token)).
		Scan(&t.Account, &t.Credential, &t.Key, &t.Repo, &t.RunID, &gotClient, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sshsession: read token: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM ssh_sessions WHERE token_hash = ?`, hash(token)); err != nil {
		return nil, fmt.Errorf("sshsession: spend token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	t.Client, t.Expires = gotClient, time.Unix(expires, 0).UTC()
	if !t.Expires.After(now) || want == "" || gotClient != want {
		return nil, nil
	}
	return &t, nil
}

// Prune drops expired tokens. Mint already does this on every write, so this is
// for the service's ticker: an instance nobody authenticates against should not
// keep rows forever either.
func (s *Store) Prune(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM ssh_sessions WHERE expires <= ?`, now.Unix())
	if err != nil {
		return 0, fmt.Errorf("sshsession: prune tokens: %w", err)
	}
	return res.RowsAffected()
}

// NormalizeClient canonicalizes the connection a token is bound to. sshd's %C
// token and the SSH_CONNECTION environment variable describe the same TCP
// connection with the same four values, but not in the same order: on OpenSSH
// 9.6p1, %C expands to "server address, server port, client address, client
// port" while SSH_CONNECTION is "client address, client port, server address,
// server port" — and sshd_config(5) describes %C the second way, which the
// binary does not do. Sorting makes the binding depend on the values, which
// identify the connection, rather than on an order that is neither documented
// consistently nor stable.
//
// Four values are required, and a caller that cannot produce them gets a refusal
// rather than a weaker check.
func NormalizeClient(s string) (string, error) {
	fields := strings.Fields(s)
	if len(fields) != 4 {
		return "", fmt.Errorf("sshsession: %q is not a connection's four endpoints", s)
	}
	sorted := append([]string(nil), fields...)
	sort.Strings(sorted)
	return strings.Join(sorted, " "), nil
}

func hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

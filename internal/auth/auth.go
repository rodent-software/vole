// Package auth stores users, personal access tokens and web sessions.
//
// Tokens are hashed with SHA-256 rather than a slow KDF on purpose: they are
// 256-bit random values we generate, so there is no low-entropy secret to grind
// and a fast hash keeps git-over-HTTP authentication cheap. Passwords are the
// opposite and use PBKDF2-SHA256.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	pwIterations = 600_000
	tokenPrefix  = "vole_"
)

var (
	ErrNotFound  = errors.New("auth: not found")
	ErrBadCreds  = errors.New("auth: invalid credentials")
	ErrDisabled  = errors.New("auth: account disabled")
	ErrDuplicate = errors.New("auth: already exists")
)

type User struct {
	ID       string
	Username string
	Created  time.Time
	Disabled bool
}

type Token struct {
	ID       string
	UserID   string
	Name     string
	Scope    string
	Created  time.Time
	Expires  *time.Time
	LastUsed *time.Time
}

type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS users (
  id       TEXT PRIMARY KEY,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  pw_salt  BLOB NOT NULL,
  pw_hash  BLOB NOT NULL,
  pw_iter  INTEGER NOT NULL,
  created  INTEGER NOT NULL,
  disabled INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS tokens (
  id        TEXT PRIMARY KEY,
  user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name      TEXT NOT NULL,
  hash      BLOB NOT NULL UNIQUE,
  scope     TEXT NOT NULL,
  created   INTEGER NOT NULL,
  expires   INTEGER,
  last_used INTEGER
);
CREATE TABLE IF NOT EXISTS sessions (
  id      TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created INTEGER NOT NULL,
  expires INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_expires ON sessions(expires);
`)
	return err
}

// ---------- users ----------

func ValidateUsername(u string) error {
	if len(u) < 2 || len(u) > 32 {
		return fmt.Errorf("username must be 2-32 characters")
	}
	for _, r := range u {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return fmt.Errorf("username may only contain lowercase letters, digits, dash and underscore")
	}
	return nil
}

func hashPassword(pw string) (salt, hash []byte, iter int, err error) {
	salt = make([]byte, 16)
	if _, err = rand.Read(salt); err != nil {
		return nil, nil, 0, err
	}
	hash, err = pbkdf2.Key(sha256.New, pw, salt, pwIterations, 32)
	if err != nil {
		return nil, nil, 0, err
	}
	return salt, hash, pwIterations, nil
}

func (s *Store) CreateUser(username, password string) (*User, error) {
	if err := ValidateUsername(username); err != nil {
		return nil, err
	}
	if len(password) < 8 {
		return nil, fmt.Errorf("password must be at least 8 characters")
	}
	salt, hash, iter, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	id, err := newID()
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	if _, err := s.db.Exec(
		`INSERT INTO users(id, username, pw_salt, pw_hash, pw_iter, created) VALUES(?,?,?,?,?,?)`,
		id, username, salt, hash, iter, now); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, fmt.Errorf("%w: user %q", ErrDuplicate, username)
		}
		return nil, err
	}
	return &User{ID: id, Username: username, Created: time.Unix(now, 0).UTC()}, nil
}

func (s *Store) SetPassword(userID, password string) error {
	if len(password) < 8 {
		return fmt.Errorf("password must be at least 8 characters")
	}
	salt, hash, iter, err := hashPassword(password)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE users SET pw_salt=?, pw_hash=?, pw_iter=? WHERE id=?`, salt, hash, iter, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Authenticate verifies a username and password. It always runs the KDF, so a
// missing user and a wrong password take the same time.
func (s *Store) Authenticate(username, password string) (*User, error) {
	var u User
	var salt, hash []byte
	var iter int
	var created int64
	var disabled int
	err := s.db.QueryRow(`SELECT id, username, pw_salt, pw_hash, pw_iter, created, disabled FROM users WHERE username=?`,
		username).Scan(&u.ID, &u.Username, &salt, &hash, &iter, &created, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		// Burn equivalent CPU so absence is not distinguishable by timing.
		_, _, _, _ = hashPassword(password)
		return nil, ErrBadCreds
	}
	if err != nil {
		return nil, err
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, 32)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(got, hash) != 1 {
		return nil, ErrBadCreds
	}
	if disabled != 0 {
		return nil, ErrDisabled
	}
	u.Created = time.Unix(created, 0).UTC()
	return &u, nil
}

func (s *Store) UserByName(username string) (*User, error) {
	return s.userWhere(`WHERE username=?`, username)
}

func (s *Store) UserByID(id string) (*User, error) {
	return s.userWhere(`WHERE id=?`, id)
}

func (s *Store) userWhere(where string, arg any) (*User, error) {
	var u User
	var created int64
	var disabled int
	err := s.db.QueryRow(`SELECT id, username, created, disabled FROM users `+where, arg).
		Scan(&u.ID, &u.Username, &created, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.Created = time.Unix(created, 0).UTC()
	u.Disabled = disabled != 0
	return &u, nil
}

func (s *Store) ListUsers() ([]*User, error) {
	rows, err := s.db.Query(`SELECT id, username, created, disabled FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		var u User
		var created int64
		var disabled int
		if err := rows.Scan(&u.ID, &u.Username, &created, &disabled); err != nil {
			return nil, err
		}
		u.Created = time.Unix(created, 0).UTC()
		u.Disabled = disabled != 0
		out = append(out, &u)
	}
	return out, rows.Err()
}

func (s *Store) CountUsers() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// ---------- tokens ----------

func hashToken(t string) []byte {
	sum := sha256.Sum256([]byte(t))
	return sum[:]
}

// CreateToken returns the plaintext token exactly once; only its hash is stored.
func (s *Store) CreateToken(userID, name, scope string, ttl time.Duration) (string, *Token, error) {
	if scope != "read" && scope != "write" {
		return "", nil, fmt.Errorf("token scope must be read or write")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	plain := tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	id, err := newID()
	if err != nil {
		return "", nil, err
	}
	now := time.Now().UTC()
	var expires any
	var expPtr *time.Time
	if ttl > 0 {
		e := now.Add(ttl)
		expires, expPtr = e.Unix(), &e
	}
	if _, err := s.db.Exec(
		`INSERT INTO tokens(id, user_id, name, hash, scope, created, expires) VALUES(?,?,?,?,?,?,?)`,
		id, userID, name, hashToken(plain), scope, now.Unix(), expires); err != nil {
		return "", nil, err
	}
	return plain, &Token{ID: id, UserID: userID, Name: name, Scope: scope, Created: now, Expires: expPtr}, nil
}

// AuthenticateToken resolves a bearer token to its user. Expired tokens are
// rejected rather than deleted on read.
func (s *Store) AuthenticateToken(plain string) (*User, *Token, error) {
	if !strings.HasPrefix(plain, tokenPrefix) {
		return nil, nil, ErrBadCreds
	}
	var t Token
	var created int64
	var expires, lastUsed sql.NullInt64
	err := s.db.QueryRow(
		`SELECT id, user_id, name, scope, created, expires, last_used FROM tokens WHERE hash=?`,
		hashToken(plain)).Scan(&t.ID, &t.UserID, &t.Name, &t.Scope, &created, &expires, &lastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrBadCreds
	}
	if err != nil {
		return nil, nil, err
	}
	t.Created = time.Unix(created, 0).UTC()
	if expires.Valid {
		e := time.Unix(expires.Int64, 0).UTC()
		t.Expires = &e
		if time.Now().UTC().After(e) {
			return nil, nil, ErrBadCreds
		}
	}
	if lastUsed.Valid {
		l := time.Unix(lastUsed.Int64, 0).UTC()
		t.LastUsed = &l
	}
	u, err := s.UserByID(t.UserID)
	if err != nil {
		return nil, nil, ErrBadCreds
	}
	if u.Disabled {
		return nil, nil, ErrDisabled
	}
	// Best-effort touch; failure here must not fail authentication.
	_, _ = s.db.Exec(`UPDATE tokens SET last_used=? WHERE id=?`, time.Now().Unix(), t.ID)
	return u, &t, nil
}

func (s *Store) ListTokens(userID string) ([]*Token, error) {
	rows, err := s.db.Query(`SELECT id, user_id, name, scope, created, expires, last_used FROM tokens WHERE user_id=? ORDER BY created DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Token
	for rows.Next() {
		var t Token
		var created int64
		var expires, lastUsed sql.NullInt64
		if err := rows.Scan(&t.ID, &t.UserID, &t.Name, &t.Scope, &created, &expires, &lastUsed); err != nil {
			return nil, err
		}
		t.Created = time.Unix(created, 0).UTC()
		if expires.Valid {
			e := time.Unix(expires.Int64, 0).UTC()
			t.Expires = &e
		}
		if lastUsed.Valid {
			l := time.Unix(lastUsed.Int64, 0).UTC()
			t.LastUsed = &l
		}
		out = append(out, &t)
	}
	return out, rows.Err()
}

func (s *Store) RevokeToken(userID, tokenID string) error {
	res, err := s.db.Exec(`DELETE FROM tokens WHERE id=? AND user_id=?`, tokenID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- sessions ----------

func (s *Store) CreateSession(userID string, ttl time.Duration) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	sid := hex.EncodeToString(raw)
	now := time.Now().UTC()
	if _, err := s.db.Exec(`INSERT INTO sessions(id, user_id, created, expires) VALUES(?,?,?,?)`,
		sid, userID, now.Unix(), now.Add(ttl).Unix()); err != nil {
		return "", err
	}
	return sid, nil
}

func (s *Store) SessionUser(sid string) (*User, error) {
	if sid == "" {
		return nil, ErrNotFound
	}
	var userID string
	var expires int64
	err := s.db.QueryRow(`SELECT user_id, expires FROM sessions WHERE id=?`, sid).Scan(&userID, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if time.Now().UTC().Unix() > expires {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE id=?`, sid)
		return nil, ErrNotFound
	}
	return s.UserByID(userID)
}

func (s *Store) DeleteSession(sid string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id=?`, sid)
	return err
}

// PruneSessions drops expired rows; call at startup.
func (s *Store) PruneSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires < ?`, time.Now().Unix())
	return err
}

func newID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

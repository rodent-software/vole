// Package session stores browser login sessions in the instance database.
//
// A session is an opaque random token held in a cookie. The database stores only
// the token's hash, so a copy of instance.db cannot be replayed as a login. Sessions
// carry the account name and the passkey that created them: revoking that passkey
// deletes exactly the sessions it authorized, and retiring the account deletes
// all of them.
//
// The table lives beside the roster in instance.db. That is what makes the
// lifecycle rules enforceable with foreign keys and one transaction instead of
// a cleanup routine that can drift. The trade-off is write traffic, so last_seen
// is updated coarsely rather than on every request.
package session

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"
	"unicode/utf8"

	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/sqlstore"
)

const (
	// DefaultIdle ends a session that has not been used for this long.
	DefaultIdle = 12 * time.Hour
	// DefaultAbsolute ends a session regardless of activity.
	DefaultAbsolute = 30 * 24 * time.Hour
	// LastSeenEvery is how often a request may write last_seen. Updating on every
	// request would turn a read-mostly roster database into a write-hot one.
	LastSeenEvery = 5 * time.Minute

	tokenBytes = 32
	// maxTokenBytes bounds a submitted cookie value. A token is exactly 43 base64
	// characters; the margin is for a future longer token, not for a client, and
	// anything past it is refused before it is hashed or looked up.
	maxTokenBytes = 64
	// maxUserAgentBytes bounds the stored User-Agent. It is client-supplied and
	// shown to an operator on the account page, so it is a display field with a
	// length an attacker chooses unless it is cut.
	maxUserAgentBytes = 256
)

var (
	// ErrNoSession is returned for missing, expired, retired and revoked
	// sessions alike. The web treats them all as "log in again".
	ErrNoSession = errors.New("session: no valid session")
	// ErrNoAccount is returned when a session is created for an account that is
	// missing or retired.
	ErrNoAccount = errors.New("session: account is not active")
	// ErrCredentialMismatch is returned when a session names a passkey that
	// belongs to another account.
	ErrCredentialMismatch = errors.New("session: passkey does not belong to the account")
)

type Session struct {
	// Token is set only by Create. Lookup never returns the plaintext token,
	// because the database does not have it.
	Token string
	// CSRF is derived from Token, so it needs no column of its own and changes
	// whenever the session does. It is safe to put in a form; the cookie stays
	// HttpOnly.
	CSRF string
	// ID is the stored token hash, a non-secret row identifier used to mark the
	// current session and revoke one chosen session. It cannot be replayed as a
	// cookie, because Lookup hashes the cookie value before comparing it.
	ID           string
	Name         string
	CredentialID []byte
	Created      time.Time
	LastSeen     time.Time
	Expires      time.Time
	UserAgent    string
}

type Store struct {
	// Idle and Absolute are the expiry policy. Zero means the default.
	Idle     time.Duration
	Absolute time.Duration
	// Now is injectable so expiry tests do not sleep.
	Now func() time.Time
	// AuditPath receives one line per session creation and revocation. A session
	// is a credential, so a creation or revocation that cannot be recorded is
	// refused rather than performed silently.
	AuditPath string

	db   *sql.DB
	path string
}

// Open opens the session table in an existing instance.db. The schema is created
// with the roster by identity.Init or identity.Open, so a missing database is a
// configuration error rather than something this package creates silently.
func Open(path string) (*Store, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("session: %s is missing; run vole admin init", path)
	}
	db, err := sqlstore.Open(path, sqlstore.Options{MaxConns: 2, ForeignKeys: true})
	if err != nil {
		return nil, fmt.Errorf("session: %w", err)
	}
	// A clear failure here means an operator opened an old database without
	// running the schema upgrade (identity.Open does that on every start).
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM sessions`).Scan(&n); err != nil {
		db.Close()
		return nil, fmt.Errorf("session: %s has no session table; start the server or run vole admin init: %w", path, err)
	}
	return &Store{db: db, path: path, Idle: DefaultIdle, Absolute: DefaultAbsolute}, nil
}

func (s *Store) Close() error { return s.db.Close() }
func (s *Store) Path() string { return s.path }

// Create issues a fresh session token for an active account. credentialID may
// be nil for a session that was not created by a passkey (a future SSH-assisted
// login, for example); a non-nil id ties the session's life to that passkey.
func (s *Store) Create(name string, credentialID []byte, userAgent string) (*Session, error) {
	if name == "" {
		return nil, ErrNoAccount
	}
	if len(credentialID) > 0 {
		var owner string
		err := s.db.QueryRow(`SELECT user_name FROM user_credentials WHERE credential_id=?`, credentialIDDB(credentialID)).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrCredentialMismatch
		}
		if err != nil {
			return nil, fmt.Errorf("session: read passkey: %w", err)
		}
		if owner != name {
			return nil, ErrCredentialMismatch
		}
	}
	token, err := newToken()
	if err != nil {
		return nil, err
	}
	userAgent = truncateBytes(userAgent, maxUserAgentBytes)
	now := s.now()
	expires := now.Add(s.absolute())
	tokenHash := hashToken(token)
	sess := &Session{
		Token:        token,
		CSRF:         csrfToken(token),
		ID:           tokenHash,
		Name:         name,
		CredentialID: credentialID,
		Created:      now,
		LastSeen:     now,
		Expires:      expires,
		UserAgent:    userAgent,
	}
	// Recorded before the row exists: a session that cannot be recorded is not
	// issued, because a login nobody can account for is the one thing an audit
	// log exists to prevent.
	if err := s.audit("session.create", name, credentialDetail(credentialID)); err != nil {
		return nil, err
	}
	// INSERT ... SELECT checks the account's status in the same statement that
	// writes the row. A retire racing this create cannot leave a usable session
	// behind, and Lookup checks status again on every request anyway.
	res, err := s.db.Exec(`INSERT INTO sessions(token_hash, user_name, credential_id, created, last_seen, expires, user_agent)
SELECT ?, name, ?, ?, ?, ?, ? FROM users WHERE name=? AND status='active'`,
		tokenHash, nullableCredentialID(credentialID),
		now.Unix(), now.Unix(), expires.Unix(), userAgent, name)
	if err != nil {
		return nil, fmt.Errorf("session: create: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, ErrNoAccount
	}
	// Expired rows are cheap to remove and would otherwise accumulate forever on
	// an instance nobody logs out of.
	_, _ = s.DeleteExpired(now)
	return sess, nil
}

// Lookup resolves a cookie token to an active session. It enforces absolute
// expiry, idle expiry and account retirement, and updates last_seen at most once
// per LastSeenEvery.
func (s *Store) Lookup(token string) (*Session, error) {
	token = trimToken(token)
	if !validToken(token) {
		return nil, ErrNoSession
	}
	now := s.now()
	tokenHash := hashToken(token)
	var (
		sess         Session
		credentialID sql.NullString
		status       string
		created      int64
		lastSeen     int64
		expires      int64
	)
	err := s.db.QueryRow(`
SELECT s.user_name, s.credential_id, s.created, s.last_seen, s.expires, s.user_agent, u.status
FROM sessions s JOIN users u ON u.name = s.user_name
WHERE s.token_hash = ?`, tokenHash).
		Scan(&sess.Name, &credentialID, &created, &lastSeen, &expires, &sess.UserAgent, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNoSession
	}
	if err != nil {
		return nil, fmt.Errorf("session: lookup: %w", err)
	}
	sess.CSRF = csrfToken(token)
	sess.ID = tokenHash
	sess.Created = time.Unix(created, 0).UTC()
	sess.LastSeen = time.Unix(lastSeen, 0).UTC()
	sess.Expires = time.Unix(expires, 0).UTC()
	if credentialID.Valid {
		raw, err := base64.RawURLEncoding.DecodeString(credentialID.String)
		if err != nil {
			return nil, fmt.Errorf("session: stored credential id: %w", err)
		}
		sess.CredentialID = raw
	}
	if status != "active" || !now.Before(sess.Expires) || now.Sub(sess.LastSeen) > s.idle() {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash)
		return nil, ErrNoSession
	}
	if now.Sub(sess.LastSeen) >= LastSeenEvery {
		if _, err := s.db.Exec(`UPDATE sessions SET last_seen=? WHERE token_hash=?`, now.Unix(), tokenHash); err == nil {
			sess.LastSeen = now
		}
	}
	return &sess, nil
}

// Revoke deletes one session. It is idempotent: logging out twice is not an
// error, and an unknown token reveals nothing.
func (s *Store) Revoke(token string) error {
	token = trimToken(token)
	if !validToken(token) {
		return nil
	}
	var name string
	err := s.db.QueryRow(`SELECT user_name FROM sessions WHERE token_hash=?`, hashToken(token)).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("session: revoke: %w", err)
	}
	if err := s.audit("session.revoke", name, ""); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash=?`, hashToken(token)); err != nil {
		return fmt.Errorf("session: revoke: %w", err)
	}
	return nil
}

// RevokeSession deletes one session by its non-secret row id, scoped to the
// account that owns it. A stale or foreign id is an idempotent no-op, so another
// account's session id reveals nothing and cannot be revoked through this call.
func (s *Store) RevokeSession(name, sessionID string) error {
	if name == "" || sessionID == "" {
		return nil
	}
	var owner string
	err := s.db.QueryRow(`SELECT user_name FROM sessions WHERE token_hash=? AND user_name=?`,
		sessionID, name).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("session: revoke session: %w", err)
	}
	if err := s.audit("session.revoke", name, ""); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash=? AND user_name=?`,
		sessionID, name); err != nil {
		return fmt.Errorf("session: revoke session: %w", err)
	}
	return nil
}

// RevokeOtherSessions deletes every session for an account except the one the
// caller is currently using. The kept id is required so a missing current
// session cannot silently sign the account out everywhere.
func (s *Store) RevokeOtherSessions(name, keepID string) (int64, error) {
	if name == "" {
		return 0, nil
	}
	if keepID == "" {
		return 0, errors.New("session: current session id is required")
	}
	var n int64
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE user_name=? AND token_hash<>?`,
		name, keepID).Scan(&n); err != nil {
		return 0, fmt.Errorf("session: count other sessions: %w", err)
	}
	if n > 0 {
		if err := s.audit("session.revoke-others", name, fmt.Sprintf("%d session(s)", n)); err != nil {
			return 0, err
		}
	}
	res, err := s.db.Exec(`DELETE FROM sessions WHERE user_name=? AND token_hash<>?`, name, keepID)
	if err != nil {
		return 0, fmt.Errorf("session: revoke other sessions: %w", err)
	}
	gone, _ := res.RowsAffected()
	return gone, nil
}

// RevokeAccount deletes every session for an account, for the operator command
// and as a backstop after restoring an old database.
func (s *Store) RevokeAccount(name string) (int64, error) {
	var n int64
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE user_name=?`, name).Scan(&n)
	if n > 0 {
		if err := s.audit("session.revoke-account", name, fmt.Sprintf("%d session(s)", n)); err != nil {
			return 0, err
		}
	}
	res, err := s.db.Exec(`DELETE FROM sessions WHERE user_name=?`, name)
	if err != nil {
		return 0, fmt.Errorf("session: revoke account: %w", err)
	}
	gone, _ := res.RowsAffected()
	return gone, nil
}

// RevokeAll deletes every session on the instance. It is the recovery step after
// restoring an old instance.db, where the restored rows would otherwise still name
// sessions whose cookies may exist.
func (s *Store) RevokeAll() (int64, error) {
	var n int64
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n)
	if n > 0 {
		if err := s.audit("session.revoke-all", "", fmt.Sprintf("%d session(s)", n)); err != nil {
			return 0, err
		}
	}
	res, err := s.db.Exec(`DELETE FROM sessions`)
	if err != nil {
		return 0, fmt.Errorf("session: revoke all: %w", err)
	}
	gone, _ := res.RowsAffected()
	return gone, nil
}

// RevokeCredential deletes the sessions created by one passkey. Removing the
// passkey itself cascades, but an explicit revoke is useful before rotating one.
func (s *Store) RevokeCredential(credentialID []byte) (int64, error) {
	if len(credentialID) == 0 {
		return 0, nil
	}
	var name string
	_ = s.db.QueryRow(`SELECT user_name FROM user_credentials WHERE credential_id=?`, credentialIDDB(credentialID)).Scan(&name)
	var n int64
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE credential_id=?`, credentialIDDB(credentialID)).Scan(&n)
	if n > 0 {
		if err := s.audit("session.revoke-credential", name, credentialDetail(credentialID)); err != nil {
			return 0, err
		}
	}
	res, err := s.db.Exec(`DELETE FROM sessions WHERE credential_id=?`, credentialIDDB(credentialID))
	if err != nil {
		return 0, fmt.Errorf("session: revoke passkey sessions: %w", err)
	}
	gone, _ := res.RowsAffected()
	return gone, nil
}

// List returns an account's sessions, newest first. Expired rows are removed by
// Create and Lookup; this is an operator view, not an authorization check.
func (s *Store) List(name string) ([]Session, error) {
	rows, err := s.db.Query(`
SELECT token_hash, user_name, credential_id, created, last_seen, expires, user_agent
FROM sessions WHERE user_name=? ORDER BY created DESC`, name)
	if err != nil {
		return nil, fmt.Errorf("session: list: %w", err)
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var (
			sess         Session
			credentialID sql.NullString
			created      int64
			lastSeen     int64
			expires      int64
		)
		if err := rows.Scan(&sess.ID, &sess.Name, &credentialID, &created, &lastSeen, &expires, &sess.UserAgent); err != nil {
			return nil, fmt.Errorf("session: list: %w", err)
		}
		sess.Created = time.Unix(created, 0).UTC()
		sess.LastSeen = time.Unix(lastSeen, 0).UTC()
		sess.Expires = time.Unix(expires, 0).UTC()
		if credentialID.Valid {
			raw, err := base64.RawURLEncoding.DecodeString(credentialID.String)
			if err == nil {
				sess.CredentialID = raw
			}
		}
		out = append(out, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteExpired removes rows whose absolute lifetime has run out.
func (s *Store) DeleteExpired(now time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM sessions WHERE expires <= ?`, now.Unix())
	if err != nil {
		return 0, fmt.Errorf("session: delete expired: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Store) idle() time.Duration {
	if s.Idle <= 0 {
		return DefaultIdle
	}
	return s.Idle
}

func (s *Store) absolute() time.Duration {
	if s.Absolute <= 0 {
		return DefaultAbsolute
	}
	return s.Absolute
}

func newToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("session: token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// csrfToken is a one-way function of the session token. It cannot be used to
// recover the cookie value, and it changes when the session is replaced.
func csrfToken(token string) string {
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = mac.Write([]byte("vole-csrf"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func nullableCredentialID(id []byte) any {
	if len(id) == 0 {
		return nil
	}
	return credentialIDDB(id)
}

func credentialIDDB(id []byte) string { return base64.RawURLEncoding.EncodeToString(id) }

func credentialDetail(id []byte) string {
	if len(id) == 0 {
		return ""
	}
	return credentialIDDB(id)
}

// validToken reports whether a cookie value could be a session token at all. The
// length check is the point: a value that is not the shape this store issues is
// rejected before it is hashed or queried, so an oversized cookie cannot make the
// server work for it.
func validToken(token string) bool {
	if token == "" || len(token) > maxTokenBytes {
		return false
	}
	for i := 0; i < len(token); i++ {
		c := token[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

// truncateBytes cuts s to at most n bytes without splitting a rune.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func trimToken(s string) string {
	// Cookie values are already opaque; trimming guards against a stray newline
	// in a hand-written test or CLI call, not against a valid token.
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}

func (s *Store) audit(action, account, detail string) error {
	return audit.Append(s.AuditPath, audit.Record{
		Action: action,
		Actor:  account,
		Detail: detail,
	})
}

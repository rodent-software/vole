package session

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/forge/identity"
	"golang.org/x/crypto/ssh"
)

type fixture struct {
	ident *identity.Store
	store *Store
	now   time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "users.db")
	if err := identity.Init(path); err != nil {
		t.Fatal(err)
	}
	ident, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ident.Close() })
	store, err := Open(path)
	if err != nil {
		ident.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	f := &fixture{ident: ident, store: store, now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
	store.Now = func() time.Time { return f.now }
	store.AuditPath = filepath.Join(filepath.Dir(path), "audit.log")
	ident.AuditPath = store.AuditPath
	return f
}

func (f *fixture) account(t *testing.T, name string) *identity.Account {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.ident.Create(name, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), "test")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (f *fixture) credential(t *testing.T, a *identity.Account) identity.Credential {
	t.Helper()
	id := make([]byte, 20)
	pub := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(pub); err != nil {
		t.Fatal(err)
	}
	cred := identity.Credential{ID: id, PublicKey: pub, Label: "laptop"}
	if err := f.ident.AddCredential(a.Name, cred, "test"); err != nil {
		t.Fatal(err)
	}
	return cred
}

func TestCreateLookupAndRevoke(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.account(t, "alice")
	sess, err := f.store.Create(a.Name, nil, "test-agent")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Token == "" || !sess.Expires.Equal(f.now.Add(DefaultAbsolute)) {
		t.Fatalf("created session = %+v", sess)
	}
	// The plaintext token must not be in the database.
	var plain int
	if err := f.store.db.QueryRow(`SELECT count(*) FROM sessions WHERE token_hash=?`, sess.Token).Scan(&plain); err != nil {
		t.Fatal(err)
	}
	if plain != 0 {
		t.Fatal("the plaintext session token was stored")
	}
	got, err := f.store.Lookup(sess.Token)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != a.Name || got.UserAgent != "test-agent" || got.Token != "" {
		t.Fatalf("lookup = %+v", got)
	}
	if _, err := f.store.Lookup("not-a-token"); !errors.Is(err, ErrNoSession) {
		t.Fatalf("unknown token = %v, want ErrNoSession", err)
	}
	if err := f.store.Revoke(sess.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Lookup(sess.Token); !errors.Is(err, ErrNoSession) {
		t.Fatalf("revoked token still works: %v", err)
	}
	if err := f.store.Revoke(sess.Token); err != nil {
		t.Fatalf("revoking twice = %v", err)
	}
}

func TestIdleExpiryAndSlidingUse(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.store.Idle = time.Hour
	f.store.Absolute = 24 * time.Hour
	a := f.account(t, "alice")
	sess, err := f.store.Create(a.Name, nil, "agent")
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(50 * time.Minute)
	if _, err := f.store.Lookup(sess.Token); err != nil {
		t.Fatalf("session expired before the idle limit: %v", err)
	}
	// The lookup refreshed the idle clock; another 50 minutes is still inside it.
	f.now = f.now.Add(50 * time.Minute)
	if _, err := f.store.Lookup(sess.Token); err != nil {
		t.Fatalf("session expired despite recent use: %v", err)
	}
	f.now = f.now.Add(61 * time.Minute)
	if _, err := f.store.Lookup(sess.Token); !errors.Is(err, ErrNoSession) {
		t.Fatalf("idle session survived: %v", err)
	}
}

func TestAbsoluteExpiry(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.store.Idle = 100 * time.Hour
	f.store.Absolute = 2 * time.Hour
	a := f.account(t, "alice")
	sess, err := f.store.Create(a.Name, nil, "agent")
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2*time.Hour + time.Second)
	if _, err := f.store.Lookup(sess.Token); !errors.Is(err, ErrNoSession) {
		t.Fatalf("expired session survived: %v", err)
	}
}

func TestLastSeenIsWrittenCoarsely(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.account(t, "alice")
	sess, err := f.store.Create(a.Name, nil, "agent")
	if err != nil {
		t.Fatal(err)
	}
	first := f.now.Unix()
	f.now = f.now.Add(LastSeenEvery + time.Minute)
	if _, err := f.store.Lookup(sess.Token); err != nil {
		t.Fatal(err)
	}
	var seen int64
	if err := f.store.db.QueryRow(`SELECT last_seen FROM sessions WHERE user_name=?`, a.Name).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if seen != f.now.Unix() || seen == first {
		t.Fatalf("last_seen = %d, want coarse update to %d", seen, f.now.Unix())
	}
	// A request inside the interval must not write again.
	f.now = f.now.Add(time.Minute)
	if _, err := f.store.Lookup(sess.Token); err != nil {
		t.Fatal(err)
	}
	var again int64
	if err := f.store.db.QueryRow(`SELECT last_seen FROM sessions WHERE user_name=?`, a.Name).Scan(&again); err != nil {
		t.Fatal(err)
	}
	if again != seen {
		t.Fatalf("last_seen was rewritten inside the coarse interval: %d -> %d", seen, again)
	}
}

func TestRevokeAccountAndCredential(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.account(t, "alice")
	cred := f.credential(t, a)
	byCredential, err := f.store.Create(a.Name, cred.ID, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	byCookie, err := f.store.Create(a.Name, nil, "other")
	if err != nil {
		t.Fatal(err)
	}
	n, err := f.store.RevokeCredential(cred.ID)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("RevokeCredential deleted %d, want 1", n)
	}
	if _, err := f.store.Lookup(byCredential.Token); !errors.Is(err, ErrNoSession) {
		t.Fatal("passkey session survived credential revoke")
	}
	if _, err := f.store.Lookup(byCookie.Token); err != nil {
		t.Fatalf("unrelated session was revoked: %v", err)
	}
	n, err = f.store.RevokeAccount(a.Name)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("RevokeAccount deleted %d, want 1", n)
	}
	if _, err := f.store.Lookup(byCookie.Token); !errors.Is(err, ErrNoSession) {
		t.Fatal("account session survived account revoke")
	}
}

func TestRetireAndCredentialRemovalEndSessions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.account(t, "alice")
	cred := f.credential(t, a)
	sess, err := f.store.Create(a.Name, cred.ID, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ident.RemoveCredential(a.Name, cred.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Lookup(sess.Token); !errors.Is(err, ErrNoSession) {
		t.Fatal("removing the passkey left its session alive")
	}
	sess, err = f.store.Create(a.Name, nil, "cookie")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.ident.Retire(a.Name, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Lookup(sess.Token); !errors.Is(err, ErrNoSession) {
		t.Fatal("retiring the account left its session alive")
	}
	if _, err := f.store.Create(a.Name, nil, "retired"); !errors.Is(err, ErrNoAccount) {
		t.Fatalf("created a session for a retired account: %v", err)
	}
}

func TestListShowsLiveSessionsWithoutTokens(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.account(t, "alice")
	if _, err := f.store.Create(a.Name, nil, "one"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	if _, err := f.store.Create(a.Name, nil, "two"); err != nil {
		t.Fatal(err)
	}
	list, err := f.store.List(a.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("List = %d sessions, want 2", len(list))
	}
	if list[0].UserAgent != "two" || list[1].UserAgent != "one" {
		t.Fatalf("List order = %q, %q; want newest first", list[0].UserAgent, list[1].UserAgent)
	}
	if list[0].Token != "" || list[1].Token != "" {
		t.Fatal("List exposed a token")
	}
}

func TestRevokeAll(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice := f.account(t, "alice")
	bob := f.account(t, "bob")
	a, err := f.store.Create(alice.Name, nil, "one")
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.store.Create(bob.Name, nil, "two")
	if err != nil {
		t.Fatal(err)
	}
	n, err := f.store.RevokeAll()
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("RevokeAll deleted %d, want 2", n)
	}
	for _, token := range []string{a.Token, b.Token} {
		if _, err := f.store.Lookup(token); !errors.Is(err, ErrNoSession) {
			t.Fatalf("session survived RevokeAll: %v", err)
		}
	}
}

func TestCreateRejectsAnotherAccountsPasskey(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice := f.account(t, "alice")
	bob := f.account(t, "bob")
	cred := f.credential(t, alice)
	if _, err := f.store.Create(bob.Name, cred.ID, "wrong"); !errors.Is(err, ErrCredentialMismatch) {
		t.Fatalf("created a session for somebody else's passkey: %v", err)
	}
}

// A session is a credential. Issuing one that cannot be recorded would create a
// login nobody can account for, so the login fails instead.
func TestCreateFailsWhenTheLogCannotBeWritten(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice := f.account(t, "alice")
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.store.AuditPath = filepath.Join(blocker, "audit.log")
	if _, err := f.store.Create(alice.Name, nil, "agent"); err == nil {
		t.Fatal("Create succeeded with an unwritable audit log")
	}
	list, err := f.store.List(alice.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("a session was issued anyway: %d row(s)", len(list))
	}
}

// Revoking a compromised session is exactly the action an attacker would want to
// keep out of the log, so it does not happen unless it is written.
func TestRevokeFailsWhenTheLogCannotBeWritten(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice := f.account(t, "alice")
	sess, err := f.store.Create(alice.Name, nil, "agent")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.store.AuditPath = filepath.Join(blocker, "audit.log")
	if err := f.store.Revoke(sess.Token); err == nil {
		t.Fatal("Revoke succeeded with an unwritable audit log")
	}
	if _, err := f.store.Lookup(sess.Token); err != nil {
		t.Fatalf("the session was revoked anyway: %v", err)
	}
}

// A cookie is client-supplied. A value that is not the shape this store issues is
// refused before it is hashed or queried, so an oversized or malformed cookie
// cannot make the server work for it.
func TestLookupRefusesOversizedAndMalformedTokens(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice := f.account(t, "alice")
	sess, err := f.store.Create(alice.Name, nil, "agent")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Repeat("a", maxTokenBytes+1),
		strings.Repeat("a", 4096),
		"has spaces in it",
		"has/slash",
		"has\ttab",
	} {
		if _, err := f.store.Lookup(bad); !errors.Is(err, ErrNoSession) {
			t.Fatalf("Lookup(%d bytes) = %v, want ErrNoSession", len(bad), err)
		}
	}
	// The real token still works, so the check is a shape test and not a guess.
	if _, err := f.store.Lookup(sess.Token); err != nil {
		t.Fatalf("a valid token was refused: %v", err)
	}
}

// The User-Agent is stored and shown to an operator. It is client-supplied, so it
// is cut to a display length rather than kept as whatever the client sent.
func TestUserAgentIsTruncated(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	alice := f.account(t, "alice")
	if _, err := f.store.Create(alice.Name, nil, strings.Repeat("A", 5000)); err != nil {
		t.Fatal(err)
	}
	list, err := f.store.List(alice.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("sessions = %d", len(list))
	}
	if got := len(list[0].UserAgent); got != maxUserAgentBytes {
		t.Fatalf("stored User-Agent is %d bytes, want %d", got, maxUserAgentBytes)
	}
}

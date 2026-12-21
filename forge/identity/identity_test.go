package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"rodent.software/vole/forge/access"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "instance.db")
	if err := Init(path); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.AuditPath = filepath.Join(filepath.Dir(path), "audit.log")
	return s
}

func pubLine(t *testing.T) (string, string) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))), ssh.FingerprintSHA256(k)
}

func mustCreate(t *testing.T, s *Store, name string) *Account {
	t.Helper()
	return mustCreateBy(t, s, name, "test")
}

func mustCreateBy(t *testing.T, s *Store, name, actor string) *Account {
	t.Helper()
	line, _ := pubLine(t)
	a, err := s.Create(name, line, actor)
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	return a
}

func TestEmptyRosterLoads(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	if got := s.Snapshot().Count; got != 0 {
		t.Fatalf("count = %d, want 0", got)
	}
}

func TestMissingDatabaseIsAnError(t *testing.T) {
	t.Parallel()
	if _, err := Open(filepath.Join(t.TempDir(), "nope.db")); err == nil {
		t.Fatal("Open succeeded on a missing database")
	}
}

func TestCreateAccountWithKeyAndAddKey(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, wantFP := pubLine(t)
	a, err := s.Create("keenan", line, "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Keys) != 1 || a.Keys[0].Fingerprint != wantFP {
		t.Fatalf("created account keys = %+v, want the supplied key %s", a.Keys, wantFP)
	}
	if name, ok := s.Lookup(wantFP); !ok || name != "keenan" {
		t.Fatalf("Lookup = %q,%v; want keenan,true", name, ok)
	}

	// add-key remains the way to attach a second credential.
	second, secondFP := pubLine(t)
	fp, err := s.AddKey("keenan", second, "test")
	if err != nil {
		t.Fatal(err)
	}
	if fp != secondFP {
		t.Fatalf("added fingerprint = %s, want %s", fp, secondFP)
	}
}

// TestCreateRequiresAKeyAndDoesNotReserveTheName: a failed attempt must leave
// neither an account nor a name reservation behind, or open registration could
// claim names without presenting a credential.
func TestCreateRequiresAKeyAndDoesNotReserveTheName(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	for _, bad := range []string{"", "not an SSH key"} {
		if _, err := s.Create("alice", bad, "test"); err == nil {
			t.Fatalf("Create accepted key %q", bad)
		}
	}
	if _, err := s.Find("alice"); err == nil {
		t.Fatal("a failed create left an account behind")
	}
	line, _ := pubLine(t)
	a, err := s.Create("alice", line, "test")
	if err != nil {
		t.Fatalf("the failed attempts reserved the name: %v", err)
	}
	if got := len(a.Keys); got != 1 {
		t.Fatalf("keys = %d, want 1", got)
	}
}

// TestCreateRejectsAKeyAlreadyRegistered: two accounts cannot share a key, and
// the second account must not be created at all.
func TestCreateRejectsAKeyAlreadyRegistered(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	if _, err := s.Create("alice", line, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("bob", line, "test"); err == nil {
		t.Fatal("a registered key was accepted for a second account")
	} else if !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("unclear error: %v", err)
	}
	if _, err := s.Find("bob"); err == nil {
		t.Fatal("the duplicate-key failure left an account behind")
	}
	fresh, _ := pubLine(t)
	if _, err := s.Create("bob", fresh, "test"); err != nil {
		t.Fatalf("the duplicate-key failure reserved bob's name: %v", err)
	}
}

func TestMultipleKeysPerAccount(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	if _, err := s.Create("keenan", line, "test"); err != nil {
		t.Fatal(err)
	}
	var fps []string
	for i := 0; i < 2; i++ {
		line, fp := pubLine(t)
		if _, err := s.AddKey("keenan", line, "test"); err != nil {
			t.Fatal(err)
		}
		fps = append(fps, fp)
	}
	reopened, err := Open(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := len(reopened.Snapshot().ByName["keenan"].Keys); got != 3 {
		t.Fatalf("keys after reopen = %d, want 3", got)
	}
	if got := len(s.Snapshot().ByName["keenan"].Keys); got != 3 {
		t.Fatalf("keys = %d, want 3", got)
	}
	for _, fp := range fps {
		if _, ok := s.Lookup(fp); !ok {
			t.Fatalf("key %s lost", fp)
		}
	}
}

func TestDuplicateKeyAcrossAccountsRejected(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	if _, err := s.Create("alice", line, "test"); err != nil {
		t.Fatal(err)
	}
	bobLine, _ := pubLine(t)
	if _, err := s.Create("bob", bobLine, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddKey("bob", line, "test"); err == nil {
		t.Fatal("same key accepted for a second account")
	} else if !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("unclear error: %v", err)
	}
}

// TestOneKeyBelongsToOneAccount is now a database constraint rather than a
// parse-time check: user_keys is keyed by fingerprint, so a hand-written second
// row cannot exist.
func TestOneKeyBelongsToOneAccount(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	mustCreate(t, s, "alice")
	mustCreate(t, s, "bob")
	line, fp := pubLine(t)
	if _, err := s.AddKey("alice", line, "test"); err != nil {
		t.Fatal(err)
	}
	bob, err := s.Find("bob")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := openDB(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`INSERT INTO user_keys(fingerprint, user_id, type, line) VALUES(?,?,'ssh-ed25519',?)`,
		fp, bob.Name, line); err == nil {
		t.Fatal("a second account was allowed to claim a registered key")
	}
}

// TestCorruptRosterFailsStartup: a roster that does not parse must refuse to
// load, and a running store must keep its previous snapshot rather than boot
// with a partial roster.
func TestCorruptRosterFailsStartup(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	mustCreate(t, s, "alice")
	raw, err := openDB(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO users(name, status, created) VALUES('Not A Name', 'active', 0)`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if _, err := Open(s.Path()); err == nil {
		t.Fatal("a corrupt roster loaded; it must refuse to start")
	}
	if err := s.Reload(); err == nil {
		t.Fatal("Reload accepted a corrupt roster")
	}
	if _, ok := s.Snapshot().ByName["alice"]; !ok {
		t.Fatal("a failed reload discarded the working snapshot")
	}
}

func TestRemoveKey(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	keepLine, keepFP := pubLine(t)
	dropLine, dropFP := pubLine(t)
	if _, err := s.Create("keenan", keepLine, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddKey("keenan", dropLine, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveKey("keenan", dropFP, "test"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Lookup(dropFP); ok {
		t.Fatal("revoked key still authenticates")
	}
	if _, ok := s.Lookup(keepFP); !ok {
		t.Fatal("removing one key took the other with it")
	}
}

// TestRetireStopsAuthenticationAndReservesTheName is the property that stops a
// new person inheriting a departed one's access.
func TestRetireStopsAuthenticationAndReservesTheName(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, fp := pubLine(t)
	a, err := s.Create("wilbur", line, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Retire("wilbur", "test"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Lookup(fp); ok {
		t.Fatal("a retired account's key still authenticates")
	}
	reissue, _ := pubLine(t)
	if _, err := s.Create("wilbur", reissue, "test"); err == nil {
		t.Fatalf("the retired name was reissued to a new account")
	} else if !strings.Contains(err.Error(), "cannot be reused") {
		t.Fatalf("unclear error: %v", err)
	}
	// The account itself still exists for history.
	if got, err := s.Find(a.Name); err != nil || got.Status != "retired" {
		t.Fatalf("Find after retire = %v, %v", got, err)
	}
}

// TestNameIsTheOnlyIdentity: an account is its registered name. The name may
// not be taken by a second account, retired or not.
func TestNameIsTheOnlyIdentity(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, fp := pubLine(t)
	a, err := s.Create("wilbur", line, "test")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "wilbur" {
		t.Fatalf("created account name = %q", a.Name)
	}
	if name, ok := s.Lookup(fp); !ok || name != a.Name {
		t.Fatalf("Lookup = %q,%v; want %q", name, ok, a.Name)
	}
	reissue, _ := pubLine(t)
	if _, err := s.Create("wilbur", reissue, "test"); err == nil {
		t.Fatal("a second account took the name")
	}
	if _, err := s.Find("nobody"); err == nil {
		t.Fatal("Find accepted an unknown account")
	}
}

func TestInvalidNamesRefused(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	for _, name := range []string{"Keenan", "has space", "a", "with/slash", "trailing."} {
		if _, err := s.Create(name, line, "test"); err == nil {
			t.Fatalf("%q accepted as a name", name)
		}
	}
}

// TestConcurrentAddsAllLand: key adds from concurrent goroutines each commit their
// own row, so none may be lost to a read-modify-write race.
func TestConcurrentAddsAllLand(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	const n = 8
	lines := make([]string, n)
	for i := range lines {
		lines[i], _ = pubLine(t)
	}
	if _, err := s.Create("keenan", lines[0], "test"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 1; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.AddKey("keenan", lines[i], "test")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}
	if got := len(s.Snapshot().ByName["keenan"].Keys); got != n {
		t.Fatalf("after concurrent adds: %d keys, want %d", got, n)
	}
}

func TestKeyLabelsUsageAndTimestamps(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, fp := pubLine(t)
	if _, err := s.Create("keenan", line, "test"); err != nil {
		t.Fatal(err)
	}
	a, err := s.Find("keenan")
	if err != nil {
		t.Fatal(err)
	}
	if a.Keys[0].Created.IsZero() || !a.Keys[0].LastUsed.IsZero() {
		t.Fatalf("created key timestamps = %+v", a.Keys[0])
	}

	second, secondFP := pubLine(t)
	if _, err := s.AddKeyWithLabel("keenan", second, " build key ", "test"); err != nil {
		t.Fatal(err)
	}
	keys, err := s.Keys("keenan")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 {
		t.Fatalf("keys = %+v, want 2", keys)
	}
	var added Key
	for _, key := range keys {
		if key.Fingerprint == secondFP {
			added = key
		}
	}
	if added.Comment != "build key" || added.Created.IsZero() {
		t.Fatalf("labelled key = %+v", added)
	}

	used := time.Now().UTC().Truncate(time.Second)
	if err := s.UpdateKeyLastUsed(fp, used); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateKeyLastUsed("sha256:missing", used); err == nil {
		t.Fatal("updating an unknown key timestamp succeeded")
	}
	keys, _ = s.Keys("keenan")
	for _, key := range keys {
		if key.Fingerprint == fp && !key.LastUsed.Equal(used) {
			t.Fatalf("last used = %v, want %v", key.LastUsed, used)
		}
	}

	if err := s.RenameKey("keenan", fp, "laptop", "test"); err != nil {
		t.Fatal(err)
	}
	keys, _ = s.Keys("keenan")
	for _, key := range keys {
		if key.Fingerprint == fp && (key.Comment != "laptop" || key.Fingerprint != fp) {
			t.Fatalf("renamed key = %+v", key)
		}
	}
	if err := s.RenameKey("keenan", "sha256:missing", "x", "test"); err == nil {
		t.Fatal("renaming an unknown key succeeded")
	}
	if err := s.RenameKey("keenan", fp, strings.Repeat("x", MaxKeyLabel+1), "test"); err == nil {
		t.Fatal("an overlong key label was accepted")
	}
	data, err := os.ReadFile(s.AuditPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "identity.key-rename") {
		t.Fatalf("key rename was not audited:\n%s", data)
	}
}

// A name-keyed roster created before key timestamps existed gains the columns
// without losing its keys, and old rows report unknown/never rather than an
// invented time.
func TestRosterAddsKeyUsageColumns(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "instance.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	keyLine, keyFP := pubLine(t)
	if _, err := db.Exec(`
CREATE TABLE users (
  name          TEXT PRIMARY KEY,
  status        TEXT NOT NULL DEFAULT 'active',
  created       INTEGER NOT NULL,
  instance_role TEXT NOT NULL DEFAULT 'none'
);
CREATE TABLE user_keys (
  fingerprint TEXT PRIMARY KEY,
  user_name   TEXT NOT NULL REFERENCES users(name) ON DELETE CASCADE,
  type        TEXT NOT NULL,
  line        TEXT NOT NULL,
  comment     TEXT NOT NULL DEFAULT ''
);
INSERT INTO users(name, status, created, instance_role) VALUES('wilbur', 'active', 1700000000, 'none');
`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO user_keys(fingerprint, user_name, type, line, comment) VALUES(?,?,?,?,?)`,
		keyFP, "wilbur", "ssh-ed25519", keyLine, "old key"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.AuditPath = filepath.Join(t.TempDir(), "audit.log")
	keys, err := s.Keys("wilbur")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0].Fingerprint != keyFP || keys[0].Comment != "old key" {
		t.Fatalf("upgraded keys = %+v", keys)
	}
	if !keys[0].Created.IsZero() || !keys[0].LastUsed.IsZero() {
		t.Fatalf("legacy key timestamps = %+v, want zero", keys[0])
	}
	if err := s.RenameKey("wilbur", keyFP, "renamed", "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateKeyLastUsed(keyFP, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}

func TestAuditLogRecordsChanges(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, fp := pubLine(t)
	if _, err := s.Create("keenan", line, "test"); err != nil {
		t.Fatal(err)
	}
	second, secondFP := pubLine(t)
	if _, err := s.AddKey("keenan", second, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveKey("keenan", secondFP, "test"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.AuditPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	for _, want := range []string{"identity.create", "identity.add-key", "identity.remove-key", fp, secondFP} {
		if !strings.Contains(log, want) {
			t.Fatalf("audit log missing %q:\n%s", want, log)
		}
	}
}

// TestRosterUpgradesFromTheOldSchema: rosters used to key accounts by an internal
// id. Opening one must rebuild every table around the registered name and drop
// the alias table rather than leave a list of former names nothing resolves.
func TestRosterUpgradesFromTheOldSchema(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "instance.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	keyLine, keyFP := pubLine(t)
	if _, err := db.Exec(`
CREATE TABLE users (
  id      TEXT PRIMARY KEY,
  name    TEXT NOT NULL UNIQUE,
  display TEXT NOT NULL DEFAULT '',
  status  TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','retired')),
  created INTEGER NOT NULL
);
CREATE TABLE user_names (
  name    TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE
);
CREATE TABLE user_keys (
  fingerprint TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  type        TEXT NOT NULL,
  line        TEXT NOT NULL,
  comment     TEXT NOT NULL DEFAULT ''
);
CREATE TABLE instance_admins (
  user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
);
CREATE TABLE user_credentials (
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
CREATE TABLE user_invites (
  token_hash TEXT PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created    INTEGER NOT NULL,
  expires    INTEGER NOT NULL,
  used_at    INTEGER,
  created_by TEXT NOT NULL DEFAULT ''
);
CREATE TABLE sessions (
  token_hash    TEXT PRIMARY KEY,
  account_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  credential_id TEXT REFERENCES user_credentials(credential_id) ON DELETE CASCADE,
  created       INTEGER NOT NULL,
  last_seen     INTEGER NOT NULL,
  expires       INTEGER NOT NULL,
  user_agent    TEXT NOT NULL DEFAULT ''
);
INSERT INTO users(id, name, display, status, created) VALUES('01M5JR2JK29KKMAA1T9MDNTPBP', 'wilbur', 'Wilbur Wright', 'active', 0);
INSERT INTO user_names(name, user_id) VALUES('wilbur', '01M5JR2JK29KKMAA1T9MDNTPBP');
INSERT INTO user_names(name, user_id) VALUES('robert', '01M5JR2JK29KKMAA1T9MDNTPBP');
INSERT INTO instance_admins(user_id) VALUES('01M5JR2JK29KKMAA1T9MDNTPBP');
INSERT INTO user_credentials(credential_id, user_id, public_key, created) VALUES('cred-1', '01M5JR2JK29KKMAA1T9MDNTPBP', x'00', 0);
INSERT INTO user_invites(token_hash, user_id, created, expires) VALUES('` + hashToken("tok") + `', '01M5JR2JK29KKMAA1T9MDNTPBP', 0, 9999999999);
INSERT INTO sessions(token_hash, account_id, credential_id, created, last_seen, expires) VALUES('sess-1', '01M5JR2JK29KKMAA1T9MDNTPBP', 'cred-1', 0, 0, 9999999999);
CREATE TABLE repo_acl (
  repo_id    TEXT PRIMARY KEY,
  acl        TEXT NOT NULL,
  updated    INTEGER NOT NULL,
  updated_by TEXT NOT NULL DEFAULT ''
);
INSERT INTO repo_acl(repo_id, acl, updated, updated_by) VALUES('repo-1',
  '{"version":1,"default":"none","entries":{"01M5JR2JK29KKMAA1T9MDNTPBP":"admin"},"runners":["01M5JR2JK29KKMAA1T9MDNTPBP"]}',
  0, '01M5JR2JK29KKMAA1T9MDNTPBP');
CREATE TABLE lfs_locks (
  id        TEXT PRIMARY KEY,
  repo_id   TEXT NOT NULL,
  path      TEXT NOT NULL,
  ref       TEXT NOT NULL DEFAULT '',
  owner     TEXT NOT NULL,
  locked_at INTEGER NOT NULL
);
INSERT INTO lfs_locks(id, repo_id, path, owner, locked_at) VALUES('lock-1', 'repo-1', 'art.psd', '01M5JR2JK29KKMAA1T9MDNTPBP', 0);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO user_keys(fingerprint, user_id, type, line) VALUES(?,?,?,?)`,
		keyFP, "01M5JR2JK29KKMAA1T9MDNTPBP", "ssh-ed25519", keyLine); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, err := s.Find("wilbur")
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "wilbur" || !a.Admin || len(a.Keys) != 1 {
		t.Fatalf("upgraded account = %+v", a)
	}
	// An account that predates the kind column is a person: defaulting an upgrade
	// to bot would turn every operator into an automation that cannot sign in.
	if a.Kind != KindPerson || a.Bot() {
		t.Fatalf("upgraded account kind = %q, want %q", a.Kind, KindPerson)
	}
	if a.Bio != "" {
		t.Fatalf("upgraded account bio = %q, want empty", a.Bio)
	}
	if name, ok := s.Lookup(a.Keys[0].Fingerprint); !ok || name != "wilbur" {
		t.Fatalf("upgraded key resolves to %q,%v", name, ok)
	}
	if creds, err := s.Credentials("wilbur"); err != nil || len(creds) != 1 {
		t.Fatalf("upgraded credentials = %v, err = %v", creds, err)
	}
	if inviter, err := s.InviteAccount("tok"); err != nil || inviter.Name != "wilbur" {
		t.Fatalf("upgraded invite = %v, err = %v", inviter, err)
	}
	var sessions int
	if err := s.db.QueryRow(`SELECT count(*) FROM sessions WHERE user_name='wilbur'`).Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("upgraded sessions = %d, err = %v", sessions, err)
	}
	var acl, aclUpdatedBy, lockOwner string
	if err := s.db.QueryRow(`SELECT acl, updated_by FROM repo_acl WHERE repo_id='repo-1'`).Scan(&acl, &aclUpdatedBy); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(acl, `"wilbur"`) || strings.Contains(acl, "01M5JR2JK29") || aclUpdatedBy != "wilbur" {
		t.Fatalf("upgraded ACL = %s (updated_by %q)", acl, aclUpdatedBy)
	}
	if err := s.db.QueryRow(`SELECT owner FROM lfs_locks WHERE id='lock-1'`).Scan(&lockOwner); err != nil || lockOwner != "wilbur" {
		t.Fatalf("upgraded lock owner = %q, err = %v", lockOwner, err)
	}
	// The former name was only ever an alias, so it no longer resolves.
	if _, err := s.Find("robert"); err == nil {
		t.Fatal("an entry from the dropped alias table still resolves")
	}
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name='user_names'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("the user_names table survived the upgrade")
	}
}

// TestRosterIsOneDatabaseFile proves the backup story: the roster is a single
// SQLite file, and Backup takes a consistent copy of it without a system repo or
// a directory of key files beside it.
func TestRosterIsOneDatabaseFile(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, fp := pubLine(t)
	a, err := s.Create("keenan", line, "test")
	if err != nil {
		t.Fatal(err)
	}

	copied := filepath.Join(t.TempDir(), "instance.db")
	if err := s.Backup(copied); err != nil {
		t.Fatal(err)
	}
	other, err := Open(copied)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if got, err := other.Find("keenan"); err != nil || got.Name != a.Name {
		t.Fatalf("copied roster does not resolve keenan: %v", err)
	}
	if name, ok := other.Lookup(fp); !ok || name != a.Name {
		t.Fatal("copied roster lost the key")
	}

	for _, absent := range []string{"system.git", "trusted_keys"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(s.Path()), absent)); err == nil {
			t.Fatalf("%s exists; the roster is supposed to be one database file", absent)
		}
	}
}

// A bio is public profile text, not identity: it can be written, trimmed, and
// cleared, is bounded in characters rather than bytes, and leaves an audit line.
func TestSetBioStoresTrimsAndClearsBio(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	alice := mustCreateBy(t, s, "alice", "operator")
	if alice.Bio != "" {
		t.Fatalf("new account bio = %q, want empty", alice.Bio)
	}

	got, err := s.SetBio("alice", "  I work on **voles**.\n", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if got.Bio != "I work on **voles**." {
		t.Fatalf("stored bio = %q", got.Bio)
	}
	log, err := os.ReadFile(s.AuditPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "identity.set-bio\talice\talice") {
		t.Fatalf("bio change was not audited with its actor:\n%s", log)
	}

	// The column survives reopening the roster.
	reopened, err := Open(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if a, err := reopened.Find("alice"); err != nil || a.Bio != got.Bio {
		t.Fatalf("reopened bio = %q, %v", a.Bio, err)
	}

	// The limit counts characters, so multibyte prose at the limit still fits.
	unicode := strings.Repeat("é", MaxBio)
	if got, err := s.SetBio("alice", unicode, "alice"); err != nil || got.Bio != unicode {
		t.Fatalf("bio at the character limit = %d chars, %v", len([]rune(got.Bio)), err)
	}
	if _, err := s.SetBio("alice", unicode+"a", "alice"); err == nil {
		t.Fatal("a bio over the character limit was accepted")
	}
	if a, err := s.Find("alice"); err != nil || a.Bio != unicode {
		t.Fatalf("a refused bio changed the account: %q, %v", a.Bio, err)
	}

	// Whitespace-only input clears the bio.
	if got, err := s.SetBio("alice", "   \n", "alice"); err != nil || got.Bio != "" {
		t.Fatalf("cleared bio = %q, %v", got.Bio, err)
	}
}

func TestInstanceAdminsAreExplicitAndAudited(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	alice := mustCreateBy(t, s, "alice", "operator")
	if s.IsAdmin(alice.Name) {
		t.Fatal("a new account is an instance admin")
	}
	if _, err := s.SetAdmin("alice", true, "operator"); err != nil {
		t.Fatal(err)
	}
	if !s.IsAdmin(alice.Name) {
		t.Fatal("alice was not made an instance admin")
	}
	if a, err := s.Find("alice"); err != nil || !a.Admin {
		t.Fatalf("admin flag was not loaded into the account: %+v, %v", a, err)
	}
	log, err := os.ReadFile(s.AuditPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "identity.grant-admin\toperator\talice") {
		t.Fatalf("admin audit line does not name the actor:\n%s", log)
	}
	bobKey, _ := pubLine(t)
	if _, err := s.Create("bob", bobKey, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAdmin("bob", true, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAdmin("alice", false, "operator"); err != nil {
		t.Fatal(err)
	}
	if s.IsAdmin(alice.Name) {
		t.Fatal("admin grant survived revocation")
	}
}

func TestInstanceRolesAreAccountStanding(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	alice, err := s.Create("alice", line, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if alice.Role != access.None || s.InstanceRole(alice.Name) != access.None {
		t.Fatalf("new account role = %v", alice.Role)
	}
	if _, err := s.SetInstanceRole(alice.Name, access.Contribute, "operator"); err != nil {
		t.Fatal(err)
	}
	a, err := s.Find(alice.Name)
	if err != nil {
		t.Fatal(err)
	}
	if a.Role != access.Contribute || a.Admin || s.IsAdmin(alice.Name) {
		t.Fatalf("instance role = %v admin=%t", a.Role, a.Admin)
	}
	if s.InstanceRole(alice.Name) != access.Contribute {
		t.Fatalf("InstanceRole = %v", s.InstanceRole(alice.Name))
	}
	bob, inv, err := s.CreateWithInviteRole("bob", access.Maintain, "operator", 0)
	if err != nil || inv == nil {
		t.Fatal(err)
	}
	if bob.Role != access.Maintain {
		t.Fatalf("invited role = %v", bob.Role)
	}
	if _, err := s.SetInstanceRole(alice.Name, access.Admin, "operator"); err != nil {
		t.Fatal(err)
	}
	if !s.IsAdmin(alice.Name) {
		t.Fatal("Admin role did not grant instance admin")
	}
	if _, err := s.SetInstanceRole(alice.Name, access.None, "operator"); err == nil {
		t.Fatal("removed the last instance admin")
	}
	if _, err := s.Retire(bob.Name, "operator"); err != nil {
		t.Fatal(err)
	}
	if got := s.InstanceRole(bob.Name); got != access.None {
		t.Fatalf("retired account role = %v, want none", got)
	}
	log, err := os.ReadFile(s.AuditPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "identity.set-role\toperator\talice\trole=contributor") {
		t.Fatalf("role change was not audited:\n%s", log)
	}
}

func TestLastInstanceAdminCannotBeRemoved(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	alice := mustCreateBy(t, s, "alice", "operator")
	bob := mustCreateBy(t, s, "bob", "operator")
	if _, err := s.SetAdmin(alice.Name, true, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAdmin(alice.Name, false, "operator"); err == nil {
		t.Fatal("revoked the last instance admin")
	}
	if _, err := s.Retire(alice.Name, "operator"); err == nil {
		t.Fatal("retired the last instance admin")
	}
	if _, err := s.SetAdmin(bob.Name, true, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAdmin(alice.Name, false, "operator"); err != nil {
		t.Fatalf("could not revoke an admin when another remained: %v", err)
	}
	if _, err := s.Retire(bob.Name, "operator"); err == nil {
		t.Fatal("retired the last instance admin after revoking the other")
	}
}

// A key comment is whatever the person pasting the key typed. A tab or a newline
// in it must not add a column or a second roster change to the log.
func TestKeyCommentCannotInjectColumnsIntoTheAuditLog(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	mustCreate(t, s, "keenan")
	before, err := os.ReadFile(s.AuditPath)
	if err != nil {
		t.Fatal(err)
	}
	line, _ := pubLine(t)
	injected := line + " evil\tcomment\n2026-01-01T00:00:00Z\tidentity.create\troot\troot"
	if _, err := s.AddKey("keenan", injected, "keenan"); err != nil {
		t.Fatalf("AddKey: %v", err)
	}
	after, err := os.ReadFile(s.AuditPath)
	if err != nil {
		t.Fatal(err)
	}
	added := strings.TrimPrefix(string(after), string(before))
	if added == "" || added == string(after) {
		t.Fatalf("the add-key change was not recorded:\n%s", after)
	}
	if n := strings.Count(added, "\n"); n != 1 {
		t.Fatalf("the key comment wrote %d lines:\n%s", n, added)
	}
	cols := strings.Split(strings.TrimSuffix(added, "\n"), "\t")
	if len(cols) != 5 {
		t.Fatalf("the key comment wrote %d columns:\n%s", len(cols), added)
	}
	if cols[1] != "identity.add-key" || cols[2] != "keenan" || cols[3] != "keenan" {
		t.Fatalf("record = %q", added)
	}
}

// A roster change that cannot be recorded does not happen: the roster is the
// instance's only copy of who may authenticate, so an unrecorded grant is one
// nobody can explain or revoke.
func TestMutationsFailWhenTheLogCannotBeWritten(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	blocker := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.AuditPath = filepath.Join(blocker, "audit.log")
	if _, err := s.Create("eve", line, "test"); err == nil {
		t.Fatal("Create succeeded with an unwritable audit log")
	}
	if _, err := s.Find("eve"); err == nil {
		t.Fatal("the account was created anyway")
	}
}

// A bot is an account with no browser: it can hold a repository role and a key, it
// cannot be given a passkey or an enrollment link, and it cannot be an instance
// admin. The kind is fixed at creation, like the name.
func TestBotAccountsHaveNoBrowser(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)

	bot, err := s.CreateBot("coding-agent", access.Contribute, line, "admin")
	if err != nil {
		t.Fatalf("create bot: %v", err)
	}
	if !bot.Bot() || bot.Kind != KindBot {
		t.Fatalf("kind = %q, want %q", bot.Kind, KindBot)
	}
	// The roster carries the kind, so every reader of Snapshot sees it without a
	// second lookup.
	if got := s.Snapshot().ByName["coding-agent"]; got == nil || !got.Bot() {
		t.Fatalf("the roster lost the kind: %+v", got)
	}
	// A person is unchanged: the default is what an upgrade gives every existing
	// account.
	person := mustCreate(t, s, "alice")
	if person.Bot() || person.Kind != KindPerson {
		t.Fatalf("a person became %q", person.Kind)
	}

	// No passkey, no invite link: a bot has no browser to sign in from, so a
	// browser credential would be a secret nobody can use.
	cred := testCredential(t, "phone")
	if err := s.AddCredential("coding-agent", cred, "admin"); err == nil {
		t.Fatal("a bot account was given a passkey")
	}
	if _, err := s.Invite("coding-agent", "admin", 0); err == nil {
		t.Fatal("a bot account was given an enrollment link")
	}

	// An instance admin reaches every repository; a bot's role is a repository
	// grant, so admin is refused at creation and when changing the role later.
	if _, err := s.CreateBot("admin-bot", access.Admin, "", "admin"); err == nil {
		t.Fatal("a bot account was created as an instance admin")
	}
	if _, err := s.SetInstanceRole("coding-agent", access.Admin, "admin"); err == nil {
		t.Fatal("a bot account was promoted to instance admin")
	}
}

// A bot with a repository role is otherwise an ordinary account: it can be
// assigned, mentioned, and found by name.
func TestABotIsAnAccount(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	if _, err := s.CreateBot("coding-agent", access.None, "", "admin"); err != nil {
		t.Fatalf("create bot without a key: %v", err)
	}
	got, err := s.Find("coding-agent")
	if err != nil || got == nil || !got.Bot() {
		t.Fatalf("find bot: %+v %v", got, err)
	}
	if len(got.Keys) != 0 {
		t.Fatalf("a keyless bot has keys: %v", got.Keys)
	}
}

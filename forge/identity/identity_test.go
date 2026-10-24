package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/rodent-software/vole/core/id"
	"golang.org/x/crypto/ssh"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "users.db")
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
	a, err := s.Create(name, "", line, actor)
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
	a, err := s.Create("keenan", "", line, "test")
	if err != nil {
		t.Fatal(err)
	}
	if !id.Valid(a.ID) {
		t.Fatalf("account id %q is not a ULID", a.ID)
	}
	if len(a.Keys) != 1 || a.Keys[0].Fingerprint != wantFP {
		t.Fatalf("created account keys = %+v, want the supplied key %s", a.Keys, wantFP)
	}
	accountID, name, ok := s.Lookup(wantFP)
	if !ok || accountID != a.ID || name != "keenan" {
		t.Fatalf("Lookup = %q,%q,%v; want %q,keenan,true", accountID, name, ok, a.ID)
	}
	if got, ok := s.ResolveID("keenan"); !ok || got != a.ID {
		t.Fatalf("ResolveID = %q,%v", got, ok)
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
		if _, err := s.Create("alice", "", bad, "test"); err == nil {
			t.Fatalf("Create accepted key %q", bad)
		}
	}
	if _, err := s.Find("alice"); err == nil {
		t.Fatal("a failed create left an account behind")
	}
	line, _ := pubLine(t)
	a, err := s.Create("alice", "", line, "test")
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
	if _, err := s.Create("alice", "", line, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("bob", "", line, "test"); err == nil {
		t.Fatal("a registered key was accepted for a second account")
	} else if !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("unclear error: %v", err)
	}
	if _, err := s.Find("bob"); err == nil {
		t.Fatal("the duplicate-key failure left an account behind")
	}
	fresh, _ := pubLine(t)
	if _, err := s.Create("bob", "", fresh, "test"); err != nil {
		t.Fatalf("the duplicate-key failure reserved bob's name: %v", err)
	}
}

func TestMultipleKeysPerAccount(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	if _, err := s.Create("keenan", "", line, "test"); err != nil {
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
		if _, _, ok := s.Lookup(fp); !ok {
			t.Fatalf("key %s lost", fp)
		}
	}
}

func TestDuplicateKeyAcrossAccountsRejected(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	if _, err := s.Create("alice", "", line, "test"); err != nil {
		t.Fatal(err)
	}
	bobLine, _ := pubLine(t)
	if _, err := s.Create("bob", "", bobLine, "test"); err != nil {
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
		fp, bob.ID, line); err == nil {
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
	if _, err := raw.Exec(`UPDATE users SET name='Not A Name'`); err != nil {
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
	if _, err := s.Create("keenan", "", keepLine, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddKey("keenan", dropLine, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveKey("keenan", dropFP, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Lookup(dropFP); ok {
		t.Fatal("revoked key still authenticates")
	}
	if _, _, ok := s.Lookup(keepFP); !ok {
		t.Fatal("removing one key took the other with it")
	}
}

// TestRetireStopsAuthenticationAndReservesTheName is the property that stops a
// new person inheriting a departed one's access.
func TestRetireStopsAuthenticationAndReservesTheName(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, fp := pubLine(t)
	a, err := s.Create("wilbur", "", line, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Retire("wilbur", "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Lookup(fp); ok {
		t.Fatal("a retired account's key still authenticates")
	}
	if _, ok := s.ResolveID("wilbur"); ok {
		t.Fatal("a retired name still resolves")
	}
	reissue, _ := pubLine(t)
	if _, err := s.Create("wilbur", "", reissue, "test"); err == nil {
		t.Fatalf("the retired name was reissued to a new account")
	} else if !strings.Contains(err.Error(), "cannot be reused") {
		t.Fatalf("unclear error: %v", err)
	}
	// The account itself still exists for display and history.
	if got, err := s.Find(a.ID); err != nil || got.Status != "retired" {
		t.Fatalf("Find after retire = %v, %v", got, err)
	}
}

// TestDisplayNameIsALabelAndTheNameIsFixed: the display name is what people
// read, and it may change; the account name is what refs and metadata files were
// written with, so it may not.
func TestDisplayNameIsALabelAndTheNameIsFixed(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, fp := pubLine(t)
	a, err := s.Create("wilbur", "Wilbur Wright", line, "test")
	if err != nil {
		t.Fatal(err)
	}
	if a.Label() != "Wilbur Wright" {
		t.Fatalf("Label = %q, want the display name", a.Label())
	}
	// The display name is not an identity: only the fixed name resolves.
	if _, ok := s.ResolveID("Wilbur Wright"); ok {
		t.Fatal("a display name resolved as an account name")
	}
	if got, ok := s.ResolveID("wilbur"); !ok || got != a.ID {
		t.Fatalf("ResolveID(wilbur) = %q,%v; want %s", got, ok, a.ID)
	}

	changed, err := s.SetDisplay("wilbur", "Wilbur", "test")
	if err != nil {
		t.Fatal(err)
	}
	if changed.ID != a.ID || changed.Name != "wilbur" {
		t.Fatalf("SetDisplay touched the name: %+v", changed)
	}
	if changed.Label() != "Wilbur" {
		t.Fatalf("Label after SetDisplay = %q", changed.Label())
	}
	if got, _, ok := s.Lookup(fp); !ok || got != a.ID {
		t.Fatalf("Lookup after SetDisplay = %q,%v; want %s", got, ok, a.ID)
	}

	// Clearing the display falls back to the name.
	cleared, err := s.SetDisplay(a.ID, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Display != "" || cleared.Label() != "wilbur" {
		t.Fatalf("cleared display = %q, label %q", cleared.Display, cleared.Label())
	}

	// The name cannot be taken by a second account, and the API that used to
	// move it is gone.
	reissue, _ := pubLine(t)
	if _, err := s.Create("wilbur", "", reissue, "test"); err == nil {
		t.Fatal("a second account took the name")
	}
	if _, err := s.SetDisplay("nobody", "x", "test"); err == nil {
		t.Fatal("SetDisplay accepted an unknown account")
	}
}

func TestInvalidDisplaysRefused(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	if _, err := s.Create("keenan", "", line, "test"); err != nil {
		t.Fatal(err)
	}
	for _, display := range []string{"two\nlines", "tab\there", strings.Repeat("x", maxDisplayRunes+1)} {
		if err := ValidateDisplay(display); err == nil {
			t.Fatalf("ValidateDisplay accepted %q", display)
		}
		if _, err := s.SetDisplay("keenan", display, "test"); err == nil {
			t.Fatalf("SetDisplay accepted %q", display)
		}
	}
	// Spaces, capitals and non-Latin scripts are exactly what a label is for.
	for _, display := range []string{"Keenan O'Brien", "田中 健", "  padded  "} {
		if _, err := s.SetDisplay("keenan", display, "test"); err != nil {
			t.Fatalf("SetDisplay(%q): %v", display, err)
		}
	}
}

func TestInvalidNamesRefused(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, _ := pubLine(t)
	for _, name := range []string{"Keenan", "has space", "a", "with/slash", "trailing."} {
		if _, err := s.Create(name, "", line, "test"); err == nil {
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
	if _, err := s.Create("keenan", "", lines[0], "test"); err != nil {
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

func TestAuditLogRecordsChanges(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	line, fp := pubLine(t)
	if _, err := s.Create("keenan", "", line, "test"); err != nil {
		t.Fatal(err)
	}
	second, secondFP := pubLine(t)
	if _, err := s.AddKey("keenan", second, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetDisplay("keenan", "Keenan", "test"); err != nil {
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
	for _, want := range []string{"identity.create", "identity.add-key", "identity.display", "identity.remove-key", fp, secondFP} {
		if !strings.Contains(log, want) {
			t.Fatalf("audit log missing %q:\n%s", want, log)
		}
	}
}

// TestRosterUpgradesFromTheAliasTable: rosters written before names were fixed
// kept a user_names alias table and no display column. Opening one must add the
// column, keep every account readable, and drop the alias table rather than
// leave a list of former names nothing resolves.
func TestRosterUpgradesFromTheAliasTable(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "users.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
CREATE TABLE users (
  id      TEXT PRIMARY KEY,
  name    TEXT NOT NULL UNIQUE,
  status  TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','retired')),
  created INTEGER NOT NULL
);
CREATE TABLE user_names (
  name    TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE
);
INSERT INTO users(id, name, status, created) VALUES('01M5JR2JK29KKMAA1T9MDNTPBP', 'wilbur', 'active', 0);
INSERT INTO user_names(name, user_id) VALUES('wilbur', '01M5JR2JK29KKMAA1T9MDNTPBP');
INSERT INTO user_names(name, user_id) VALUES('robert', '01M5JR2JK29KKMAA1T9MDNTPBP');`); err != nil {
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
	if a.Display != "" || a.Label() != "wilbur" {
		t.Fatalf("upgraded account display = %q label = %q", a.Display, a.Label())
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
	a, err := s.Create("keenan", "Keenan O'Brien", line, "test")
	if err != nil {
		t.Fatal(err)
	}

	copied := filepath.Join(t.TempDir(), "users.db")
	if err := s.Backup(copied); err != nil {
		t.Fatal(err)
	}
	other, err := Open(copied)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if got, ok := other.ResolveID("keenan"); !ok || got != a.ID {
		t.Fatalf("copied roster resolves keenan to %q,%v; want %s", got, ok, a.ID)
	}
	if _, _, ok := other.Lookup(fp); !ok {
		t.Fatal("copied roster lost the key")
	}
	if got := other.Label(a.ID); got != "Keenan O'Brien" {
		t.Fatalf("copied roster display = %q", got)
	}

	for _, absent := range []string{"system.git", "trusted_keys"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(s.Path()), absent)); err == nil {
			t.Fatalf("%s exists; the roster is supposed to be one database file", absent)
		}
	}
}

func TestInstanceAdminsAreExplicitAndAudited(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	alice := mustCreateBy(t, s, "alice", "operator")
	if s.IsAdmin(alice.ID) {
		t.Fatal("a new account is an instance admin")
	}
	if _, err := s.SetAdmin("alice", true, "operator"); err != nil {
		t.Fatal(err)
	}
	if !s.IsAdmin(alice.ID) {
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
	if _, err := s.Create("bob", "", bobKey, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAdmin("bob", true, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAdmin("alice", false, "operator"); err != nil {
		t.Fatal(err)
	}
	if s.IsAdmin(alice.ID) {
		t.Fatal("admin grant survived revocation")
	}
}

func TestLastInstanceAdminCannotBeRemoved(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	alice := mustCreateBy(t, s, "alice", "operator")
	bob := mustCreateBy(t, s, "bob", "operator")
	if _, err := s.SetAdmin(alice.ID, true, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAdmin(alice.ID, false, "operator"); err == nil {
		t.Fatal("revoked the last instance admin")
	}
	if _, err := s.Retire(alice.ID, "operator"); err == nil {
		t.Fatal("retired the last instance admin")
	}
	if _, err := s.SetAdmin(bob.ID, true, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAdmin(alice.ID, false, "operator"); err != nil {
		t.Fatalf("could not revoke an admin when another remained: %v", err)
	}
	if _, err := s.Retire(bob.ID, "operator"); err == nil {
		t.Fatal("retired the last instance admin after revoking the other")
	}
}

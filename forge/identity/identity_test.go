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

func TestCreateAccountAndAddKey(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	a, err := s.Create("keenan", "test")
	if err != nil {
		t.Fatal(err)
	}
	if !id.Valid(a.ID) {
		t.Fatalf("account id %q is not a ULID", a.ID)
	}
	line, wantFP := pubLine(t)
	fp, err := s.AddKey("keenan", line, "test")
	if err != nil {
		t.Fatal(err)
	}
	if fp != wantFP {
		t.Fatalf("fingerprint = %s, want %s", fp, wantFP)
	}
	accountID, name, ok := s.Lookup(fp)
	if !ok || accountID != a.ID || name != "keenan" {
		t.Fatalf("Lookup = %q,%q,%v; want %q,keenan,true", accountID, name, ok, a.ID)
	}
	if got, ok := s.ResolveID("keenan"); !ok || got != a.ID {
		t.Fatalf("ResolveID = %q,%v", got, ok)
	}
}

func TestMultipleKeysPerAccount(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	if _, err := s.Create("keenan", "test"); err != nil {
		t.Fatal(err)
	}
	var fps []string
	for i := 0; i < 3; i++ {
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
	for _, n := range []string{"alice", "bob"} {
		if _, err := s.Create(n, "test"); err != nil {
			t.Fatal(err)
		}
	}
	line, _ := pubLine(t)
	if _, err := s.AddKey("alice", line, "test"); err != nil {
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
	for _, n := range []string{"alice", "bob"} {
		if _, err := s.Create(n, "test"); err != nil {
			t.Fatal(err)
		}
	}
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
	if _, err := s.Create("alice", "test"); err != nil {
		t.Fatal(err)
	}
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
	if _, err := s.Create("keenan", "test"); err != nil {
		t.Fatal(err)
	}
	keepLine, keepFP := pubLine(t)
	dropLine, dropFP := pubLine(t)
	for _, l := range []string{keepLine, dropLine} {
		if _, err := s.AddKey("keenan", l, "test"); err != nil {
			t.Fatal(err)
		}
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
	a, err := s.Create("wilbur", "test")
	if err != nil {
		t.Fatal(err)
	}
	line, fp := pubLine(t)
	if _, err := s.AddKey("wilbur", line, "test"); err != nil {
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
	if _, err := s.Create("wilbur", "test"); err == nil {
		t.Fatalf("the retired name was reissued to a new account")
	} else if !strings.Contains(err.Error(), "cannot be reused") {
		t.Fatalf("unclear error: %v", err)
	}
	// The account itself still exists for display and history.
	if got, err := s.Find(a.ID); err != nil || got.Status != "retired" {
		t.Fatalf("Find after retire = %v, %v", got, err)
	}
}

// TestRenameKeepsTheIdAndReservesBothNames: the id is what ACLs and approvals
// hold, so a rename must not disturb it, and neither name may be reused.
func TestRenameKeepsTheIdAndReservesBothNames(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	a, err := s.Create("wilbur", "test")
	if err != nil {
		t.Fatal(err)
	}
	line, fp := pubLine(t)
	if _, err := s.AddKey("wilbur", line, "test"); err != nil {
		t.Fatal(err)
	}
	renamed, err := s.Rename("wilbur", "robert", "test")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.ID != a.ID {
		t.Fatalf("rename changed the id: %s -> %s", a.ID, renamed.ID)
	}
	if got, _, ok := s.Lookup(fp); !ok || got != a.ID {
		t.Fatalf("Lookup after rename = %q,%v; want %s", got, ok, a.ID)
	}
	if _, ok := s.ResolveID("wilbur"); ok {
		t.Fatal("the old name still resolves to an active account")
	}
	if got, ok := s.ResolveID("robert"); !ok || got != a.ID {
		t.Fatalf("new name does not resolve: %q,%v", got, ok)
	}
	// Both names stay reserved.
	if _, err := s.Create("wilbur", "test"); err == nil {
		t.Fatal("the former name was handed to a new account")
	}
	other, err := s.Create("dana", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(other.ID, "wilbur", "test"); err == nil {
		t.Fatal("another account took the former name")
	}
	// The old name still identifies the same account for display.
	if got, err := s.Find("wilbur"); err != nil || got.ID != a.ID {
		t.Fatalf("Find(former name) = %v, %v", got, err)
	}
}

func TestInvalidNamesRefused(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	for _, name := range []string{"Keenan", "has space", "a", "with/slash", "trailing."} {
		if _, err := s.Create(name, "test"); err == nil {
			t.Fatalf("%q accepted as a name", name)
		}
	}
}

// TestConcurrentAddsAllLand: key adds from concurrent goroutines each commit their
// own row, so none may be lost to a read-modify-write race.
func TestConcurrentAddsAllLand(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	if _, err := s.Create("keenan", "test"); err != nil {
		t.Fatal(err)
	}
	const n = 8
	lines := make([]string, n)
	for i := range lines {
		lines[i], _ = pubLine(t)
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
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
	if _, err := s.Create("keenan", "test"); err != nil {
		t.Fatal(err)
	}
	line, fp := pubLine(t)
	if _, err := s.AddKey("keenan", line, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename("keenan", "robert", "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveKey("robert", fp, "test"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.AuditPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	for _, want := range []string{"identity.create", "identity.add-key", "identity.rename", "identity.remove-key", fp} {
		if !strings.Contains(log, want) {
			t.Fatalf("audit log missing %q:\n%s", want, log)
		}
	}
}

// TestRosterIsOneDatabaseFile proves the backup story: the roster is a single
// SQLite file, and Backup takes a consistent copy of it without a system repo or
// a directory of key files beside it.
func TestRosterIsOneDatabaseFile(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	a, err := s.Create("keenan", "test")
	if err != nil {
		t.Fatal(err)
	}
	line, fp := pubLine(t)
	if _, err := s.AddKey(a.ID, line, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(a.ID, "robert", "test"); err != nil {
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
	if got, ok := other.ResolveID("robert"); !ok || got != a.ID {
		t.Fatalf("copied roster resolves robert to %q,%v; want %s", got, ok, a.ID)
	}
	if _, _, ok := other.Lookup(fp); !ok {
		t.Fatal("copied roster lost the key")
	}
	if want := []string{"keenan"}; !equal(other.Snapshot().ByID[a.ID].Former, want) {
		t.Fatalf("copied roster former names = %v, want %v", other.Snapshot().ByID[a.ID].Former, want)
	}

	for _, absent := range []string{"system.git", "trusted_keys"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(s.Path()), absent)); err == nil {
			t.Fatalf("%s exists; the roster is supposed to be one database file", absent)
		}
	}
}

func equal(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestInstanceAdminsAreExplicitAndAudited(t *testing.T) {
	t.Parallel()
	s := newStore(t)
	alice, err := s.Create("alice", "operator")
	if err != nil {
		t.Fatal(err)
	}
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
	if _, err := s.Create("bob", "operator"); err != nil {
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
	alice, err := s.Create("alice", "operator")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.Create("bob", "operator")
	if err != nil {
		t.Fatal(err)
	}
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

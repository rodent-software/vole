package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/id"
	"golang.org/x/crypto/ssh"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "system.git")
	if err := Init(dir); err != nil {
		t.Fatal(err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.AuditPath = filepath.Join(filepath.Dir(dir), "audit.log")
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
	s := newStore(t)
	if got := s.Snapshot().Count; got != 0 {
		t.Fatalf("count = %d, want 0", got)
	}
}

func TestMissingRepositoryIsAnError(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("Open succeeded on a missing repository")
	}
}

func TestCreateAccountAndAddKey(t *testing.T) {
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
	reopened, err := Open(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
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

// TestDuplicateKeyInGitFailsStartup covers a hand-written commit: two accounts
// claiming one key is ambiguous, so the roster must refuse to load.
func TestDuplicateKeyInGitFailsStartup(t *testing.T) {
	s := newStore(t)
	if _, err := s.Create("alice", "test"); err != nil {
		t.Fatal(err)
	}
	line, _ := pubLine(t)
	if _, err := s.AddKey("alice", line, "test"); err != nil {
		t.Fatal(err)
	}
	// Commit a second account by hand, bypassing AddKey.
	g := gitx.Open(s.Dir())
	newID, err := id.New(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	bad := fmt.Sprintf(`{"name":"bob","status":"active","created":"2026-10-22T00:00:00Z","keys":[{"fingerprint":"%s","type":"ssh-ed25519","line":%q}]}`,
		ssh.FingerprintSHA256(mustParse(t, line)), line)
	if _, err := gitx.CommitFiles(g, Ref, func(files map[string][]byte) error {
		files[Dir+"/"+newID+metaName] = []byte(bad)
		return nil
	}, "hand-written", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(g.Dir); err == nil {
		t.Fatal("ambiguous roster loaded; it must refuse to start")
	}
}

func TestRemoveKey(t *testing.T) {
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
	s := newStore(t)
	for _, name := range []string{"Keenan", "has space", "a", "with/slash", "trailing."} {
		if _, err := s.Create(name, "test"); err == nil {
			t.Fatalf("%q accepted as a name", name)
		}
	}
}

// TestConcurrentAddsAllLand exercises the CAS tree helper: the roster is a git
// ref, so concurrent writers must retry rather than lose each other's keys.
func TestConcurrentAddsAllLand(t *testing.T) {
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

func TestRosterHistoryIsInGit(t *testing.T) {
	s := newStore(t)
	a, err := s.Create("keenan", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rename(a.ID, "robert", "test"); err != nil {
		t.Fatal(err)
	}
	g := gitx.Open(s.Dir())
	log, err := g.Log(Ref, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) < 2 {
		t.Fatalf("commits = %d, want at least 2", len(log))
	}
	// HEAD must be main, or `git log` in the roster shows an unborn branch.
	if _, err := exec.Command("git", "-C", s.Dir(), "rev-parse", "--abbrev-ref", "HEAD").Output(); err != nil {
		t.Fatalf("roster HEAD is not resolvable: %v", err)
	}
	if !strings.Contains(log[0].Subject, "rename") {
		t.Fatalf("newest commit does not describe the rename: %q", log[0].Subject)
	}
}

func mustParse(t *testing.T, line string) ssh.PublicKey {
	t.Helper()
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

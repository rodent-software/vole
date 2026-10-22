package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "trusted_keys")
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
	if got := len(s.Snapshot().Users); got != 0 {
		t.Fatalf("users = %d, want 0", got)
	}
}

func TestMissingDirectoryIsAnError(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("Open succeeded on a missing directory")
	}
}

func TestCreateUserAndAddKey(t *testing.T) {
	s := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Snapshot().Users["keenan"]; !ok {
		t.Fatal("user missing after create")
	}
	line, wantFP := pubLine(t)
	fp, err := s.AddKey("keenan", line, "test")
	if err != nil {
		t.Fatal(err)
	}
	if fp != wantFP {
		t.Fatalf("fingerprint = %s, want %s", fp, wantFP)
	}
	if name, ok := s.Lookup(fp); !ok || name != "keenan" {
		t.Fatalf("Lookup = %q,%v", name, ok)
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, "keenan.keys"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), line) {
		t.Fatalf("key not written verbatim:\n%s", data)
	}
	if !strings.HasPrefix(string(data), "#") {
		t.Fatal("file has no explanatory header")
	}
}

func TestMultipleKeysPerUser(t *testing.T) {
	s := newStore(t)
	if err := s.Create("keenan"); err != nil {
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
	if got := len(s.Snapshot().Users["keenan"].Keys); got != 3 {
		t.Fatalf("keys = %d, want 3", got)
	}
	reopened, err := Open(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reopened.Snapshot().Users["keenan"].Keys); got != 3 {
		t.Fatalf("keys after reopen = %d, want 3", got)
	}
	for _, fp := range fps {
		if _, ok := reopened.Lookup(fp); !ok {
			t.Fatalf("key %s lost across reopen", fp)
		}
	}
}

func TestDuplicateKeyAcrossUsersRejected(t *testing.T) {
	s := newStore(t)
	for _, n := range []string{"alice", "bob"} {
		if err := s.Create(n); err != nil {
			t.Fatal(err)
		}
	}
	line, _ := pubLine(t)
	if _, err := s.AddKey("alice", line, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddKey("bob", line, "test"); err == nil {
		t.Fatal("same key accepted for a second user")
	} else if !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("unclear error: %v", err)
	}
}

// TestDuplicateKeyOnDiskFailsStartup covers a hand-edited directory: two files
// claiming the same key is ambiguous, so the roster must refuse to load.
func TestDuplicateKeyOnDiskFailsStartup(t *testing.T) {
	s := newStore(t)
	for _, n := range []string{"alice", "bob"} {
		if err := s.Create(n); err != nil {
			t.Fatal(err)
		}
	}
	line, _ := pubLine(t)
	if _, err := s.AddKey("alice", line, "test"); err != nil {
		t.Fatal(err)
	}
	// Hand-copy the same key into bob's file, bypassing AddKey.
	if err := os.WriteFile(filepath.Join(s.Dir, "bob.keys"), []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(s.Dir); err == nil {
		t.Fatal("ambiguous roster loaded; it must refuse to start")
	}
}

func TestRemoveKey(t *testing.T) {
	s := newStore(t)
	if err := s.Create("keenan"); err != nil {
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
	if _, ok := s.Lookup(dropFP); ok {
		t.Fatal("revoked key still authenticates")
	}
	if _, ok := s.Lookup(keepFP); !ok {
		t.Fatal("removing one key took the other with it")
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, "keenan.keys"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), dropLine) {
		t.Fatal("revoked key still on disk")
	}
	if !strings.Contains(string(data), keepLine) {
		t.Fatal("kept key vanished from disk")
	}
}

func TestUnparsableLineFailsStartup(t *testing.T) {
	s := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "keenan.keys"), []byte("this is not a key\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(s.Dir); err == nil {
		t.Fatal("roster with an unparsable key loaded; it must refuse to start")
	}
}

func TestNotesAndBlanksIgnored(t *testing.T) {
	s := newStore(t)
	line, fp := pubLine(t)
	content := "# a note\n\n   \n" + line + "\n# trailing note\n"
	if err := os.WriteFile(filepath.Join(s.Dir, "keenan.keys"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	re, err := Open(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := re.Lookup(fp); !ok {
		t.Fatal("key on a commented file was not loaded")
	}
	if got := len(re.Snapshot().Users["keenan"].Keys); got != 1 {
		t.Fatalf("keys = %d, want 1", got)
	}
}

func TestInvalidNamesRefused(t *testing.T) {
	s := newStore(t)
	for _, name := range []string{"Keenan", "has space", "a", "with/slash", "trailing."} {
		if err := s.Create(name); err == nil {
			t.Fatalf("%q accepted as a username", name)
		}
	}
	// A file named with an invalid user must also fail to load.
	if err := os.WriteFile(filepath.Join(s.Dir, "Bad Name.keys"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(s.Dir); err == nil {
		t.Fatal("invalid filename in the roster directory was accepted")
	}
}

// TestConcurrentAddsAllLand relies on append semantics: no read-modify-write, so
// there is no lost-update window.
func TestConcurrentAddsAllLand(t *testing.T) {
	s := newStore(t)
	if err := s.Create("keenan"); err != nil {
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
	final, err := Open(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(final.Snapshot().Users["keenan"].Keys); got != n {
		t.Fatalf("after concurrent adds: %d keys, want %d", got, n)
	}
}

func TestAuditLogRecordsChanges(t *testing.T) {
	s := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	line, fp := pubLine(t)
	if _, err := s.AddKey("keenan", line, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveKey("keenan", fp, "operator"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.AuditPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	for _, want := range []string{"identity.create", "keenan", "identity.add-key", "identity.remove-key", fp} {
		if !strings.Contains(log, want) {
			t.Fatalf("audit log missing %q:\n%s", want, log)
		}
	}
	if got := strings.Count(log, "\n"); got != 3 {
		t.Fatalf("audit lines = %d, want 3:\n%s", got, log)
	}
}

func TestAuditFailureDoesNotBlockChanges(t *testing.T) {
	s := newStore(t)
	s.AuditPath = filepath.Join(t.TempDir(), "missing-dir", "audit.log")
	if err := s.Create("keenan"); err != nil {
		t.Fatalf("create failed because the audit log was unwritable: %v", err)
	}
	line, _ := pubLine(t)
	if _, err := s.AddKey("keenan", line, "test"); err != nil {
		t.Fatalf("add-key failed because the audit log was unwritable: %v", err)
	}
}

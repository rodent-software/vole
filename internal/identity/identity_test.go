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

func newStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	sys := filepath.Join(dir, "system.git")
	if err := Init(sys); err != nil {
		t.Fatal(err)
	}
	s, err := Open(sys)
	if err != nil {
		t.Fatal(err)
	}
	return s, sys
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

func TestCreateUserAndAddKey(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	line, wantFP := pubLine(t)
	fp, err := s.AddKey("keenan", line, "test")
	if err != nil {
		t.Fatal(err)
	}
	if fp != wantFP {
		t.Fatalf("fingerprint = %s, want %s", fp, wantFP)
	}
	name, ok := s.Lookup(fp)
	if !ok || name != "keenan" {
		t.Fatalf("Lookup(%s) = %q,%v", fp, name, ok)
	}
	if got := len(s.Snapshot().Users["keenan"].Keys); got != 1 {
		t.Fatalf("key count = %d", got)
	}
}

func TestDuplicateKeyAcrossUsersRejected(t *testing.T) {
	s, _ := newStore(t)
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
		t.Fatal("the same key was accepted for a second user")
	} else if !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("unclear error: %v", err)
	}
}

func TestRemoveKeyRevokesAccess(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	line, fp := pubLine(t)
	if _, err := s.AddKey("keenan", line, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveKey("keenan", fp, "test"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Lookup(fp); ok {
		t.Fatal("revoked key still authenticates")
	}
}

func TestTreeLayoutIsTheSchema(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	line, _ := pubLine(t)
	if _, err := s.AddKey("keenan", line, "test"); err != nil {
		t.Fatal(err)
	}
	entries, err := s.Git.LsTreeR(UsersRef)
	if err != nil {
		t.Fatal(err)
	}
	var sawMeta, sawKey bool
	for _, e := range entries {
		if e.Name == "users/keenan/meta.json" {
			sawMeta = true
		}
		if strings.HasPrefix(e.Name, "users/keenan/keys/") && strings.HasSuffix(e.Name, ".pub") {
			sawKey = true
		}
	}
	if !sawMeta || !sawKey {
		t.Fatalf("unexpected tree: %+v", entries)
	}
}

// TestConcurrentAddsAllLand is the CAS guarantee: two stores editing the roster
// at once must not lose each other's writes.
func TestConcurrentAddsAllLand(t *testing.T) {
	s, sys := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	const n = 8
	lines := make([]string, n)
	for i := range lines {
		lines[i], _ = pubLine(t)
	}

	other, err := Open(sys)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			store := s
			if i%2 == 1 {
				store = other
			}
			_, errs[i] = store.AddKey("keenan", lines[i], "test")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("add %d: %v", i, err)
		}
	}
	final, err := Open(sys)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(final.Snapshot().Users["keenan"].Keys); got != n {
		t.Fatalf("after concurrent adds: %d keys, want %d (a CAS retry lost a write)", got, n)
	}
}

func TestReloadSeesExternalWrites(t *testing.T) {
	s, sys := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	line, fp := pubLine(t)

	other, err := Open(sys)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.AddKey("keenan", line, "test"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Lookup(fp); ok {
		t.Fatal("stale snapshot saw a key it should not have")
	}
	if err := s.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Lookup(fp); !ok {
		t.Fatal("Reload did not pick up the new key")
	}
}

// TestCorruptRosterFailsLoudly covers the corruption that is actually
// reachable. git itself refuses to point a branch ref at a non-commit, so the
// failure mode to guard is a commit whose roster files do not parse: without a
// hard error, Open would boot an instance with no usable users.
func TestCorruptRosterFailsLoudly(t *testing.T) {
	s, sys := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	old, err := s.Git.RevParseRaw(UsersRef)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := buildTree(s.Git, map[string][]byte{
		"users/broken/meta.json": []byte("{ this is not json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := s.Git.CommitTree(tree, old, "corrupt roster")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Git.UpdateRef(UsersRef, commit); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(sys); err == nil {
		t.Fatal("Open succeeded on an unparsable roster; it must refuse to start")
	}
}

// TestBranchRefCannotPointAtANonCommit documents the property we get for free by
// storing the roster on a branch rather than a custom ref.
func TestBranchRefCannotPointAtANonCommit(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	blob, err := s.Git.HashObject([]byte("not a commit"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Git.UpdateRef(UsersRef, blob); err == nil {
		t.Fatal("git allowed a branch ref to point at a blob")
	}
}

func TestDisabledUserCannotAuthenticate(t *testing.T) {
	s, sys := newStore(t)
	if err := s.Create("keenan"); err != nil {
		t.Fatal(err)
	}
	line, fp := pubLine(t)
	if _, err := s.AddKey("keenan", line, "test"); err != nil {
		t.Fatal(err)
	}
	u := s.Snapshot().Users["keenan"]
	u.Disabled = true
	if _, ok := s.Lookup(fp); ok {
		t.Fatal("disabled user still authenticates")
	}
	_ = sys
}

func TestInitIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	sys := filepath.Join(dir, "system.git")
	if err := Init(sys); err != nil {
		t.Fatal(err)
	}
	if err := Init(sys); err != nil {
		t.Fatalf("second Init: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sys, "HEAD")); err != nil {
		t.Fatal(err)
	}
}

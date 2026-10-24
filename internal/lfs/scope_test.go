package lfs

// Scoping, which is a security property and therefore needs a test that fails if someone
// makes the store convenient again.
//
// The rule: an object is fetchable only through a repository that has a link to it. The
// pool is shared, so bytes are still stored once, but knowing a sha256 is no longer
// enough to read somebody else's artifact.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"testing"
)

func oidFor(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestAnObjectIsInvisibleToARepositoryThatDoesNotHoldIt(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir(), 1<<20)
	secret := []byte("an unreleased asset")
	oid := oidFor(secret)

	if _, _, err := s.Put("private", oid, int64(len(secret)), bytes.NewReader(secret)); err != nil {
		t.Fatal(err)
	}

	// The repository that uploaded it can read it.
	if _, size, err := s.Open("private", oid); err != nil || size != int64(len(secret)) {
		t.Fatalf("the owning repository cannot read its own object: %v", err)
	}
	// Any other repository cannot, even though the bytes are in the same store and the
	// id is known exactly.
	for _, other := range []string{"public", ""} {
		if other == "" {
			continue
		}
		if s.Has(other, oid) {
			t.Fatalf("%q can see an object it was never given", other)
		}
		if _, _, err := s.Open(other, oid); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%q read another repository's object: %v", other, err)
		}
		if _, err := s.Stat(other, oid); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%q stat'd another repository's object: %v", other, err)
		}
	}
}

// Two repositories may hold the same bytes. That is one copy on disk and two links, so
// isolation does not cost deduplication.
func TestTwoRepositoriesShareOneCopyOfTheBytes(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := New(root, 1<<20)
	artifact := []byte("a release artifact both projects use")
	oid := oidFor(artifact)

	if _, created, err := s.Put("alpha", oid, int64(len(artifact)), bytes.NewReader(artifact)); err != nil || !created {
		t.Fatalf("first put: created=%v err=%v", created, err)
	}
	// The second repository uploads the same bytes: no new storage, but a link, and
	// `created` speaks for *this* repository rather than for the pool.
	if _, created, err := s.Put("beta", oid, int64(len(artifact)), bytes.NewReader(artifact)); err != nil || !created {
		t.Fatalf("second put: created=%v err=%v", created, err)
	}
	if _, created, err := s.Put("beta", oid, int64(len(artifact)), bytes.NewReader(artifact)); err != nil || created {
		t.Fatalf("re-putting the same object reported created=%v", created)
	}

	pool, err := os.Stat(s.ObjectPath(oid))
	if err != nil {
		t.Fatal(err)
	}
	link, err := os.Stat(s.RepoPath("beta", oid))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(pool, link) {
		t.Fatal("the second repository copied the bytes instead of linking them")
	}

	// Dropping one repository's link leaves the other's data intact.
	if err := s.Unlink("alpha", oid); err != nil {
		t.Fatal(err)
	}
	if s.Has("alpha", oid) {
		t.Fatal("alpha still holds the object after being unlinked")
	}
	if !s.Has("beta", oid) {
		t.Fatal("unlinking alpha removed beta's object")
	}
}

// A hard link is the mechanism, so a rename of the repository has to move the namespace
// with it or every fetch 404s.
func TestRenamingARepositoryMovesItsNamespace(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir(), 1<<20)
	data := []byte("bytes")
	oid := oidFor(data)
	if _, _, err := s.Put("before", oid, int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameRepo("before", "after"); err != nil {
		t.Fatal(err)
	}
	if !s.Has("after", oid) {
		t.Fatal("the renamed repository cannot fetch its own object")
	}
	if s.Has("before", oid) {
		t.Fatal("the old name still serves the object")
	}
	// Renaming a repository with no objects is not an error.
	if err := s.RenameRepo("nothing-here", "nor-here"); err != nil {
		t.Fatalf("renaming an empty repository failed: %v", err)
	}
}

// A repository name is a directory name, so a path that could escape the namespace is
// refused rather than creating something outside the store.
func TestRepositoryNamesCannotEscapeTheNamespace(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir(), 1<<20)
	data := []byte("bytes")
	oid := oidFor(data)
	for _, bad := range []string{"", ".", "..", "a/b", "a\x00b"} {
		if _, _, err := s.Put(bad, oid, int64(len(data)), bytes.NewReader(data)); err == nil {
			t.Fatalf("%q was accepted as a repository name", bad)
		}
		if err := s.Link(bad, oid); err == nil {
			t.Fatalf("Link accepted %q", bad)
		}
	}
}

// Remove means gone: it takes the pool's bytes and every repository's link, because a
// sweep that reported an object removed while leaving something fetchable is worse than
// one that failed.
func TestRemoveTakesEveryLink(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir(), 1<<20)
	data := []byte("bytes")
	oid := oidFor(data)
	for _, repo := range []string{"one", "two"} {
		if _, _, err := s.Put(repo, oid, int64(len(data)), bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Remove(oid); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"one", "two"} {
		if s.Has(repo, oid) {
			t.Fatalf("%s can still fetch a removed object", repo)
		}
	}
	if _, err := os.Stat(s.ObjectPath(oid)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the pool still holds a removed object: %v", err)
	}
}

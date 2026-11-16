package lfs

// A lock is a claim on a path, held until released. These tests pin the three things a
// forge can get wrong: two people must not both hold one path, a path must mean one
// thing however it was typed, and releasing somebody else's lock must be a decision
// somebody made rather than an accident.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) *LockStore {
	t.Helper()
	s, err := OpenLocks(filepath.Join(t.TempDir(), "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestPathsAreNormalizedSoOneFileHasOneLock(t *testing.T) {
	s := newStore(t)
	now := time.Now().UTC()

	first, err := s.Create("repo", "art/hero.psd", "refs/heads/main", "acct-a", now)
	if err != nil {
		t.Fatal(err)
	}
	// The same file, spelled the way a person might. It must be the same lock, or two
	// people hold one file and neither push is refused.
	for _, spelling := range []string{"./art/hero.psd", "art//hero.psd", "art/./hero.psd", " art/hero.psd "} {
		held, err := s.Create("repo", spelling, "refs/heads/main", "acct-b", now)
		if !errors.Is(err, ErrLockConflict) {
			t.Fatalf("%q created a second lock (err %v)", spelling, err)
		}
		if held.ID != first.ID {
			t.Fatalf("%q conflicted with %s, want %s", spelling, held.ID, first.ID)
		}
	}

	// A path that is not a repository path is refused rather than stored.
	for _, bad := range []string{"", "   ", "/etc/passwd", "../outside", "a/../../b", "a\\b", "a\x00b"} {
		if _, err := s.Create("repo", bad, "", "acct-a", now); err == nil {
			t.Fatalf("%q was accepted as a lock path", bad)
		}
	}
}

// The path a repository is under is part of the key: two repositories may each lock
// `art.psd`, and that is not a conflict.
func TestLocksArePerRepository(t *testing.T) {
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Create("repo-a", "art.psd", "", "a", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("repo-b", "art.psd", "", "b", now); err != nil {
		t.Fatalf("the same path in another repository was refused: %v", err)
	}
	paths, err := s.Paths("repo-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || paths["art.psd"].Owner != "a" {
		t.Fatalf("repo-a holds %+v", paths)
	}
}

func TestOnlyTheHolderOrForceCanRelease(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenLocks(filepath.Join(dir, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	audit := filepath.Join(dir, "audit.log")
	s.AuditPath = audit
	now := time.Now().UTC()

	l, err := s.Create("repo", "art.psd", "", "owner", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Unlock("repo", l.ID, "stranger", false, now); !errors.Is(err, ErrLockNotOwner) {
		t.Fatalf("a stranger released a lock without force: %v", err)
	}
	// Still held after the refusal.
	if got, err := s.Get("repo", l.ID); err != nil || got == nil {
		t.Fatalf("the lock did not survive a refused release: %v %v", got, err)
	}

	// Force is the caller's decision, and the caller decided true.
	if _, err := s.Unlock("repo", l.ID, "admin", true, now); err != nil {
		t.Fatalf("force release failed: %v", err)
	}
	if got, err := s.Get("repo", l.ID); err != nil || got != nil {
		t.Fatalf("the lock survived a force release: %v %v", got, err)
	}
	// An override nobody can find is not an override.
	line, err := os.ReadFile(audit)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(line), "lock.override\tadmin\trepo\tunlocked art.psd, held by owner") {
		t.Fatalf("the override was not audited: %q", line)
	}

	// The holder releasing their own lock is normal and is not audited.
	l2, err := s.Create("repo", "other.psd", "", "owner", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Unlock("repo", l2.ID, "owner", false, now); err != nil {
		t.Fatal(err)
	}
	line, _ = os.ReadFile(audit)
	if strings.Count(string(line), "unlocked") != 1 {
		t.Fatalf("a normal release was audited: %q", line)
	}

	if _, err := s.Unlock("repo", "01NOSUCHLOCK", "owner", false, now); !errors.Is(err, ErrLockNotFound) {
		t.Fatalf("releasing a missing lock: %v", err)
	}
}

func TestVerifyPartitionsByOwner(t *testing.T) {
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Create("repo", "mine.psd", "", "me", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("repo", "theirs.psd", "", "them", now); err != nil {
		t.Fatal(err)
	}
	// A lock taken on another branch is still shown: the client needs to know before it
	// pushes, and single-branch locking does not partition by ref.
	if _, err := s.Create("repo", "branchy.psd", "refs/heads/feature", "them", now); err != nil {
		t.Fatal(err)
	}
	ours, theirs, err := s.Verify("repo", "me", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ours) != 1 || ours[0].Path != "mine.psd" {
		t.Fatalf("ours = %+v", ours)
	}
	if len(theirs) != 2 {
		t.Fatalf("theirs = %+v", theirs)
	}
}

func TestListPagesWithoutDrifting(t *testing.T) {
	s := newStore(t)
	now := time.Now().UTC()
	for _, p := range []string{"a.psd", "b.psd", "c.psd"} {
		if _, err := s.Create("repo", p, "", "me", now); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 5; page++ {
		found, next, err := s.List("repo", LockFilter{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range found {
			if seen[l.Path] {
				t.Fatalf("%s was returned twice", l.Path)
			}
			seen[l.Path] = true
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 3 {
		t.Fatalf("paging saw %d of 3 locks: %v", len(seen), seen)
	}

	// A limit above the cap is clamped rather than refused, and a filter selects.
	found, _, err := s.List("repo", LockFilter{Path: "./b.psd", Limit: 100000})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Path != "b.psd" {
		t.Fatalf("path filter returned %+v", found)
	}
}

func TestForgettingARepositoryDropsItsLocks(t *testing.T) {
	s := newStore(t)
	now := time.Now().UTC()
	if _, err := s.Create("repo", "a.psd", "", "me", now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("other", "a.psd", "", "me", now); err != nil {
		t.Fatal(err)
	}
	n, err := s.ForgetRepo("repo")
	if err != nil || n != 1 {
		t.Fatalf("forgot %d locks, err %v", n, err)
	}
	if paths, _ := s.Paths("repo"); len(paths) != 0 {
		t.Fatalf("locks survived: %+v", paths)
	}
	if paths, _ := s.Paths("other"); len(paths) != 1 {
		t.Fatalf("another repository's locks were forgotten: %+v", paths)
	}
}

// An override is a privilege, and a privilege that cannot be recorded is not
// granted: the lock survives a release the log refused to accept.
func TestForcedUnlockIsRefusedWhenTheLogCannotBeWritten(t *testing.T) {
	s := newStore(t)
	now := time.Now().UTC()
	l, err := s.Create("repo", "art.psd", "", "owner", now)
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.AuditPath = filepath.Join(blocker, "audit.log")
	if _, err := s.Unlock("repo", l.ID, "admin", true, now); err == nil {
		t.Fatal("a forced unlock succeeded with an unwritable audit log")
	}
	if got, err := s.Get("repo", l.ID); err != nil || got == nil {
		t.Fatalf("the lock was released anyway: %v %v", got, err)
	}
}

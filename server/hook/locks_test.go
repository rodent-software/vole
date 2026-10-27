package hook

// Locks at the push boundary. git-lfs checks locks on the client, which is a courtesy:
// a plain `git push` walks past it. These tests are about the server-side rule, because
// that is the one that cannot be turned off.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/core/lfs"
)

// lockRepo takes a lock on path for owner in the fixture's repository.
func (f *fixture) lockRepo(t *testing.T, path, owner string) *lfs.LockStore {
	t.Helper()
	store, err := lfs.OpenLocks(f.usersDB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if _, err := store.Create(f.m.ID, path, "", owner, time.Now().UTC()); err != nil {
		t.Fatalf("locking %s: %v", path, err)
	}
	return store
}

func TestAPushThatChangesALockedPathIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.lockRepo(t, "readme.md", "somebody-else")

	code, out := f.run("writer", "refs/heads/main", 0)
	if code == 0 {
		t.Fatalf("a push over another account's lock was accepted:\n%s", out)
	}
	// The refusal has to name the holder and the way out: "locked" alone leaves the
	// person with no next step.
	for _, want := range []string{"readme.md", "locked by", "git lfs unlock"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the refusal does not mention %q:\n%s", want, out)
		}
	}
}

// The lock guards the paths the push writes — not everything in the tree.
func TestALockOnAnotherPathDoesNotBlock(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.lockRepo(t, "art/hero.psd", "somebody-else")

	if code, out := f.run("writer", "refs/heads/main", 0); code != 0 {
		t.Fatalf("a push that touched no locked path was refused:\n%s", out)
	}
}

// Holding the lock is the whole point, so your own lock never blocks you.
func TestYourOwnLockDoesNotBlockYourPush(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.lockRepo(t, "readme.md", "writer")

	if code, out := f.run("writer", "refs/heads/main", 0); code != 0 {
		t.Fatalf("a push over your own lock was refused:\n%s", out)
	}
}

// An admin may override, because a lock whose holder has left would otherwise make a
// path unpushable forever — but the override is audited, the same as a force-push.
func TestAdminOverrideIsAudited(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.lockRepo(t, "readme.md", "somebody-else")
	audit := filepath.Join(t.TempDir(), "audit.log")

	var out strings.Builder
	cfg := Config{Actor: "owner", AuditPath: audit}
	cfg.RepoDir = f.m.Dir
	cfg.UsersDB = f.usersDB
	cfg.In = strings.NewReader(git.ZeroSHA + " " + f.head + " refs/heads/main\n")
	cfg.Out = &out
	if code := PreReceive(cfg); code != 0 {
		t.Fatalf("an admin was blocked by a lock:\n%s", out.String())
	}
	line, err := os.ReadFile(audit)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(line), "lock.override\towner\tdemo\t") || !strings.Contains(string(line), "readme.md") {
		t.Fatalf("the override was not audited: %q", line)
	}
}

// An override that cannot be recorded is not an override. The push is refused,
// because the alternative is a lock released with nothing to point at.
func TestAdminOverrideIsRefusedWhenTheLogCannotBeWritten(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	f.lockRepo(t, "readme.md", "somebody-else")
	blocker := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	cfg := Config{Actor: "owner", AuditPath: filepath.Join(blocker, "audit.log")}
	cfg.RepoDir = f.m.Dir
	cfg.UsersDB = f.usersDB
	cfg.In = strings.NewReader(git.ZeroSHA + " " + f.head + " refs/heads/main\n")
	cfg.Out = &out
	if code := PreReceive(cfg); code == 0 {
		t.Fatalf("the override was granted without a record:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "cannot record the lock override") {
		t.Fatalf("the refusal does not say why:\n%s", out.String())
	}
}

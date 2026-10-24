package lfs

// The lock half of the SSH transfer, spoken the way git-lfs speaks it. The shapes here
// are the adapter's (git-lfs docs/proposals/ssh_adapter.md): `lock` answers 201 with the
// created lock's arguments, 409 with the *conflicting* one, `list-lock` answers with a
// header and then five lines per lock, and `unlock` takes the id in the command line
// rather than as an argument.
//
// What these tests can prove is that this implementation matches the document. What they
// cannot prove is that a shipped git-lfs agrees with it — that needs the real client, and
// git-lfs is not installed here — so that risk is stated where it is made rather than
// hidden behind a green suite.

import (
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/locks"
)

// lockSession starts a session with a lock table and completes the version handshake,
// returning the capabilities it was offered so a test can assert on them.
func lockSession(t *testing.T, op string, canWrite bool) (*wire, []string, *locks.Store) {
	t.Helper()
	lockStore, err := locks.Open(filepath.Join(t.TempDir(), "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lockStore.Close() })
	tr := &Transfer{
		Store:     New(t.TempDir(), 1<<20),
		Repo:      "demo",
		RepoID:    "repo-id",
		AccountID: "acct-a",
		CanRead:   true,
		CanWrite:  canWrite,
		Locks:     lockStore,
		Names: func(id string) string {
			if id == "acct-a" {
				return "keenan"
			}
			return "wilbur"
		},
	}
	clientConn, serverConn := net.Pipe()
	go func() { _ = tr.Serve(op, serverConn, serverConn) }()
	t.Cleanup(func() { clientConn.Close(); serverConn.Close() })

	c := newWire(t, clientConn, clientConn)
	caps := c.capabilities()
	c.send("version 1")
	if code, _, _ := c.status(); code != 200 {
		t.Fatalf("version negotiation answered %d", code)
	}
	return c, caps, lockStore
}

// argOf is the `key=value` lookup a client does on a status frame.
func argOf(args []string, key string) string {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, key+"="); ok {
			return v
		}
	}
	return ""
}

// Advertising `locking` is a promise: a client that reads it offers `git lfs lock`, so
// the capability has to follow whether there is a lock table to answer with.
func TestLockingIsAdvertisedOnlyWhenOffered(t *testing.T) {
	t.Parallel()
	tr := &Transfer{Store: New(t.TempDir(), 1<<20), Repo: "demo", CanRead: true, CanWrite: true}
	clientConn, serverConn := net.Pipe()
	go func() { _ = tr.Serve("upload", serverConn, serverConn) }()
	defer clientConn.Close()
	defer serverConn.Close()
	if caps := newWire(t, clientConn, clientConn).capabilities(); contains(caps, "locking") {
		t.Fatalf("locking advertised with no lock table: %v", caps)
	}

	_, caps, _ := lockSession(t, "upload", true)
	if !contains(caps, "version=1") || !contains(caps, "locking") {
		t.Fatalf("capabilities = %v, want version=1 and locking", caps)
	}
}

func TestLockAnswersWithTheLockAndThenConflicts(t *testing.T) {
	t.Parallel()
	c, _, _ := lockSession(t, "upload", true)

	c.send("lock", "path=art/hero.psd", "refname=refs/heads/main")
	code, args, _ := c.status()
	if code != 201 {
		t.Fatalf("lock = %d, want 201", code)
	}
	for _, key := range []string{"id", "path", "locked-at", "ownername"} {
		if argOf(args, key) == "" {
			t.Fatalf("the created lock has no %s: %v", key, args)
		}
	}
	if argOf(args, "path") != "art/hero.psd" || argOf(args, "ownername") != "keenan" {
		t.Fatalf("lock = %v", args)
	}
	// locked-at is RFC 3339: the HTTP API uses it, so a client can parse either endpoint.
	if _, err := time.Parse(time.RFC3339, argOf(args, "locked-at")); err != nil {
		t.Fatalf("locked-at %q is not RFC 3339: %v", argOf(args, "locked-at"), err)
	}
	firstID := argOf(args, "id")

	// The same path again is 409, and the arguments name the lock in the way — the
	// client shows the holder's name, so "already locked" without one is a dead end.
	c.send("lock", "path=./art/hero.psd")
	code, args, lines := c.status()
	if code != 409 {
		t.Fatalf("second lock = %d, want 409", code)
	}
	if argOf(args, "id") != firstID || argOf(args, "ownername") != "keenan" {
		t.Fatalf("the conflict does not name the held lock: %v", args)
	}
	if len(lines) == 0 || !strings.Contains(strings.Join(lines, " "), "locked by") {
		t.Fatalf("the 409 has no explanation: %v", lines)
	}

	// A path that is not a repository path is a request error, not a lock on nothing.
	c.send("lock", "path=../escape")
	if code, _, _ := c.status(); code != 422 {
		t.Fatalf("an escaping path answered %d, want 422", code)
	}
}

func TestListLockPartitionsByOwner(t *testing.T) {
	t.Parallel()
	c, _, lockStore := lockSession(t, "upload", true)

	c.send("lock", "path=mine.psd")
	c.status()
	// A second account's lock written straight to the table: the wire cannot switch
	// identity, and what is under test is the partition, not creation.
	if _, err := lockStore.Create("repo-id", "theirs.psd", "", "acct-b", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	c.send("list-lock")
	code, args, lines := c.status()
	if code != 200 {
		t.Fatalf("list-lock = %d", code)
	}
	if argOf(args, "next-cursor") != "" {
		t.Fatalf("one page of two locks reported a cursor: %v", args)
	}
	// Five lines per lock, each repeating its id so a client can group without state.
	if len(lines) != 10 {
		t.Fatalf("got %d lock lines, want 10:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"lock ", "path ", "locked-at ", "ownername ", "owner "} {
		if !strings.Contains(joined, want) {
			t.Fatalf("lock specs are missing %q:\n%s", want, joined)
		}
	}
	// Ours and theirs both appear, and each names its holder.
	if !strings.Contains(joined, " ours") || !strings.Contains(joined, " theirs") {
		t.Fatalf("the specs do not partition owners:\n%s", joined)
	}
	if !strings.Contains(joined, "wilbur") || !strings.Contains(joined, "keenan") {
		t.Fatalf("the specs do not name holders:\n%s", joined)
	}

	// Filtering by path is the shape a pre-push check uses.
	c.send("list-lock", "path=mine.psd")
	_, _, filtered := c.status()
	if len(filtered) != 5 || !strings.Contains(strings.Join(filtered, "\n"), "mine.psd") {
		t.Fatalf("path filter returned:\n%s", strings.Join(filtered, "\n"))
	}
}

func TestUnlockReleasesOnlyYourOwn(t *testing.T) {
	t.Parallel()
	c, _, lockStore := lockSession(t, "upload", true)

	c.send("lock", "path=art.psd")
	code, args, _ := c.status()
	if code != 201 {
		t.Fatalf("lock = %d", code)
	}
	lockID := argOf(args, "id")

	c.send("unlock " + lockID)
	if code, _, _ := c.status(); code != 200 {
		t.Fatalf("unlock = %d, want 200", code)
	}
	c.send("unlock " + lockID)
	if code, _, _ := c.status(); code != 404 {
		t.Fatalf("unlocking a released lock = %d, want 404", code)
	}

	// Another account's lock needs force *and* the authorization to use it: a non-admin
	// asking for force gets a refusal, not a release.
	if _, err := lockStore.Create("repo-id", "theirs.psd", "", "acct-b", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	held, err := lockStore.Paths("repo-id")
	if err != nil {
		t.Fatal(err)
	}
	c.send("unlock "+held["theirs.psd"].ID, "force=true")
	if code, _, _ := c.status(); code != 403 {
		t.Fatalf("a non-admin force-unlocked another account's lock: %d", code)
	}
	if got, _ := lockStore.Get("repo-id", held["theirs.psd"].ID); got == nil {
		t.Fatal("the refused release removed the lock anyway")
	}
}

// A read-only session may list locks — a reader decides whether to fetch by seeing what
// is held — but may not take or release one.
func TestADownloadSessionCannotWriteLocks(t *testing.T) {
	t.Parallel()
	c, _, _ := lockSession(t, "download", false)

	c.send("lock", "path=art.psd")
	if code, _, _ := c.status(); code != 403 {
		t.Fatalf("a read-only session took a lock: %d", code)
	}
	c.send("list-lock")
	if code, _, _ := c.status(); code != 200 {
		t.Fatalf("a read-only session could not list locks: %d", code)
	}
}

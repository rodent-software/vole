package cache

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The namespace is the only thing separating one repository's cache from another's,
// and an untrusted branch's from a protected one's, so the layout is a security
// property and not an implementation detail.
func TestNamespaceSeparatesReposAndTrust(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	direct := Namespace(root, "demo", "direct", ImageKey("abc123", ""))
	contrib := Namespace(root, "demo", "contrib", ImageKey("abc123", ""))
	other := Namespace(root, "other", "direct", ImageKey("abc123", ""))

	if direct == contrib || direct == other || contrib == other {
		t.Fatalf("namespaces collide:\n%s\n%s\n%s", direct, contrib, other)
	}
	for _, ns := range []string{direct, contrib, other} {
		if filepath.Dir(filepath.Dir(filepath.Dir(ns))) != root {
			t.Fatalf("%s is not three levels under %s", ns, root)
		}
	}
}

// A definition's digest and a registry reference must not land on the same key,
// and a reference full of slashes and colons must still be one path component.
func TestImageKey(t *testing.T) {
	t.Parallel()
	a := ImageKey("0123456789abcdef0123", "")
	if a != "file-0123456789abcdef" {
		t.Fatalf("digest key = %q", a)
	}
	b := ImageKey("", "golang:1.27-bookworm")
	c := ImageKey("", "golang:1.27-bookworm")
	if b != c {
		t.Fatalf("the same reference produced two keys: %q and %q", b, c)
	}
	if b != filepath.Base(b) {
		t.Fatalf("key %q is not a single path component", b)
	}
	if d := ImageKey("", "golang:1.28-bookworm"); d == b {
		t.Fatalf("two references produced the same key %q", b)
	}
}

func TestParseSize(t *testing.T) {
	t.Parallel()
	for input, want := range map[string]int64{
		"1":      1,
		"512K":   512 << 10,
		"512KiB": 512 << 10,
		"100MB":  100 << 20,
		"5G":     5 << 30,
		"5GiB":   5 << 30,
		"2T":     2 << 40,
		" 64 M ": 64 << 20,
	} {
		got, err := ParseSize(input)
		if err != nil || got != want {
			t.Errorf("ParseSize(%q) = %d, %v; want %d", input, got, err, want)
		}
	}
	for _, bad := range []string{"", "0", "-1", "five", "5X", "G", "1.5G"} {
		if _, err := ParseSize(bad); err == nil {
			t.Errorf("ParseSize(%q) was accepted", bad)
		}
	}
}

// A namespace is the eviction unit. Trimming must drop the least recently written
// one entirely, including directories a compiler made read-only.
func TestTrimDropsTheOldestNamespaceWhole(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	mk := func(repo, image string, bytes int, age time.Duration, readOnly bool) string {
		ns := Namespace(root, repo, "direct", image)
		if err := os.MkdirAll(ns, 0o755); err != nil {
			t.Fatal(err)
		}
		// Two files, one in a read-only directory: the shape a Go cache has.
		sub := filepath.Join(ns, "locked")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{filepath.Join(ns, "a"), filepath.Join(sub, "b")} {
			if err := os.WriteFile(p, make([]byte, bytes/2), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		when := time.Now().Add(-age)
		_ = os.Chtimes(filepath.Join(ns, "a"), when, when)
		_ = os.Chtimes(filepath.Join(sub, "b"), when, when)
		if readOnly {
			if err := os.Chmod(sub, 0o555); err != nil {
				t.Fatal(err)
			}
			// The namespace is expected to be removed by the test; if it is not, the
			// failure is the assertion, not a cleanup error.
			t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
		}
		return ns
	}

	old := mk("old", "ref-a", 1000, 2*time.Hour, true)
	fresh := mk("fresh", "ref-b", 1000, time.Minute, false)

	// Under the cap: nothing goes.
	if removed, err := Trim(root, 4000); err != nil || removed != 0 {
		t.Fatalf("trim under the cap = %d, %v", removed, err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("a namespace was removed under the cap: %v", err)
	}

	// Half the cap: the older namespace goes, whole, read-only parts included.
	if removed, err := Trim(root, 1500); err != nil || removed != 1000 {
		t.Fatalf("trim = %d, %v; want 1000 bytes", removed, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the oldest namespace survived: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("the newest namespace was removed: %v", err)
	}
}

// A namespace is aged by the work it holds, not by when its tree was unpacked.
// Directories are created when a cache is extracted, so counting their mtimes let a
// two-hour-old cache outlive a one-hour-old one. That is the shape of the failure
// that made this test pass on ext4 and fail on a runner.
func TestTrimOrdersByContentNotDirectories(t *testing.T) {
	t.Parallel()
	root := t.TempDir()

	mk := func(repo, image string, content, dirs time.Time) string {
		ns := Namespace(root, repo, "direct", image)
		if err := os.MkdirAll(ns, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(ns, "a")
		if err := os.WriteFile(p, make([]byte, 1000), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, content, content); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(ns, dirs, dirs); err != nil {
			t.Fatal(err)
		}
		return ns
	}

	now := time.Now()
	old := mk("old", "ref-a", now.Add(-2*time.Hour), now)
	fresh := mk("fresh", "ref-b", now.Add(-time.Hour), now.Add(-time.Hour))

	if removed, err := Trim(root, 1500); err != nil || removed != 1000 {
		t.Fatalf("trim = %d, %v; want 1000 bytes", removed, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the older content survived because its directory was touched later: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("the newer content was removed: %v", err)
	}
}

// Two namespaces written at the same instant must not be ordered by chance: the same
// one goes on every pass, so a runner sharing a directory does not evict a different
// cache depending on which way the sort fell.
func TestTrimBreaksATieDeterministically(t *testing.T) {
	t.Parallel()
	when := time.Now().Add(-time.Hour).Truncate(time.Second)
	victim := ""
	for run := 0; run < 20; run++ {
		root := t.TempDir()
		var built []string
		for _, image := range []string{"ref-a", "ref-b"} {
			ns := Namespace(root, "demo", "direct", image)
			if err := os.MkdirAll(ns, 0o755); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(ns, "a")
			if err := os.WriteFile(p, make([]byte, 1000), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{p, ns} {
				if err := os.Chtimes(path, when, when); err != nil {
					t.Fatal(err)
				}
			}
			built = append(built, ns)
		}
		if removed, err := Trim(root, 1500); err != nil || removed != 1000 {
			t.Fatalf("run %d: trim = %d, %v; want 1000 bytes", run, removed, err)
		}
		gone := ""
		for _, ns := range built {
			if _, err := os.Stat(ns); os.IsNotExist(err) {
				gone = ns
			}
		}
		if gone == "" {
			t.Fatalf("run %d: nothing was removed", run)
		}
		if victim == "" {
			victim = gone
			continue
		}
		// t.TempDir makes a new root per run, so compare the namespace that went,
		// not where it was: the same name must be evicted every time.
		if filepath.Base(gone) != filepath.Base(victim) {
			t.Fatalf("run %d evicted %s, the first run evicted %s",
				run, filepath.Base(gone), filepath.Base(victim))
		}
	}
}

// Clear is what --no-cache uses: the directory stays mounted, but nothing survives.
func TestClearRemovesEverything(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, repo := range []string{"a", "b"} {
		ns := Namespace(root, repo, "direct", "ref-x")
		if err := os.MkdirAll(filepath.Join(ns, "locked"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ns, "locked", "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(ns, "locked"), 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(ns, "locked"), 0o755) })
	}
	if err := Clear(root); err != nil {
		t.Fatalf("clear: %v", err)
	}
	// The lock files under .locks are bookkeeping, not cache content: they stay,
	// because removing one races with the next holder opening it. Everything a job
	// could have written is gone.
	var survived []string
	for _, m := range globAll(t, filepath.Join(root, "*", "*", "*")) {
		if !strings.Contains(m, string(filepath.Separator)+".locks"+string(filepath.Separator)) {
			survived = append(survived, m)
		}
	}
	if len(survived) != 0 {
		t.Fatalf("namespaces survived Clear: %v", survived)
	}
}

// globAll is filepath.Glob for a test, which turns a bad pattern into a failure
// rather than a silently empty list.
func globAll(t *testing.T, pattern string) []string {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %q: %v", pattern, err)
	}
	return matches
}

func TestTrimIsANoOpWithoutACap(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	ns := Namespace(root, "demo", "direct", "ref-a")
	if err := os.MkdirAll(ns, 0o755); err != nil {
		t.Fatal(err)
	}
	if removed, err := Trim(root, 0); removed != 0 || err != nil {
		t.Fatalf("trim with no cap = %d, %v", removed, err)
	}
	if _, err := os.Stat(ns); err != nil {
		t.Fatalf("a namespace was removed with no cap set: %v", err)
	}
}

// writeNamespace fills a namespace with one file of the given size and stamps it
// with an age, which is what Trim sorts by.
func writeNamespace(t *testing.T, ns string, bytes int, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(ns, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(ns, "content")
	if err := os.WriteFile(file, make([]byte, bytes), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(file, when, when); err != nil {
		t.Fatal(err)
	}
}

// A job holds its namespace while it runs, so a trim that reaches it must move on
// to the next candidate rather than delete a module cache out from under a build.
func TestTrimSkipsANamespaceInUse(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	old := Namespace(root, "old", "direct", "ref-a")
	fresh := Namespace(root, "fresh", "direct", "ref-b")
	writeNamespace(t, old, 1000, 2*time.Hour)
	writeNamespace(t, fresh, 1000, time.Minute)

	release, err := Lock(root, old)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}

	// The cap wants 500 bytes gone. The oldest namespace is the one in use, so the
	// trimmer takes the next one instead.
	removed, err := Trim(root, 1500)
	if err != nil || removed != 1000 {
		t.Fatalf("trim = %d, %v; want 1000 bytes from the newest namespace", removed, err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("a mounted namespace was removed: %v", err)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Fatalf("the trimmer did not fall through to the next namespace: %v", err)
	}

	// Once the job is done the namespace is a candidate again.
	release()
	if removed, err := Trim(root, 500); err != nil || removed != 1000 {
		t.Fatalf("trim after release = %d, %v; want 1000 bytes", removed, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the namespace survived once nobody held it: %v", err)
	}
}

// Clear is what --no-cache uses. It empties what nobody has mounted and leaves a
// build alone, which is the difference between a fresh cache and a broken one.
func TestClearSkipsANamespaceInUse(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	mine := Namespace(root, "mine", "direct", "ref-a")
	theirs := Namespace(root, "theirs", "direct", "ref-b")
	writeNamespace(t, mine, 10, time.Minute)
	writeNamespace(t, theirs, 10, time.Minute)

	release, err := Lock(root, theirs)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	if err := Clear(root); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if _, err := os.Stat(mine); !os.IsNotExist(err) {
		t.Fatalf("Clear left an unused namespace behind: %v", err)
	}
	if _, err := os.Stat(theirs); err != nil {
		t.Fatalf("Clear emptied a namespace a job has mounted: %v", err)
	}

	release()
	if err := Clear(root); err != nil {
		t.Fatalf("clear after release: %v", err)
	}
	if _, err := os.Stat(theirs); !os.IsNotExist(err) {
		t.Fatalf("the namespace survived once nobody held it: %v", err)
	}
}

// The lock file lives beside the namespace, not inside it: removing a namespace
// must not remove the lock its holder is using, and the sweep must not mistake a
// lock for a cache.
func TestTheLockFileOutlivesItsNamespace(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	ns := Namespace(root, "demo", "direct", "ref-a")
	writeNamespace(t, ns, 10, time.Minute)

	lock, err := lockPath(root, ns)
	if err != nil {
		t.Fatalf("lock path: %v", err)
	}
	if strings.HasPrefix(lock, ns+string(filepath.Separator)) {
		t.Fatalf("the lock %q is inside the namespace it protects", lock)
	}

	release, err := Lock(root, ns)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	release()
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("no lock file beside the namespace: %v", err)
	}

	if removed, err := Trim(root, 1); err != nil || removed != 10 {
		t.Fatalf("trim = %d, %v; want 10 bytes", removed, err)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("trimming the namespace removed the lock beside it: %v", err)
	}
	// Removing a lock file races with the next holder opening it, so it stays; a
	// later job has to be able to take it.
	again, err := Lock(root, ns)
	if err != nil {
		t.Fatalf("lock after the namespace was evicted: %v", err)
	}
	again()
}

// Two jobs and a trimmer on one root: neither holder may lose its tree, however
// often the disk-pressure check runs.
func TestATrimmerNeverTakesANamespaceInUse(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	first := Namespace(root, "one", "direct", "ref-a")
	second := Namespace(root, "two", "direct", "ref-b")
	writeNamespace(t, first, 100, time.Minute)
	writeNamespace(t, second, 100, time.Minute)

	releaseFirst, err := Lock(root, first)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	defer releaseFirst()
	releaseSecond, err := Lock(root, second)
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	defer releaseSecond()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			// A cap that wants everything gone: every pass has to skip both.
			if _, err := Trim(root, 1); err != nil {
				return
			}
		}
	}()
	<-done

	for _, ns := range []string{first, second} {
		if _, err := os.Stat(ns); err != nil {
			t.Fatalf("the trimmer removed a mounted namespace: %v", err)
		}
	}
}

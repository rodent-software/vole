package cache

import (
	"os"
	"path/filepath"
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
	if matches, _ := filepath.Glob(filepath.Join(root, "*", "*", "*")); len(matches) != 0 {
		t.Fatalf("namespaces survived Clear: %v", matches)
	}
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

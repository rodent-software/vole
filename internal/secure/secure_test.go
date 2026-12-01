//go:build unix

package secure

import (
	"os"
	"path/filepath"
	"testing"
)

// mode reports the permission bits of path, which is what every test here is
// about.
func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

// TestHardenFileTightensAnInheritedMode is the upgrade case: a file created by an
// older Vole is 0644, and starting the instance must fix it.
func TestHardenFileTightensAnInheritedMode(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "instance.db")
	if err := os.WriteFile(path, []byte("keys"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A umask can hide the mode we asked for, so set it explicitly.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := HardenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("a 0644 file was reported as already correct")
	}
	if got := mode(t, path); got != FileMode {
		t.Fatalf("mode = %04o, want %04o", got, FileMode)
	}
	// The content is untouched.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keys" {
		t.Fatalf("content = %q", data)
	}
	// And a second pass is a no-op, so startup does not churn.
	changed, err = HardenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("an already tight file was reported as changed")
	}
}

// TestHardenDirKeepsGroupAccess: 0750 with a dedicated group is a deliberate
// deployment, so only world access is removed.
func TestHardenDirKeepsGroupAccess(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	group := filepath.Join(dir, "group")
	if err := os.Mkdir(group, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(group, 0o750); err != nil {
		t.Fatal(err)
	}
	changed, err := HardenDir(group)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("0750 was tightened; group access is allowed")
	}

	world := filepath.Join(dir, "world")
	if err := os.Mkdir(world, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(world, 0o755); err != nil {
		t.Fatal(err)
	}
	changed, err = HardenDir(world)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("0755 was left world-accessible")
	}
	if got := mode(t, world); got&0o007 != 0 {
		t.Fatalf("mode = %04o, still world-accessible", got)
	}
}

func TestMkdirCreatesAndTightens(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "data", "nested")
	if err := Mkdir(dir); err != nil {
		t.Fatal(err)
	}
	if got := mode(t, dir); got != DirMode {
		t.Fatalf("mode = %04o, want %04o", got, DirMode)
	}
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := Mkdir(dir); err != nil {
		t.Fatal(err)
	}
	if got := mode(t, dir); got&0o007 != 0 {
		t.Fatalf("mode = %04o, still world-accessible", got)
	}
}

// TestOpenAppendTightensTheLogItWrites is the audit-log case: an existing log
// inherits its mode from whoever created it first.
func TestOpenAppendTightensTheLogItWrites(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := os.WriteFile(path, []byte("first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := OpenAppend(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("second\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	if got := mode(t, path); got != FileMode {
		t.Fatalf("mode = %04o, want %04o", got, FileMode)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "first\nsecond\n" {
		t.Fatalf("log = %q; appending did not keep the earlier lines", data)
	}
}

func TestOpenAppendCreatesAtFileMode(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "new.log")
	f, err := OpenAppend(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if got := mode(t, path); got != FileMode {
		t.Fatalf("mode = %04o, want %04o", got, FileMode)
	}
}

// TestHardenReportsOnlyWhatChanged is what the startup log lists: an operator
// should read the paths that moved, not every secret the instance has.
func TestHardenReportsOnlyWhatChanged(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	loose := filepath.Join(dir, "loose.db")
	tight := filepath.Join(dir, "tight.db")
	missing := filepath.Join(dir, "missing.db")
	for _, p := range []string{loose, tight} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(loose, 0o644); err != nil {
		t.Fatal(err)
	}

	results, err := Harden(loose, tight, missing, dir)
	if err != nil {
		t.Fatal(err)
	}
	changed := map[string]bool{}
	for _, r := range results {
		changed[r.Path] = true
	}
	if !changed[loose] {
		t.Error("the 0644 file was not reported")
	}
	if changed[tight] {
		t.Error("an already-private file was reported")
	}
	if changed[missing] {
		t.Error("a missing file was reported")
	}
}

func TestHardenFileRefusesADirectory(t *testing.T) {
	t.Parallel()
	if _, err := HardenFile(t.TempDir()); err == nil {
		t.Fatal("HardenFile accepted a directory")
	}
}

func TestHardenDirRefusesAFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := HardenDir(path); err == nil {
		t.Fatal("HardenDir accepted a file")
	}
}

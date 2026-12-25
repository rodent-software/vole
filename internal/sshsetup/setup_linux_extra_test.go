//go:build linux

package sshsetup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/forge/config"
)

func TestQuoteAndFirstExisting(t *testing.T) {
	t.Parallel()
	if got := quote(`a"b\c`); got != `"a\"b\\c"` {
		t.Fatalf("quote = %q", got)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := firstExisting([]string{filepath.Join(root, "missing"), dir, file}); got != file {
		t.Fatalf("firstExisting = %q, want %q", got, file)
	}
	if got := firstExisting([]string{filepath.Join(root, "missing")}); got != "" {
		t.Fatalf("firstExisting missing = %q", got)
	}
}

func TestIncludeParsingEdgeCases(t *testing.T) {
	t.Parallel()
	for _, config := range []string{
		"Port 22\nInclude /etc/ssh/vole.conf\n",
		"Port 22\nInclude /etc/ssh/other.conf /etc/ssh/vole.conf\n",
		"Include vole.conf\n",
	} {
		if !IncludeConfigured([]byte(config)) {
			t.Errorf("IncludeConfigured(%q) = false", config)
		}
	}
	for _, config := range []string{"", "Port 22\n", "Include /etc/ssh/other.conf\n", "# Include /etc/ssh/vole.conf\n", "Port 22\ninclude=/etc/ssh/vole.conf\n"} {
		if IncludeConfigured([]byte(config)) {
			t.Errorf("IncludeConfigured(%q) = true", config)
		}
	}
	got, added := EnsureInclude(nil, "/etc/ssh/vole.conf")
	if !added || !strings.Contains(string(got), "Include /etc/ssh/vole.conf\n") {
		t.Fatalf("EnsureInclude(nil) = %q, %v", got, added)
	}
	got, added = EnsureInclude([]byte("Port 22"), "vole.conf")
	if !added || !strings.HasSuffix(string(got), "Include vole.conf\n") || !strings.HasPrefix(string(got), "Port 22\n\n") {
		t.Fatalf("EnsureInclude newline handling = %q, %v", got, added)
	}
}

func TestWriteIfChangedAndRestore(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "nested", "vole.conf")
	desired := []byte("first\n")
	changed, snapshot, err := writeIfChanged(path, desired, 0o644)
	if err != nil || !changed || snapshot.existed {
		t.Fatalf("first write = changed=%v existed=%v err=%v", changed, snapshot.existed, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != string(desired) {
		t.Fatalf("written file = %q, %v", data, err)
	}
	changed, snapshot, err = writeIfChanged(path, desired, 0o644)
	if err != nil || changed || !snapshot.existed || string(snapshot.data) != string(desired) {
		t.Fatalf("unchanged write = changed=%v snapshot=%+v err=%v", changed, snapshot, err)
	}
	changed, snapshot, err = writeIfChanged(path, []byte("second\n"), 0o600)
	if err != nil || !changed || string(snapshot.data) != string(desired) || snapshot.mode != 0o644 {
		t.Fatalf("changed write = changed=%v snapshot=%+v err=%v", changed, snapshot, err)
	}
	restoreDropIn(snapshot)
	if data, err := os.ReadFile(path); err != nil || string(data) != string(desired) {
		t.Fatalf("restored file = %q, %v", data, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("restored mode = %v, %v", info, err)
	}

	created := filepath.Join(root, "created.conf")
	_, snapshot, err = writeIfChanged(created, []byte("new\n"), 0o600)
	if err != nil || snapshot.existed {
		t.Fatalf("created = %+v, %v", snapshot, err)
	}
	restoreDropIn(snapshot)
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Fatalf("restore did not remove newly created file: %v", err)
	}
}

func TestWriteAtomicAndOverlay(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "dir", "file")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(path, []byte("data"), 0o640); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("atomic mode = %o", info.Mode().Perm())
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "data" {
		t.Fatalf("atomic data = %q, %v", data, err)
	}

	overlay := filepath.Join(root, "overlay", "ssh.toml")
	if err := writeOverlay("", Result{}); err == nil {
		t.Fatal("writeOverlay accepted an empty path")
	}
	result := Result{Listen: "tcp", Addr: "0.0.0.0:2222", Detail: "fallback"}
	if err := writeOverlay(overlay, result); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(overlay)
	if err != nil || string(data) != string(result.Overlay()) {
		t.Fatalf("overlay data = %q, %v", data, err)
	}
	if err := writeOverlay(overlay, result); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureSocketDir(t *testing.T) {
	root := t.TempDir()
	socket := filepath.Join(root, "run", "vole.sock")
	cfg := &config.Config{SSHSocket: socket}
	if err := ensureSocketDir(cfg, passwdRecord{}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Dir(socket))
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o770 {
		t.Fatalf("socket dir = %v", info.Mode())
	}
	if err := ensureSocketDir(cfg, passwdRecord{}); err != nil {
		t.Fatalf("existing socket dir: %v", err)
	}
	notDir := filepath.Join(root, "file")
	if err := os.WriteFile(notDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	bad := &config.Config{SSHSocket: filepath.Join(notDir, "vole.sock")}
	if err := ensureSocketDir(bad, passwdRecord{}); err == nil {
		t.Fatal("ensureSocketDir accepted a file as its parent")
	}
}

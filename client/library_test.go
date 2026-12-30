package client

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A new client sends the pre-rename library verb so it can resolve definitions
// against both older and newer instances. The current server accepts both.
func TestResolveLibrarySendsLegacyVerbForCompatibility(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh command is a POSIX shell script")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "ssh-command.txt")
	script := filepath.Join(dir, "fake-ssh.sh")
	body := "#!/bin/sh\nfor a in \"$@\"; do last=\"$a\"; done\nprintf '%s\\n' \"$last\" > \"$FAKE_SSH_LOG\"\nprintf '[]'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("VOLE_SSH_COMMAND", script)
	t.Setenv("FAKE_SSH_LOG", logPath)

	commit := strings.Repeat("a", 40)
	files, err := ResolveLibrary(filepath.Join(dir, ".git"), "ssh://git@example.test/factory.git", "factory", commit)
	if err != nil {
		t.Fatalf("ResolveLibrary: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("files = %+v", files)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "vole-workflow-library factory.git " + commit
	if got := strings.TrimSpace(string(raw)); got != want {
		t.Fatalf("client sent %q, want legacy-compatible %q", got, want)
	}
}

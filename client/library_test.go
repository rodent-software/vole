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

func TestLibraryUpdateClientWire(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh command is a POSIX shell script")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "ssh-command.txt")
	stdinPath := filepath.Join(dir, "ssh-stdin.txt")
	script := filepath.Join(dir, "fake-ssh.sh")
	body := `#!/bin/sh
for a in "$@"; do last="$a"; done
printf '%s\n' "$last" > "$FAKE_SSH_LOG"
cat > "$FAKE_SSH_STDIN"
if [ "$FAKE_SSH_REPLY" = "list" ]; then
  printf 'consumer\t.vole/workflows/agent.yaml\n'
else
  printf 'proposed request 01M5XF4XWHVMMCQEYENA8X32GK in consumer\n'
fi
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("VOLE_SSH_COMMAND", script)
	t.Setenv("FAKE_SSH_LOG", logPath)
	t.Setenv("FAKE_SSH_STDIN", stdinPath)
	t.Setenv("FAKE_SSH_REPLY", "list")
	remote := "ssh://git@example.test/lemming.git"

	list, err := LibraryConsumers("", remote, "lemming")
	if err != nil {
		t.Fatalf("LibraryConsumers: %v", err)
	}
	if len(list) != 1 || list[0].Repo != "consumer" || list[0].Path != ".vole/workflows/agent.yaml" {
		t.Fatalf("consumers = %+v", list)
	}
	raw, _ := os.ReadFile(logPath)
	if got := strings.TrimSpace(string(raw)); got != "vole-library-consumers lemming.git" {
		t.Fatalf("consumers command = %q", got)
	}

	t.Setenv("FAKE_SSH_REPLY", "propose")
	commit := strings.Repeat("a", 40)
	out, err := ProposeLibraryPinUpdate("", remote, "lemming", "consumer", ".vole/workflows/agent.yaml", commit,
		"Update pin", "body text\n", []string{"01M5JR2JK29KKMAA1T9MDNTPBP"})
	if err != nil {
		t.Fatalf("ProposeLibraryPinUpdate: %v", err)
	}
	if !strings.Contains(out, "proposed request") {
		t.Fatalf("proposal answer = %q", out)
	}
	raw, _ = os.ReadFile(logPath)
	command := strings.TrimSpace(string(raw))
	for _, want := range []string{
		"vole-library-pin-update lemming.git consumer.git .vole/workflows/agent.yaml " + commit +
			` "Update pin" 01M5JR2JK29KKMAA1T9MDNTPBP`,
	} {
		if !strings.Contains(command, want) {
			t.Fatalf("proposal command = %q, want %q", command, want)
		}
	}
	raw, _ = os.ReadFile(stdinPath)
	if string(raw) != "body text\n" {
		t.Fatalf("proposal stdin = %q", raw)
	}
}

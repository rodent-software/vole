package agent

import (
	"strings"
	"testing"

	"rodent.software/vole/ci"
)

func TestSecretsScriptFollowsGuest(t *testing.T) {
	t.Parallel()
	secrets := map[string]runnerSecret{"TOKEN": {Version: 1, Value: "a'b"}}
	posix, err := secretsScript(secrets, ci.PlatformLinux)
	if err != nil {
		t.Fatal(err)
	}
	if string(posix) != "export TOKEN='a'\\''b'\n" {
		t.Fatalf("POSIX secrets = %q", posix)
	}
	windows, err := secretsScript(secrets, ci.PlatformWindows)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(windows), "$env:TOKEN = 'a''b'") {
		t.Fatalf("Windows secrets = %q", windows)
	}
}

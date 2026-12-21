package execute

import (
	"strings"
	"testing"

	"rodent.software/vole/ci"
)

func TestSecretsEnvForGuestShells(t *testing.T) {
	t.Parallel()
	values := map[string]string{"B": "two's", "A": "one\nline"}
	posix, err := SecretsEnvFor(ci.PlatformLinux, values)
	if err != nil {
		t.Fatal(err)
	}
	wantPosix := "export A='one\nline'\nexport B='two'\\''s'\n"
	if string(posix) != wantPosix {
		t.Fatalf("POSIX secrets = %q, want %q", posix, wantPosix)
	}
	windows, err := SecretsEnvFor(ci.PlatformWindows, values)
	if err != nil {
		t.Fatal(err)
	}
	wantWindows := "$env:A = 'one\nline'\n$env:B = 'two''s'\n"
	if string(windows) != wantWindows {
		t.Fatalf("Windows secrets = %q, want %q", windows, wantWindows)
	}
	if _, err := SecretsEnvFor(ci.PlatformWindows, map[string]string{"A": "bad\x00value"}); err == nil {
		t.Fatal("a NUL byte was accepted")
	}
}

func TestStepScriptForGuestShells(t *testing.T) {
	t.Parallel()
	if got := StepScriptFor(ci.PlatformLinux, "echo hi", "/run/vole/secrets.env"); got != ". /run/vole/secrets.env\necho hi" {
		t.Fatalf("POSIX step script = %q", got)
	}
	want := ". 'C:\\run\\vole\\secrets.env'\necho hi"
	if got := StepScriptFor(ci.PlatformWindows, "echo hi", `C:\run\vole\secrets.env`); got != want {
		t.Fatalf("Windows step script = %q, want %q", got, want)
	}
	if got := StepScriptFor(ci.PlatformWindows, "echo hi", ""); got != "echo hi" {
		t.Fatalf("empty secrets file changed the script: %q", got)
	}
	if got := StepScriptFor(ci.PlatformWindows, "echo hi", `C:\a'b\secrets.env`); !strings.Contains(got, `. 'C:\a''b\secrets.env'`) {
		t.Fatalf("single quote in Windows path was not escaped: %q", got)
	}
}

package ci

import (
	"strings"
	"testing"
)

func TestGuestPaths(t *testing.T) {
	t.Parallel()
	posix := PathsFor("")
	if posix.Work != "/workspace" || posix.Cache != "/cache" || posix.Run != "/run/vole" ||
		posix.Event != "/run/vole/event.json" || posix.Secrets != "/tmp/vole-secrets.env" ||
		posix.Credential != "/run/vole/id_bot" || posix.KnownHosts != "/run/vole/known_hosts" {
		t.Fatalf("POSIX paths = %+v", posix)
	}
	if PathsFor(PlatformLinux) != posix || PathsFor(PlatformMacOS) != posix {
		t.Fatal("Linux and macOS did not get the POSIX layout")
	}
	windows := PathsFor(PlatformWindows)
	if windows.Work != `C:\workspace` || windows.Cache != `C:\cache` || windows.Run != `C:\run\vole` ||
		windows.Event != `C:\run\vole\event.json` || windows.Secrets != `C:\run\vole-secrets.env` ||
		windows.Credential != `C:\run\vole\id_bot` || windows.KnownHosts != `C:\run\vole\known_hosts` {
		t.Fatalf("Windows paths = %+v", windows)
	}
}

func TestSecretsPathIsOutsideTheWritableRunShare(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		paths GuestPaths
		sep   string
	}{
		{"posix", PathsFor(PlatformLinux), "/"},
		{"windows", PathsFor(PlatformWindows), `\`},
	}
	for _, tc := range cases {
		mount := strings.TrimRight(tc.paths.Run, `/\`) + tc.sep
		target := strings.ToLower(tc.paths.Secrets)
		if target == strings.ToLower(strings.TrimRight(tc.paths.Run, `/\`)) ||
			strings.HasPrefix(target, strings.ToLower(mount)) {
			t.Fatalf("%s secrets path %q is inside writable share %q", tc.name, tc.paths.Secrets, tc.paths.Run)
		}
	}
}

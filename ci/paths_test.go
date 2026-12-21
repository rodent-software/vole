package ci

import "testing"

func TestGuestPaths(t *testing.T) {
	t.Parallel()
	posix := PathsFor("")
	if posix.Work != "/workspace" || posix.Cache != "/cache" || posix.Run != "/run/vole" ||
		posix.Event != "/run/vole/event.json" || posix.Secrets != "/run/vole/secrets.env" ||
		posix.Credential != "/run/vole/id_bot" || posix.KnownHosts != "/run/vole/known_hosts" {
		t.Fatalf("POSIX paths = %+v", posix)
	}
	if PathsFor(PlatformLinux) != posix || PathsFor(PlatformMacOS) != posix {
		t.Fatal("Linux and macOS did not get the POSIX layout")
	}
	windows := PathsFor(PlatformWindows)
	if windows.Work != `C:\workspace` || windows.Cache != `C:\cache` || windows.Run != `C:\run\vole` ||
		windows.Event != `C:\run\vole\event.json` || windows.Secrets != `C:\run\vole\secrets.env` ||
		windows.Credential != `C:\run\vole\id_bot` || windows.KnownHosts != `C:\run\vole\known_hosts` {
		t.Fatalf("Windows paths = %+v", windows)
	}
}

package ci

// GuestPaths are the fixed paths Vole exposes inside a job's guest. Unix
// guests share the paths below /, and Windows guests use the same layout under
// C: because Windows tools expect drive-qualified paths.
type GuestPaths struct {
	Work       string
	Cache      string
	Run        string
	Event      string
	Secrets    string
	Credential string
	KnownHosts string
	Library    string
}

// PathsFor returns the guest paths for a platform. An empty platform is a legacy
// job from before guests were recorded and uses the POSIX layout.
//
// Secrets is deliberately outside Run: /run/vole is a writable share, and Paca
// rejects read-only secret targets inside writable shares.
func PathsFor(platform string) GuestPaths {
	if platform == PlatformWindows {
		return GuestPaths{
			Work:       `C:\workspace`,
			Cache:      `C:\cache`,
			Run:        `C:\run\vole`,
			Event:      `C:\run\vole\event.json`,
			Secrets:    `C:\run\vole-secrets.env`,
			Credential: `C:\run\vole\id_bot`,
			KnownHosts: `C:\run\vole\known_hosts`,
			Library:    `C:\vole-library`,
		}
	}
	return GuestPaths{
		Work:       "/workspace",
		Cache:      "/cache",
		Run:        "/run/vole",
		Event:      "/run/vole/event.json",
		Secrets:    "/tmp/vole-secrets.env",
		Credential: "/run/vole/id_bot",
		KnownHosts: "/run/vole/known_hosts",
		Library:    "/opt/vole-library",
	}
}

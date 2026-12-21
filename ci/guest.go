package ci

// Guest is the platform and architecture a job runs on.
//
// A workflow names the guest with one field, `guest: linux-amd64`, rather than
// through separate platform/architecture fields or a runs-on label. It is a
// contract field: the scheduler only leases a job to a runner that advertises the
// same pair, and the executor refuses an image whose own guest is something else.
// The values are the ones Paca writes into an image manifest, with `macos` as the
// workflow spelling of Paca's `darwin` guest.
//
// One spelling per value, like a secret name: `Linux-amd64` and `linux-amd64`
// being different machines is a support question nobody wants.

import (
	"fmt"
	"strings"
)

const (
	PlatformLinux   = "linux"
	PlatformMacOS   = "macos"
	PlatformWindows = "windows"

	ArchAMD64 = "amd64"
	ArchARM64 = "arm64"
)

// Guest is one platform/architecture pair.
type Guest struct {
	Platform string
	Arch     string
}

// String is the pair as a lease and a runner log write it: linux/arm64.
func (g Guest) String() string { return g.Platform + "/" + g.Arch }

// Slug is the pair as a workflow writes it: linux-arm64.
func (g Guest) Slug() string { return g.Platform + "-" + g.Arch }

// IsZero reports whether the pair names nothing.
func (g Guest) IsZero() bool { return g.Platform == "" && g.Arch == "" }

// ValidPlatform reports why platform is not one a job may name. The set is the
// guests a Vole runner can execute; a value outside it is a typo or a backend
// that does not exist yet, and both are better refused at the push than left
// queued forever with no runner to lease it. A runner still only offers the
// guests it can boot, so Windows stays unavailable on Linux and macOS hosts.
func ValidPlatform(platform string) error {
	switch platform {
	case PlatformLinux, PlatformMacOS, PlatformWindows:
		return nil
	case "":
		return fmt.Errorf("a platform is required (linux, macos or windows)")
	case "darwin", "osx":
		return fmt.Errorf("%q is the image-manifest spelling; write macos", platform)
	default:
		return fmt.Errorf("%q is not a platform (linux, macos or windows)", platform)
	}
}

// ValidArchitecture reports why arch is not one a job may name.
func ValidArchitecture(arch string) error {
	switch arch {
	case ArchAMD64, ArchARM64:
		return nil
	case "":
		return fmt.Errorf("an architecture is required (amd64 or arm64)")
	case "aarch64":
		return fmt.Errorf("%q is not the spelling this schema uses; write arm64", arch)
	case "x86_64", "x86-64", "amd":
		return fmt.Errorf("%q is not the spelling this schema uses; write amd64", arch)
	default:
		return fmt.Errorf("%q is not an architecture (amd64 or arm64)", arch)
	}
}

// NormalizePlatform turns the spelling an image manifest uses into the one a
// workflow uses. Paca writes the guest OS as the Go name, so a macOS image says
// darwin; everything a reader sees says macos. An unknown value is returned
// unchanged so a mismatch is reported with the image's own word.
func NormalizePlatform(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "darwin", "osx":
		return PlatformMacOS
	case "linux":
		return PlatformLinux
	case "windows":
		return PlatformWindows
	default:
		return platform
	}
}

// ValidGuest reports why platform/arch is not a guest a job may name. The
// platform and architecture are checked first, then the pairs the backends
// support: Paca runs Windows guests on amd64 only.
func ValidGuest(platform, arch string) error {
	if err := ValidPlatform(platform); err != nil {
		return err
	}
	if err := ValidArchitecture(arch); err != nil {
		return err
	}
	if platform == PlatformWindows && arch != ArchAMD64 {
		return fmt.Errorf("windows guests are amd64 only")
	}
	return nil
}

// ParseGuest parses a platform/architecture pair, the form a runner advertises on
// its command line and over the lease wire.
func ParseGuest(s string) (Guest, error) {
	platform, arch, ok := strings.Cut(strings.TrimSpace(s), "/")
	if !ok {
		return Guest{}, fmt.Errorf("%q is not a platform/architecture pair (try linux/arm64)", s)
	}
	if err := ValidGuest(platform, arch); err != nil {
		return Guest{}, err
	}
	return Guest{Platform: platform, Arch: arch}, nil
}

// ParseGuestSlug parses the workflow spelling of a guest: linux-amd64.
// Separate platform and architecture fields are refused by the workflow parser
// with a migration message, and a slash pair is still the lease-wire spelling.
func ParseGuestSlug(s string) (Guest, error) {
	text := strings.TrimSpace(s)
	if text == "" {
		return Guest{}, fmt.Errorf("a guest is required (linux-amd64, linux-arm64, macos-arm64 or windows-amd64)")
	}
	if strings.Contains(text, "/") {
		return Guest{}, fmt.Errorf("%q uses platform/architecture; write the guest as %s", text, strings.ReplaceAll(text, "/", "-"))
	}
	i := strings.LastIndexByte(text, '-')
	if i <= 0 || i == len(text)-1 {
		return Guest{}, fmt.Errorf("%q is not a guest slug (try linux-amd64)", text)
	}
	platform, arch := text[:i], text[i+1:]
	if err := ValidGuest(platform, arch); err != nil {
		return Guest{}, err
	}
	return Guest{Platform: platform, Arch: arch}, nil
}

// ParseGuests parses a list of pairs, keeping order and dropping duplicates.
func ParseGuests(list []string) ([]Guest, error) {
	seen := map[Guest]bool{}
	out := make([]Guest, 0, len(list))
	for _, raw := range list {
		g, err := ParseGuest(raw)
		if err != nil {
			return nil, err
		}
		if seen[g] {
			continue
		}
		seen[g] = true
		out = append(out, g)
	}
	return out, nil
}

// GuestStrings is the wire form of a guest set.
func GuestStrings(guests []Guest) []string {
	out := make([]string, 0, len(guests))
	for _, g := range guests {
		out = append(out, g.String())
	}
	return out
}

// PlatformLabel reports whether a runs-on label is really a platform or an
// architecture. Guest selection moved to `guest: <platform>-<arch>`, so a
// workflow that still writes `runs-on: [linux]` is refused with a migration
// message instead of quietly asking for a machine label that nobody carries.
func PlatformLabel(label string) bool {
	switch label {
	case PlatformLinux, PlatformMacOS, PlatformWindows, "darwin", "osx",
		ArchAMD64, ArchARM64, "aarch64", "x86_64", "x86-64":
		return true
	}
	return false
}

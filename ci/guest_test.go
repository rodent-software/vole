package ci

import (
	"strings"
	"testing"
)

// A job declares the guest it runs in. The pair is required, so a workflow that
// forgot it cannot silently run on whichever machine is free; the refusal names
// the field and the values.
func TestJobPlatformIsRequiredAndValidated(t *testing.T) {
	t.Parallel()
	body := func(platform, arch string) string {
		src := "version: 1\njobs:\n  build:\n    image: paca://forge.example.com/paca/images/alpine:3.22\n"
		if platform != "" {
			src += "    platform: " + platform + "\n"
		}
		if arch != "" {
			src += "    architecture: " + arch + "\n"
		}
		return src + "    steps:\n      - run: true\n"
	}

	wf, problems := Parse("ci.yaml", body("linux", "amd64"))
	if len(problems) > 0 {
		t.Fatalf("a valid pair was refused: %v", problems)
	}
	if wf.Jobs[0].Platform != PlatformLinux || wf.Jobs[0].Architecture != ArchAMD64 {
		t.Fatalf("job = %+v", wf.Jobs[0])
	}

	for _, tc := range []struct {
		name, platform, arch, want string
	}{
		{"no platform", "", "amd64", "platform: a platform is required"},
		{"no architecture", "linux", "", "architecture: an architecture is required"},
		{"unknown platform", "plan9", "amd64", "not a platform"},
		{"unknown architecture", "linux", "mips", "not an architecture"},
		{"manifest spelling", "darwin", "arm64", "write platform: macos"},
		{"alias architecture", "linux", "aarch64", "write architecture: arm64"},
		{"windows unsupported", "windows", "amd64", "windows guests are not supported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse("ci.yaml", body(tc.platform, tc.arch))
			if !strings.Contains(strings.Join(problems, " "), tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}
}

// A runner advertises its pairs as platform/architecture strings. The parser is the
// one place both the command line and the lease wire agree on what that means.
func TestParseGuest(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		src  string
		want Guest
	}{
		{"linux/amd64", Guest{PlatformLinux, ArchAMD64}},
		{"linux/arm64", Guest{PlatformLinux, ArchARM64}},
		{"macos/arm64", Guest{PlatformMacOS, ArchARM64}},
	} {
		got, err := ParseGuest(tc.src)
		if err != nil || got != tc.want {
			t.Fatalf("ParseGuest(%q) = %+v, %v; want %+v", tc.src, got, err, tc.want)
		}
		if got.String() != tc.src {
			t.Fatalf("Guest.String() = %q, want %q", got.String(), tc.src)
		}
	}
	for _, bad := range []string{"", "linux", "linux/", "/amd64", "darwin/arm64", "windows/amd64", "linux/x86_64", "Linux/amd64"} {
		if _, err := ParseGuest(bad); err == nil {
			t.Fatalf("ParseGuest(%q) was accepted", bad)
		}
	}
}

// Paca writes an image's guest as the Go OS name, so a macOS image says darwin.
// Everything a workflow and a reader sees says macos, and the comparison goes
// through this one mapping.
func TestNormalizePlatform(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"darwin", PlatformMacOS},
		{"Darwin", PlatformMacOS},
		{"osx", PlatformMacOS},
		{"linux", PlatformLinux},
		{"windows", PlatformWindows},
		{"plan9", "plan9"},
		{"", ""},
	} {
		if got := NormalizePlatform(tc.in); got != tc.want {
			t.Fatalf("NormalizePlatform(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

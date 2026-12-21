package ci

import (
	"strings"
	"testing"
)

// A job declares the guest it runs in with one slug. The slug is required, so a
// workflow that forgot it cannot silently run on whichever machine is free; the
// refusal names the field and the values.
func TestJobGuestIsRequiredAndValidated(t *testing.T) {
	t.Parallel()
	body := func(guest string) string {
		src := "version: 1\njobs:\n  build:\n    image: paca://forge.example.com/paca/images/alpine:3.22\n"
		if guest != "" {
			src += "    guest: " + guest + "\n"
		}
		return src + "    steps:\n      - run: true\n"
	}

	wf, problems := Parse("ci.yaml", body("linux-amd64"))
	if len(problems) > 0 {
		t.Fatalf("a valid guest was refused: %v", problems)
	}
	if wf.Jobs[0].Platform != PlatformLinux || wf.Jobs[0].Architecture != ArchAMD64 {
		t.Fatalf("job = %+v", wf.Jobs[0])
	}
	wf, problems = Parse("ci.yaml", body("windows-amd64"))
	if len(problems) > 0 {
		t.Fatalf("a windows guest was refused: %v", problems)
	}
	if wf.Jobs[0].Platform != PlatformWindows || wf.Jobs[0].Architecture != ArchAMD64 {
		t.Fatalf("windows job = %+v", wf.Jobs[0])
	}

	for _, tc := range []struct {
		name, guest, want string
	}{
		{"no guest", "", "a guest is required"},
		{"not a slug", "linux", "not a guest slug"},
		{"slash pair", "linux/amd64", "write the guest as linux-amd64"},
		{"unknown platform", "plan9-amd64", "not a platform"},
		{"unknown architecture", "linux-mips", "not an architecture"},
		{"manifest spelling", "darwin-arm64", "write macos"},
		{"alias architecture", "linux-aarch64", "write arm64"},
		{"windows arm64 unsupported", "windows-arm64", "windows guests are amd64 only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse("ci.yaml", body(tc.guest))
			if !strings.Contains(strings.Join(problems, " "), tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}

	// The old pair stays accepted while existing workflow files migrate, but a job
	// cannot mix it with guest.
	old := "version: 1\njobs:\n  build:\n    image: paca://forge.example.com/paca/images/alpine:3.22\n    platform: linux\n    architecture: amd64\n    steps:\n      - run: true\n"
	legacy, problems := Parse("ci.yaml", old)
	if len(problems) > 0 || len(legacy.Jobs) != 1 ||
		legacy.Jobs[0].Platform != PlatformLinux || legacy.Jobs[0].Architecture != ArchAMD64 {
		t.Fatalf("legacy pair = %+v, %v", legacy, problems)
	}
	both := old + "    guest: linux-amd64\n"
	if _, problems := Parse("ci.yaml", both); !strings.Contains(strings.Join(problems, " "), "not both") {
		t.Fatalf("mixed guest/legacy problems = %v", problems)
	}
}

// The workflow slug is the same value in its human spelling; the lease wire keeps
// the slash form the runner advertises.
func TestParseGuestSlug(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		src  string
		want Guest
	}{
		{"linux-amd64", Guest{PlatformLinux, ArchAMD64}},
		{"linux-arm64", Guest{PlatformLinux, ArchARM64}},
		{"macos-arm64", Guest{PlatformMacOS, ArchARM64}},
		{"windows-amd64", Guest{PlatformWindows, ArchAMD64}},
	} {
		got, err := ParseGuestSlug(tc.src)
		if err != nil || got != tc.want {
			t.Fatalf("ParseGuestSlug(%q) = %+v, %v; want %+v", tc.src, got, err, tc.want)
		}
		if got.Slug() != tc.want.Platform+"-"+tc.want.Arch {
			t.Fatalf("Guest.Slug() = %q", got.Slug())
		}
	}
	for _, bad := range []string{"", "linux", "linux/amd64", "linux-", "-amd64", "darwin-arm64", "windows-arm64", "linux-x86_64", "Linux-amd64"} {
		if _, err := ParseGuestSlug(bad); err == nil {
			t.Fatalf("ParseGuestSlug(%q) was accepted", bad)
		}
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
		{"windows/amd64", Guest{PlatformWindows, ArchAMD64}},
	} {
		got, err := ParseGuest(tc.src)
		if err != nil || got != tc.want {
			t.Fatalf("ParseGuest(%q) = %+v, %v; want %+v", tc.src, got, err, tc.want)
		}
		if got.String() != tc.src {
			t.Fatalf("Guest.String() = %q, want %q", got.String(), tc.src)
		}
	}
	for _, bad := range []string{"", "linux", "linux/", "/amd64", "darwin/arm64", "windows/arm64", "linux/x86_64", "Linux/amd64"} {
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

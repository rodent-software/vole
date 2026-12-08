package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/execute"
)

func capsFor(network string, services bool) execute.Capabilities {
	return execute.Capabilities{
		Backend:  "paca",
		Network:  network == ci.NetworkBridge,
		Services: services,
		Limits:   true,
	}
}

func fakePaca(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "paca"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestNewRunnerBoxIsPacaOnly(t *testing.T) {
	fakePaca(t, "#!/bin/sh\nexit 0\n")
	if _, err := newRunnerBox(Options{Executor: "container"}, t.TempDir()); err == nil {
		t.Fatal("the retired container executor was accepted")
	}
	if _, err := newRunnerBox(Options{Network: "host"}, t.TempDir()); err == nil {
		t.Fatal("an unknown default network was accepted")
	}
	box, err := newRunnerBox(Options{
		Network: ci.NetworkBridge, Memory: "4G", CPUs: "2",
	}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if box.caps.Backend != "paca" || !box.caps.Network || box.caps.Services {
		t.Fatalf("capabilities = %+v", box.caps)
	}
	if box.cfg.Network != ci.NetworkBridge || box.cfg.Memory != "4G" || box.cfg.CPUs != "2" {
		t.Fatalf("config = %+v", box.cfg)
	}
}

// The --guest list is the operator's override of what the executor can boot. It
// replaces the derived set, and a job whose pair is not in it is refused with both
// pairs in the message rather than a VM failure later.
func TestGuestForUsesTheAdvertisedPairs(t *testing.T) {
	t.Parallel()
	box := runnerBox{guests: []ci.Guest{
		{Platform: ci.PlatformLinux, Arch: ci.ArchAMD64},
		{Platform: ci.PlatformMacOS, Arch: ci.ArchARM64},
	}}
	for _, tc := range []struct {
		name, platform, arch string
		ok                   bool
	}{
		{"linux", ci.PlatformLinux, ci.ArchAMD64, true},
		{"macos", ci.PlatformMacOS, ci.ArchARM64, true},
		{"wrong arch", ci.PlatformLinux, ci.ArchARM64, false},
		{"wrong platform", ci.PlatformWindows, ci.ArchAMD64, false},
		{"legacy run", "", "", true},
	} {
		_, err := box.guestFor(&runnerJob{ID: "r1", Platform: tc.platform, Architecture: tc.arch})
		if tc.ok && err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("%s: the job was accepted", tc.name)
		}
		if !tc.ok && !strings.Contains(err.Error(), "offers") {
			t.Fatalf("%s: the error does not name what the runner offers: %v", tc.name, err)
		}
	}

	// A partial pair is a broken job, not a wildcard.
	if _, err := box.guestFor(&runnerJob{ID: "r1", Platform: ci.PlatformLinux}); err == nil {
		t.Fatal("a job with a platform and no architecture was accepted")
	}
}

// A --guest on the command line replaces the executor's derived set, and a malformed
// pair is a startup error rather than a runner that quietly takes nothing.
func TestGuestOverrideReplacesTheDerivedSet(t *testing.T) {
	fakePaca(t, "#!/bin/sh\nexit 0\n")
	box, err := newRunnerBox(Options{Guests: []string{"macos/arm64"}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(box.guests) != 1 || box.guests[0].String() != "macos/arm64" {
		t.Fatalf("guests = %v", box.guests)
	}
	if _, err := newRunnerBox(Options{Guests: []string{"macos"}}, t.TempDir()); err == nil {
		t.Fatal("a malformed guest was accepted")
	}
}

// The job's `network:` decides what the job gets, and the runner's own flag is only
// the default for a job that says nothing. A job that asks for more than the machine
// can give is refused before anything runs.
func TestNetworkForUsesTheJobsRequest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		runner    string
		services  bool
		job       string
		want      string
		wantError string
		declared  []runnerService
	}{
		{"silent job on a bridge runner", ci.NetworkBridge, true, "", ci.NetworkBridge, "", nil},
		{"silent job on a closed runner", ci.NetworkNone, true, "", ci.NetworkNone, "", nil},
		{"none on a bridge runner", ci.NetworkBridge, true, ci.NetworkNone, ci.NetworkNone, "", nil},
		{"none on a closed runner", ci.NetworkNone, true, ci.NetworkNone, ci.NetworkNone, "", nil},
		{"bridge on a bridge runner", ci.NetworkBridge, true, ci.NetworkBridge, ci.NetworkBridge, "", nil},
		{"bridge on a closed runner", ci.NetworkNone, true, ci.NetworkBridge, ci.NetworkNone, "network: bridge", nil},
		{"unknown value", ci.NetworkBridge, true, "host", ci.NetworkBridge, "not a network mode", nil},
		{"services need bridge", ci.NetworkBridge, true, "", ci.NetworkBridge, "network: bridge", []runnerService{{ID: "db", Image: "postgres:17"}}},
		{"services with none", ci.NetworkBridge, true, ci.NetworkNone, ci.NetworkNone, "network: bridge", []runnerService{{ID: "db", Image: "postgres:17"}}},
		{"services with a bridge job", ci.NetworkBridge, true, ci.NetworkBridge, ci.NetworkBridge, "", []runnerService{{ID: "db", Image: "postgres:17"}}},
		{"services on a backend without them", ci.NetworkBridge, false, ci.NetworkBridge, ci.NetworkBridge, "cannot start beside a job", []runnerService{{ID: "db", Image: "postgres:17"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			box := runnerBox{
				cfg:  boxConfig{Network: c.runner},
				caps: capsFor(c.runner, c.services),
			}
			got, err := box.networkFor(&runnerJob{ID: "r1", Network: c.job, Services: c.declared})
			if c.wantError != "" {
				if err == nil {
					t.Fatalf("network %q on a %s runner was accepted", c.job, c.runner)
				}
				if !strings.Contains(err.Error(), c.wantError) {
					t.Fatalf("error = %q, want it to contain %q", err, c.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("network %q on a %s runner: %v", c.job, c.runner, err)
			}
			if got != c.want {
				t.Fatalf("network %q on a %s runner = %q, want %q", c.job, c.runner, got, c.want)
			}
		})
	}
}

// A Paca binary that cannot answer `version` is a machine problem, not a
// repository's: Run refuses before the first lease.
func TestRunRefusesAPacaThatCannotProbe(t *testing.T) {
	fakePaca(t, "#!/bin/sh\necho 'paca: cannot open the image store' >&2\nexit 1\n")
	err := Run(context.Background(), Options{
		Remote: "ssh://git@example.invalid:2222",
		Dir:    t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "paca executor") {
		t.Fatalf("Run = %v, want a Paca probe failure", err)
	}
}

package agent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/execute"
)

func capsFor(network string) execute.Capabilities {
	return execute.Capabilities{
		Backend: "paca",
		Network: network == ci.NetworkBridge,
		Limits:  true,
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
	if box.caps.Backend != "paca" || !box.caps.Network {
		t.Fatalf("capabilities = %+v", box.caps)
	}
	if box.cfg.Network != ci.NetworkBridge || box.cfg.Memory != "4G" || box.cfg.CPUs != "2" {
		t.Fatalf("config = %+v", box.cfg)
	}
}

// A runner knows the instance it leases from, so a stock runner can pull the
// instance's paca repository images without PACA_REMOTE being set in its
// environment. Explicit Paca remote configuration still wins.
func TestRunnerBoxUsesRemoteForPacaImagePull(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "paca-home")
	log := filepath.Join(dir, "calls")
	t.Setenv("PACA_HOME", home)
	t.Setenv("PACA_TEST_LOG", log)
	t.Setenv("PACA_REMOTE", "")
	fakePaca(t, `#!/bin/sh
printf '%s\n' "$*" >> "$PACA_TEST_LOG"
if [ "$1" = image ] && [ "$2" = pull ]; then
  shift 2
  name=""
  while [ "$#" -gt 0 ]; do
    if [ "$1" = --name ]; then name="$2"; shift 2; else shift; fi
  done
  mkdir -p "$PACA_HOME/vms/$name"
  : > "$PACA_HOME/vms/$name/agent.json"
fi
exit 0
`)
	box, err := newRunnerBox(Options{Remote: "ssh://git@forge.example.com:2222"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	digest := "sha256:" + strings.Repeat("b", 64)
	ref := "paca://forge.example.com/paca/images/golang:1.27.4-bookworm-amd64@" + digest
	_, release, err := box.exec.Prepare(context.Background(), execute.Image{Ref: ref}, io.Discard, execute.Direct{})
	if err != nil {
		t.Fatal(err)
	}
	release()
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "image pull ssh://git@forge.example.com:2222/paca.git/images/golang:1.27.4-bookworm-amd64@" + digest + " --name"
	if !strings.Contains(string(calls), want) {
		t.Fatalf("calls:\n%s\nmissing %q", calls, want)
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
		{Platform: ci.PlatformWindows, Arch: ci.ArchAMD64},
	}}
	for _, tc := range []struct {
		name, platform, arch string
		ok                   bool
	}{
		{"linux", ci.PlatformLinux, ci.ArchAMD64, true},
		{"macos", ci.PlatformMacOS, ci.ArchARM64, true},
		{"windows", ci.PlatformWindows, ci.ArchAMD64, true},
		{"wrong arch", ci.PlatformLinux, ci.ArchARM64, false},
		{"wrong platform", ci.PlatformMacOS, ci.ArchAMD64, false},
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

	// windows-arm64 is not a guest any backend supports, not merely one this
	// runner does not advertise.
	if _, err := box.guestFor(&runnerJob{ID: "r1", Platform: ci.PlatformWindows, Architecture: ci.ArchARM64}); err == nil || !strings.Contains(err.Error(), "amd64 only") {
		t.Fatalf("a windows arm64 job was not refused as unsupported: %v", err)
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
		job       string
		want      string
		wantError string
	}{
		{"silent job on a bridge runner", ci.NetworkBridge, "", ci.NetworkBridge, ""},
		{"silent job on a closed runner", ci.NetworkNone, "", ci.NetworkNone, ""},
		{"none on a bridge runner", ci.NetworkBridge, ci.NetworkNone, ci.NetworkNone, ""},
		{"none on a closed runner", ci.NetworkNone, ci.NetworkNone, ci.NetworkNone, ""},
		{"bridge on a bridge runner", ci.NetworkBridge, ci.NetworkBridge, ci.NetworkBridge, ""},
		{"bridge on a closed runner", ci.NetworkNone, ci.NetworkBridge, ci.NetworkNone, "network: bridge"},
		{"unknown value", ci.NetworkBridge, "host", ci.NetworkBridge, "not a network mode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			box := runnerBox{
				cfg:  boxConfig{Network: c.runner},
				caps: capsFor(c.runner),
			}
			got, err := box.networkFor(&runnerJob{ID: "r1", Network: c.job})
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

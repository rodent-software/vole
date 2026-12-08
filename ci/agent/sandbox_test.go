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

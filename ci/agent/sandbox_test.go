package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/container"
	"rodent.software/vole/ci/execute"
)

// capsFor is a container-shaped capability set for the network tests.
func capsFor(network string, services bool) execute.Capabilities {
	return execute.Capabilities{
		Backend:  "docker",
		Network:  network == ci.NetworkBridge,
		Services: services,
		Limits:   true,
	}
}

func TestNewRunnerBoxRequiresARuntime(t *testing.T) {
	if _, err := newRunnerBox(Options{ContainerRuntime: "definitely-not-a-runtime"}, "/tmp/cache"); err == nil {
		t.Fatal("an unknown container runtime was accepted")
	}
}

// The job's `network:` decides what the job gets, and the runner's own flag is only
// the default for a job that says nothing. A job that asks for more than the machine
// can give is refused before anything runs, rather than starting a build that cannot
// reach what it needs.
//
// The refusal is stated in terms of what the executor can do, not in terms of the
// container flags: that is what makes the same check correct for a backend whose
// network is not a container network at all.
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
		// A job that says nothing gets the runner's default, which is what every
		// workflow meant before the field existed.
		{"silent job on a bridge runner", ci.NetworkBridge, true, "", ci.NetworkBridge, "", nil},
		{"silent job on a closed runner", ci.NetworkNone, true, "", ci.NetworkNone, "", nil},
		// An explicit request wins in both directions: a bridge runner can withhold
		// the network, and a closed runner never silently provides one.
		{"none on a bridge runner", ci.NetworkBridge, true, ci.NetworkNone, ci.NetworkNone, "", nil},
		{"none on a closed runner", ci.NetworkNone, true, ci.NetworkNone, ci.NetworkNone, "", nil},
		{"bridge on a bridge runner", ci.NetworkBridge, true, ci.NetworkBridge, ci.NetworkBridge, "", nil},
		{"bridge on a closed runner", ci.NetworkNone, true, ci.NetworkBridge, ci.NetworkNone, "network: bridge", nil},
		// A value the validator would refuse cannot arrive through a push, but the
		// runner checks the job it was handed rather than trusting the row.
		{"unknown value", ci.NetworkBridge, true, "host", ci.NetworkBridge, "not a network mode", nil},
		// A service lives on the job's network, so the job has to ask for one.
		{"services need bridge", ci.NetworkBridge, true, "", ci.NetworkBridge, "network: bridge", []runnerService{{ID: "db", Image: "postgres:17"}}},
		{"services with none", ci.NetworkBridge, true, ci.NetworkNone, ci.NetworkNone, "network: bridge", []runnerService{{ID: "db", Image: "postgres:17"}}},
		{"services with a bridge job", ci.NetworkBridge, true, ci.NetworkBridge, ci.NetworkBridge, "", []runnerService{{ID: "db", Image: "postgres:17"}}},
		// A backend that cannot start services beside a job says so before the job
		// runs, rather than starting the job without the database it declares.
		{"services on a backend without them", ci.NetworkBridge, false, ci.NetworkBridge, ci.NetworkBridge, "cannot start beside a job", []runnerService{{ID: "db", Image: "postgres:17"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			box := runnerBox{
				cfg:  container.Config{Network: c.runner},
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

// A runtime whose binary is on PATH but which cannot create a container is the
// machine's problem, not the repository's: the probe runs before the first lease, so
// no job is taken and none is recorded as a failure of a commit that never ran a
// step.
func TestRunRefusesARuntimeThatCannotCreateAContainer(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
echo 'Error: default OCI runtime "crun" not found: invalid argument' >&2
exit 125
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	err := Run(context.Background(), Options{
		Remote:           "ssh://git@example.invalid:2222",
		Dir:              t.TempDir(),
		ContainerRuntime: "docker",
	})
	want := `cannot run a container with docker: Error: default OCI runtime "crun" not found: invalid argument`
	if err == nil || err.Error() != want {
		t.Fatalf("Run = %v, want %q", err, want)
	}
}

// The size of the job's /tmp is the operator's, and it reaches the settings the
// executor actually uses.
func TestRunnerBoxCarriesTheTmpfsLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	box, err := newRunnerBox(Options{ContainerRuntime: "docker", ContainerTmpfs: "3g"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if box.cfg.Tmpfs != "3g" {
		t.Fatalf("tmpfs = %q, want 3g", box.cfg.Tmpfs)
	}
	if box.caps.Backend != "docker" {
		t.Fatalf("backend = %q, want docker", box.caps.Backend)
	}
}

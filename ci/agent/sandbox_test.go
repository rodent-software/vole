package agent

import (
	"strings"
	"testing"

	"github.com/rodent-software/vole/ci"
	"github.com/rodent-software/vole/ci/container"
)

func TestContainerOptionsRequireRuntime(t *testing.T) {
	if _, err := containerOptions(Options{ContainerRuntime: "definitely-not-a-runtime"}, "/tmp/cache"); err == nil {
		t.Fatal("an unknown container runtime was accepted")
	}
}

// The job's `network:` decides what the container gets, and the runner's own flag is
// only the default for a job that says nothing. A job that asks for more than the
// machine can give is refused before anything runs, rather than starting a build that
// cannot reach what it needs.
func TestNetworkForUsesTheJobsRequest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		runner    string
		job       string
		want      string
		wantError string
	}{
		// A job that says nothing gets the runner's default, which is what every
		// workflow meant before the field existed.
		{"silent job on a bridge runner", ci.NetworkBridge, "", ci.NetworkBridge, ""},
		{"silent job on a closed runner", ci.NetworkNone, "", ci.NetworkNone, ""},
		// An explicit request wins in both directions: a bridge runner can withhold
		// the network, and a closed runner never silently provides one.
		{"none on a bridge runner", ci.NetworkBridge, ci.NetworkNone, ci.NetworkNone, ""},
		{"none on a closed runner", ci.NetworkNone, ci.NetworkNone, ci.NetworkNone, ""},
		{"bridge on a bridge runner", ci.NetworkBridge, ci.NetworkBridge, ci.NetworkBridge, ""},
		{"bridge on a closed runner", ci.NetworkNone, ci.NetworkBridge, ci.NetworkNone, "network: bridge"},
		// A value the validator would refuse cannot arrive through a push, but the
		// runner checks the job it was handed rather than trusting the row.
		{"unknown value", ci.NetworkBridge, "host", ci.NetworkBridge, "not a network mode"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			box := runnerBox{Config: container.Config{Network: c.runner}}
			cfg, err := box.networkFor(&runnerJob{ID: "r1", Network: c.job})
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
			if cfg.Network != c.want {
				t.Fatalf("network %q on a %s runner = %q, want %q", c.job, c.runner, cfg.Network, c.want)
			}
		})
	}
}

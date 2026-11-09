package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/container"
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
		services  []runnerService
	}{
		// A job that says nothing gets the runner's default, which is what every
		// workflow meant before the field existed.
		{"silent job on a bridge runner", ci.NetworkBridge, "", ci.NetworkBridge, "", nil},
		{"silent job on a closed runner", ci.NetworkNone, "", ci.NetworkNone, "", nil},
		// An explicit request wins in both directions: a bridge runner can withhold
		// the network, and a closed runner never silently provides one.
		{"none on a bridge runner", ci.NetworkBridge, ci.NetworkNone, ci.NetworkNone, "", nil},
		{"none on a closed runner", ci.NetworkNone, ci.NetworkNone, ci.NetworkNone, "", nil},
		{"bridge on a bridge runner", ci.NetworkBridge, ci.NetworkBridge, ci.NetworkBridge, "", nil},
		{"bridge on a closed runner", ci.NetworkNone, ci.NetworkBridge, ci.NetworkNone, "network: bridge", nil},
		// A value the validator would refuse cannot arrive through a push, but the
		// runner checks the job it was handed rather than trusting the row.
		{"unknown value", ci.NetworkBridge, "host", ci.NetworkBridge, "not a network mode", nil},
		// A service lives on the job's network, so the job has to ask for one.
		{"services need bridge", ci.NetworkBridge, "", ci.NetworkBridge, "network: bridge", []runnerService{{ID: "db", Image: "postgres:17"}}},
		{"services with none", ci.NetworkBridge, ci.NetworkNone, ci.NetworkNone, "network: bridge", []runnerService{{ID: "db", Image: "postgres:17"}}},
		{"services with a bridge job", ci.NetworkBridge, ci.NetworkBridge, ci.NetworkBridge, "", []runnerService{{ID: "db", Image: "postgres:17"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			box := runnerBox{Config: container.Config{Network: c.runner}}
			cfg, err := box.networkFor(&runnerJob{ID: "r1", Network: c.job, Services: c.services})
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

// The job sandbox stops the job first, reads a service's output, then removes the
// service and the network. The failure paths rely on this order: logs are gone once
// the container is removed, and a network with a member cannot be removed.
func TestJobSandboxCollectsServiceLogsBeforeStopping(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
cmd="$1"; shift
state="${FAKE_STATE:?}"
case "$cmd" in
run)
	name=
	while [ $# -gt 0 ]; do
		case "$1" in
		--name) name="$2"; shift 2 ;;
		*) shift ;;
		esac
	done
	printf 'run %s\n' "$name" >> "$state/calls"
	;;
logs)
	printf 'db says hi\n'
	printf 'logs %s\n' "$1" >> "$state/calls"
	;;
rm)
	for last in "$@"; do :; done
	printf 'rm %s\n' "$last" >> "$state/calls"
	;;
network)
	sub="$1"; shift
	case "$sub" in
	create)
		name=
		while [ $# -gt 0 ]; do
			case "$1" in
			--label) shift 2 ;;
			*) name="$1"; shift ;;
			esac
		done
		printf 'network create %s\n' "$name" >> "$state/calls"
		;;
	rm)
		printf 'network rm %s\n' "$1" >> "$state/calls"
		;;
	esac
	;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_STATE", state)

	cfg, err := containerOptions(Options{ContainerRuntime: "docker"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	net, err := container.CreateNetwork(context.Background(), cfg.Config, "vole-test-net", map[string]string{"vole.runner.id": cfg.id})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := container.StartService(cfg.Config, container.ServiceSpec{
		Name: "svc-db", Alias: "db", Image: "postgres:17",
	})
	if err != nil {
		t.Fatal(err)
	}
	box := &jobSandbox{services: []*container.Container{svc}, serviceIDs: []string{"db"}, network: net}
	var out strings.Builder
	box.StopWithLogs(&out)
	if got := out.String(); !strings.Contains(got, "=== service db ===") || !strings.Contains(got, "db says hi") {
		t.Fatalf("service log = %q", got)
	}
	calls, err := os.ReadFile(filepath.Join(state, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	order := string(calls)
	logsAt := strings.Index(order, "logs svc-db")
	rmAt := strings.Index(order, "rm svc-db")
	netAt := strings.Index(order, "network rm vole-test-net")
	if logsAt < 0 || rmAt < 0 || netAt < 0 || !(logsAt < rmAt && rmAt < netAt) {
		t.Fatalf("wrong cleanup order:\n%s", order)
	}
	// A second stop must not re-read or re-remove anything.
	out.Reset()
	box.StopWithLogs(&out)
	if out.Len() != 0 {
		t.Fatalf("a second stop wrote %q", out.String())
	}
}

func TestCleanupStaleNetworksSkipsALiveRunner(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "calls")
	script := `#!/bin/sh
cmd="$1"; shift
case "$cmd" in
network)
	sub="$1"; shift
	case "$sub" in
	ls)
		printf 'dead-net\nlive-net\n'
		;;
	inspect)
		for last in "$@"; do :; done
		case "$last" in
		dead-net) printf '{"vole.runner.pid":"999999"}\n' ;;
		live-net) printf '{"vole.runner.pid":"%s"}\n' "$FAKE_LIVE_PID" ;;
		esac
		;;
	rm)
		printf 'network rm %s\n' "$1" >> "${FAKE_STATE:?}"
		;;
	esac
	;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_STATE", state)
	t.Setenv("FAKE_LIVE_PID", strconv.Itoa(os.Getpid()))

	cleanupStaleNetworks(runnerBox{Config: container.Config{Runtime: "docker"}, id: "runner1"})
	calls, err := os.ReadFile(state)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "network rm dead-net") {
		t.Fatalf("a dead runner's network was not removed:\n%s", calls)
	}
	if strings.Contains(string(calls), "network rm live-net") {
		t.Fatalf("a live runner's network was removed:\n%s", calls)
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

// The size of the job's /tmp is the operator's, and it reaches the container settings
// the runner actually uses.
func TestContainerOptionsCarryTheTmpfsLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	box, err := containerOptions(Options{ContainerRuntime: "docker", ContainerTmpfs: "3g"}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if box.Tmpfs != "3g" {
		t.Fatalf("tmpfs = %q, want 3g", box.Tmpfs)
	}
}

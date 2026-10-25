package agent

// Container execution for one job.
//
// The runner process stays on the host: it holds the SSH key and the trusted Git
// cache, leases work, publishes the record, and uploads artifacts. The workflow
// steps run in a container built from the image the job names. One container per
// job is the isolation boundary: a job cannot see the runner's key, and the next
// job starts with a clean container and a fresh job tree.
//
// The image is part of the workflow, so a job carries the environment it needs.
// A custom .vole/images definition is built by the runner before the container
// starts; a registry reference is used as written.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// keepAlive is PID 1's command. Vole runs each step with exec, so the container
// has to stay up between steps. `/bin/sh` is also what the steps need, which keeps
// the requirement to one the image must satisfy anyway.
const keepAlive = `trap 'exit 0' TERM INT; while :; do sleep 3600; done`

type containerConfig struct {
	runtime string
	network string
	pull    string
	user    string
	userns  string
	memory  string
	cpus    string
	pids    int
	// id is stable for one runner cache, so a stale container from a previous
	// process using the same --dir can be found at startup. pid says whether that
	// process is still alive: two runners may share a cache by mistake, and one
	// must not remove the other's container.
	id  string
	pid int
}

// containerOptions validates the runner's container settings and fills in the
// defaults. It runs before the runner connects, so a missing runtime or an invalid
// option is a startup error rather than a job that fails mysteriously after it has
// been leased.
func containerOptions(opts Options, cache string) (containerConfig, error) {
	cfg := containerConfig{
		runtime: strings.TrimSpace(opts.ContainerRuntime),
		network: strings.TrimSpace(opts.ContainerNetwork),
		pull:    strings.TrimSpace(opts.ContainerPull),
		user:    strings.TrimSpace(opts.ContainerUser),
		userns:  strings.TrimSpace(opts.ContainerUserns),
		memory:  strings.TrimSpace(opts.ContainerMemory),
		cpus:    strings.TrimSpace(opts.ContainerCPUs),
		pids:    opts.ContainerPIDs,
	}
	if cfg.runtime == "" {
		cfg.runtime = "docker"
	}
	switch cfg.runtime {
	case "docker", "podman", "nerdctl":
	default:
		return containerConfig{}, fmt.Errorf("--container-runtime %q is not supported; use docker, podman, or nerdctl", cfg.runtime)
	}
	if _, err := exec.LookPath(cfg.runtime); err != nil {
		return containerConfig{}, fmt.Errorf("--container-runtime %s is not on PATH: %w", cfg.runtime, err)
	}
	if cfg.network == "" {
		cfg.network = "none"
	}
	switch cfg.network {
	case "none", "bridge":
	default:
		return containerConfig{}, fmt.Errorf("--container-network %q is not supported; use none or bridge", cfg.network)
	}
	if cfg.pull == "" {
		cfg.pull = "missing"
	}
	switch cfg.pull {
	case "missing", "always", "never":
	default:
		return containerConfig{}, fmt.Errorf("--container-pull %q is not supported; use missing, always, or never", cfg.pull)
	}
	defaultUser := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	if cfg.user == "" {
		cfg.user = defaultUser
	}
	if strings.ContainsAny(cfg.user, " \t\r\n") {
		return containerConfig{}, fmt.Errorf("--container-user %q is not a user", cfg.user)
	}
	if strings.ContainsAny(cfg.userns, " \t\r\n") {
		return containerConfig{}, fmt.Errorf("--container-userns %q is not a user namespace mode", cfg.userns)
	}
	if cfg.userns == "" && cfg.runtime == "podman" && os.Geteuid() != 0 && cfg.user == defaultUser {
		// Rootless Podman maps container root to the runner user but maps other
		// UIDs through subuids. keep-id makes the numeric --container-user line up
		// with the host user, so the bind-mounted job tree is writable. A user that
		// intentionally overrides --container-user may need a different mode.
		cfg.userns = "keep-id"
	}
	if cfg.pids < 0 {
		return containerConfig{}, fmt.Errorf("--container-pids must not be negative")
	}
	// One stable id per cache directory: the cache belongs to a runner, and the id
	// lets a restarted runner find containers a killed predecessor left behind.
	sum := sha256.Sum256([]byte(cache + "\x00" + opts.Remote))
	cfg.id = fmt.Sprintf("%x", sum[:6])
	cfg.pid = os.Getpid()
	return cfg, nil
}

// cleanupStaleContainers removes containers from an earlier process that used this
// runner's cache. Normally the executor removes its own container, but a killed
// runner leaves the keepalive process behind.
func cleanupStaleContainers(cfg containerConfig) {
	out, err := exec.Command(cfg.runtime, "ps", "-a",
		"--filter", "label=vole.runner.id="+cfg.id,
		"--format", `{{.ID}}	{{.Label "vole.runner.pid"}}`).Output()
	if err != nil {
		return // the first job will report a runtime problem with more context
	}
	var stale []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		pid, _ := strconv.Atoi(fields[len(fields)-1])
		if pid > 0 && processAlive(pid) {
			continue // another runner using the same cache is still working
		}
		stale = append(stale, fields[0])
	}
	if len(stale) == 0 {
		return
	}
	args := append([]string{"rm", "-f"}, stale...)
	_ = exec.Command(cfg.runtime, args...).Run()
}

// containerRunArgs is pure so the argument list can be checked without a daemon.
// The defaults are deliberately closed: no host mounts beyond the job tree, no
// capabilities, no writable root, and no network unless the operator asked for it.
func containerRunArgs(cfg containerConfig, image, name, work, runID string) []string {
	args := []string{
		"run", "-d", "--rm",
		"--name", name,
		"--label", "vole.runner=1",
		"--label", "vole.runner.id=" + cfg.id,
		"--label", "vole.runner.pid=" + strconv.Itoa(cfg.pid),
		"--label", "vole.run=" + runID,
		"--workdir", "/workspace",
		"--user", cfg.user,
	}
	if cfg.userns != "" {
		args = append(args, "--userns", cfg.userns)
	}
	args = append(args,
		"--env", "CI=true",
		"--env", "VOLE_CI=1",
		"--env", "GIT_TERMINAL_PROMPT=0",
		"--env", "HOME=/tmp",
		"--env", "TMPDIR=/tmp",
		"--volume", work+":/workspace:rw",
		"--tmpfs", "/tmp:rw,nosuid,nodev,mode=1777",
		"--read-only",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--init",
		"--stop-timeout", "5",
		"--network", cfg.network,
		"--pull", cfg.pull,
	)
	if cfg.pids > 0 {
		args = append(args, "--pids-limit", strconv.Itoa(cfg.pids))
	}
	if cfg.memory != "" {
		args = append(args, "--memory", cfg.memory)
	}
	if cfg.cpus != "" {
		args = append(args, "--cpus", cfg.cpus)
	}
	return append(args,
		"--entrypoint", "/bin/sh",
		image,
		"-c", keepAlive,
	)
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

type container struct {
	cfg  containerConfig
	name string
	work string
}

func startContainer(cfg containerConfig, image string, job *runnerJob, work string) (*container, error) {
	name := fmt.Sprintf("vole-%s-%s-%d", cfg.id, strings.ToLower(job.ID), job.Attempt)
	c := &container{cfg: cfg, name: name, work: work}
	cmd := exec.Command(cfg.runtime, containerRunArgs(cfg, image, name, work, job.ID)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = exec.Command(cfg.runtime, "rm", "-f", name).Run()
		return nil, fmt.Errorf("%s could not start %s: %w: %s",
			cfg.runtime, image, err, strings.TrimSpace(stderr.String()))
	}
	return c, nil
}

// execCommand runs one step in the existing container. Each step is a separate
// exec, which is what gives it its own log, timeout and exit status while keeping
// the filesystem and background processes shared with the steps around it.
func (c *container) execCommand(ctx context.Context, step runnerStep) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.cfg.runtime, "exec",
		"-w", "/workspace", c.name, "/bin/sh", "-c", step.Run)
	// The runtime ignores the client's working directory, but keeping it at the job
	// tree lets a test runtime execute the step in the same place without pretending
	// to be a container.
	cmd.Dir = c.work
	return cmd
}

// stop kills and removes the container. `rm -f` is one command that also handles a
// container that has already exited.
func (c *container) stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, c.cfg.runtime, "rm", "-f", c.name).Run()
}

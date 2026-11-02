// Package container runs a job's steps in the OCI container its image names.
//
// Two callers share it. The runner uses it as the boundary between untrusted
// repository code and the machine that executes it: one bind mount, no
// capabilities, no new privileges, and no network unless the operator asked for
// it. `vole workflow run` uses it so a local run is the run CI performs — same
// image, same environment, same paths — rather than whatever happens to be
// installed on the developer's laptop.
//
// What protects the host is the mount set and the credential boundary, not the
// writability of the container's own filesystem: the task usually runs as an
// unprivileged uid, and everything outside the image and the job tree simply is
// not reachable. The container's filesystem is left writable because images set up
// world-writable toolchain directories (Go's /go is one) for exactly this case, and
// because the whole layer is discarded with the container. It is immutable in the
// one configuration where that matters — a non-root job cannot write the parts of
// the image that DAC protects. RunsAsRoot reports the exception.
//
// The flag list below is that boundary in one place. Keeping it here is what stops
// a local run and a pushed run from quietly disagreeing about how a step executes.
package container

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/ci"
)

// KeepAlive is PID 1's command. Steps run with exec, so the container has to stay
// up between them. `/bin/sh` is also what the steps need, which keeps the
// requirement to one the image must satisfy anyway.
const KeepAlive = `trap 'exit 0' TERM INT; while :; do sleep 3600; done`

// Config is the runtime and isolation settings for one container. It is validated
// once, before any work starts, so a missing runtime or an invalid option is an
// error at startup rather than a job that fails mysteriously later.
type Config struct {
	Runtime string
	Network string
	Pull    string
	User    string
	Userns  string
	Memory  string
	CPUs    string
	PIDs    int
}

// Validate fills in the defaults and refuses settings the runtime would reject.
func Validate(cfg Config) (Config, error) {
	if cfg.Runtime == "" {
		cfg.Runtime = "docker"
	}
	switch cfg.Runtime {
	case "docker", "podman", "nerdctl":
	default:
		return Config{}, fmt.Errorf("--container-runtime %q is not supported; use docker, podman, or nerdctl", cfg.Runtime)
	}
	if _, err := exec.LookPath(cfg.Runtime); err != nil {
		return Config{}, fmt.Errorf("--container-runtime %s is not on PATH: %w", cfg.Runtime, err)
	}
	if cfg.Network == "" {
		cfg.Network = "none"
	}
	switch cfg.Network {
	case "none", "bridge":
	default:
		return Config{}, fmt.Errorf("--container-network %q is not supported; use none or bridge", cfg.Network)
	}
	if cfg.Pull == "" {
		cfg.Pull = "missing"
	}
	switch cfg.Pull {
	case "missing", "always", "never":
	default:
		return Config{}, fmt.Errorf("--container-pull %q is not supported; use missing, always, or never", cfg.Pull)
	}
	defaultUser := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	if cfg.User == "" {
		cfg.User = defaultUser
	}
	if strings.ContainsAny(cfg.User, " \t\r\n") {
		return Config{}, fmt.Errorf("--container-user %q is not a user", cfg.User)
	}
	if strings.ContainsAny(cfg.Userns, " \t\r\n") {
		return Config{}, fmt.Errorf("--container-userns %q is not a user namespace mode", cfg.Userns)
	}
	if cfg.Userns == "" && cfg.Runtime == "podman" && os.Geteuid() != 0 && cfg.User == defaultUser {
		// Rootless Podman maps container root to the caller but maps other UIDs
		// through subuids. keep-id makes the numeric --container-user line up with
		// the host user, so the bind-mounted job tree is writable. A caller that
		// intentionally overrides --container-user may need a different mode.
		cfg.Userns = "keep-id"
	}
	if cfg.PIDs < 0 {
		return Config{}, fmt.Errorf("--container-pids must not be negative")
	}
	return cfg, nil
}

// RunsAsRoot reports whether the task will run as uid 0 in its container. That is
// the one case where the image's own files are fully writable for the length of the
// job, so a caller should say so: an ordinary user is protected by the image's
// permissions, root is not.
func RunsAsRoot(cfg Config) bool {
	user := cfg.User
	if i := strings.IndexByte(user, ':'); i >= 0 {
		user = user[:i]
	}
	return user == "0" || user == "root"
}

// Mount is one extra host directory made visible in the container. It exists for
// the cache, which is a property of the runner rather than of the job: the job sees
// exactly one directory and cannot reach the namespaces around it.
type Mount struct {
	Host string
	Path string
}

// Spec is everything about one container that is not a runtime setting.
type Spec struct {
	Image  string
	Name   string
	Work   string // the job tree, bind-mounted read-write at /workspace
	Labels map[string]string
	// Mounts are extra directories to make visible. They are read-write and owned
	// by the runner's user, so a job can fill one; the caller that creates them is
	// the caller that has to bound them.
	Mounts []Mount
	// Env is the job's environment on top of the fixed set below. Names here cannot
	// collide with the reserves: the workflow validator refuses those.
	Env map[string]string
	// SecretsFile, when set, is the path of a file inside the container holding
	// `export NAME='value'` lines. Every step sources it before its own script, so a
	// secret reaches the step's shell and never an argv: the runtime's own argument
	// list is visible to every process on the host. It is a value the caller writes
	// into the job tree, so the caller owns what is in it.
	SecretsFile string
}

// ValidatePaths refuses a spec whose paths cannot be passed as `--volume`
// arguments. The separator is a colon, so a path containing one would be read as
// an extra field; a NUL or a newline would end or split the argument the runtime
// sees. The runner builds these paths itself, so this is the check that keeps that
// assumption true rather than the check that discovers it.
func ValidatePaths(s Spec) error {
	paths := []string{s.Work}
	for _, m := range s.Mounts {
		paths = append(paths, m.Host, m.Path)
	}
	if s.SecretsFile != "" {
		if !strings.HasPrefix(s.SecretsFile, "/") {
			return fmt.Errorf("the secrets file %q is not a path in the container", s.SecretsFile)
		}
		paths = append(paths, s.SecretsFile)
	}
	for _, p := range paths {
		if p == "" {
			return fmt.Errorf("container path is empty")
		}
		if strings.ContainsAny(p, ":\x00\r\n") {
			return fmt.Errorf("container path %q contains a character a volume argument cannot carry", p)
		}
	}
	return nil
}

// RunArgs is the argument list for `docker run`. It is pure so it can be checked
// without a daemon.
func RunArgs(cfg Config, s Spec) []string {
	args := []string{
		"run", "-d", "--rm",
		"--name", s.Name,
	}
	keys := make([]string, 0, len(s.Labels))
	for k := range s.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--label", k+"="+s.Labels[k])
	}
	args = append(args,
		"--workdir", "/workspace",
		"--user", cfg.User,
	)
	if cfg.Userns != "" {
		args = append(args, "--userns", cfg.Userns)
	}
	for _, kv := range []string{
		"CI=true",
		"VOLE_CI=1",
		"GIT_TERMINAL_PROMPT=0",
		"HOME=/tmp",
		"TMPDIR=/tmp",
	} {
		args = append(args, "--env", kv)
	}
	envNames := make([]string, 0, len(s.Env))
	for name := range s.Env {
		envNames = append(envNames, name)
	}
	sort.Strings(envNames)
	for _, name := range envNames {
		args = append(args, "--env", name+"="+s.Env[name])
	}
	args = append(args, "--volume", s.Work+":/workspace:rw")
	for _, m := range s.Mounts {
		args = append(args, "--volume", m.Host+":"+m.Path+":rw")
	}
	args = append(args,
		// exec is explicit because the runtime mounts a tmpfs noexec by default.
		// Compilers write their output here and then run it: `go test` and
		// `go run` both exec from GOCACHE under /tmp, so noexec breaks every Go
		// workflow. It costs no isolation a job does not already have, since the
		// workspace mount is writable and executable too.
		"--tmpfs", "/tmp:rw,nosuid,nodev,exec,mode=1777",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--init",
		"--stop-timeout", "5",
		"--network", cfg.Network,
		"--pull", cfg.Pull,
	)
	if cfg.PIDs > 0 {
		args = append(args, "--pids-limit", strconv.Itoa(cfg.PIDs))
	}
	if cfg.Memory != "" {
		args = append(args, "--memory", cfg.Memory)
	}
	if cfg.CPUs != "" {
		args = append(args, "--cpus", cfg.CPUs)
	}
	return append(args,
		"--entrypoint", "/bin/sh",
		s.Image,
		"-c", KeepAlive,
	)
}

// SecretsEnv renders the values a job runs with as the file a step sources. Each
// line exports one variable, and the value is POSIX single-quoted, so a quote
// becomes '\” and a newline stays a newline; nothing is interpolated and no value
// is part of any command line. Names are sorted so the file is the same bytes for
// the same values.
func SecretsEnv(values map[string]string) ([]byte, error) {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		value := values[name]
		if strings.ContainsRune(value, 0) {
			// A NUL would end the string the shell reads and turn the rest into a
			// command, so it cannot be written even though the store refuses it.
			return nil, fmt.Errorf("secret %s contains a NUL byte", name)
		}
		b.WriteString("export " + name + "='")
		b.WriteString(strings.ReplaceAll(value, "'", `'\''`))
		b.WriteString("'\n")
	}
	return []byte(b.String()), nil
}

// Container is one running container.
type Container struct {
	cfg     Config
	name    string
	work    string
	secrets string
}

// Start creates the container and waits for it to be running. A runtime that
// cannot start it is reported with the runtime's own message: a pull failure and a
// bad flag look the same from here, and the message is what tells them apart.
func Start(cfg Config, s Spec) (*Container, error) {
	if err := ValidatePaths(s); err != nil {
		return nil, err
	}
	c := &Container{cfg: cfg, name: s.Name, work: s.Work, secrets: s.SecretsFile}
	cmd := exec.Command(cfg.Runtime, RunArgs(cfg, s)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = exec.Command(cfg.Runtime, "rm", "-f", s.Name).Run()
		return nil, fmt.Errorf("%s could not start %s: %w: %s",
			cfg.Runtime, s.Image, err, strings.TrimSpace(stderr.String()))
	}
	return c, nil
}

// Exec runs one step in the existing container. Each step is a separate exec,
// which is what gives it its own log, timeout and exit status while keeping the
// filesystem and background processes shared with the steps around it.
func (c *Container) Exec(ctx context.Context, script string) *exec.Cmd {
	// A step's script is prefixed with the secrets file rather than handed the
	// values, so each step's shell exports them and no value appears in the
	// runtime's argument list. A step that shadows one of its own is the step's
	// business: the file is its own environment.
	if c.secrets != "" {
		script = ". " + c.secrets + "\n" + script
	}
	cmd := exec.CommandContext(ctx, c.cfg.Runtime, "exec",
		"-w", "/workspace", c.name, "/bin/sh", "-c", script)
	// The runtime ignores the client's working directory, but keeping it at the job
	// tree lets a test runtime execute the step in the same place without pretending
	// to be a container.
	cmd.Dir = c.work
	return cmd
}

// Stop kills and removes the container. `rm -f` is one command that also handles a
// container that has already exited.
func (c *Container) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, c.cfg.Runtime, "rm", "-f", c.name).Run()
}

// ImageTag names the image built from a definition. The digest is what the image
// means, so a changed definition builds a different tag and an unchanged one is
// reused across jobs and across runs.
func ImageTag(imageFile, digest string) string {
	sha := digest
	if len(sha) > 16 {
		sha = sha[:16]
	}
	return "vole/image-file:" + imageFile + "-" + sha
}

// Exists reports whether an image is present locally.
func Exists(runtime, tag string) bool {
	return exec.Command(runtime, "image", "inspect", tag).Run() == nil
}

// Build renders an image definition and builds it. It is for callers with nothing
// else to keep alive; a runner builds through its own command loop so a long build
// keeps its lease.
func Build(ctx context.Context, cfg Config, definition, tag string, out io.Writer) error {
	dockerfile, err := ci.RenderImage(definition)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "vole-image-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		return err
	}
	args := []string{"build", "-t", tag, "-f", filepath.Join(dir, "Dockerfile"), dir}
	switch {
	case cfg.Pull == "always" && cfg.Runtime == "podman":
		args = append(args, "--pull=always")
	case cfg.Pull == "always":
		args = append(args, "--pull")
	}
	cmd := exec.CommandContext(ctx, cfg.Runtime, args...)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building image %s: %w", tag, err)
	}
	if !Exists(cfg.Runtime, tag) {
		return fmt.Errorf("building image %s produced no image", tag)
	}
	return nil
}

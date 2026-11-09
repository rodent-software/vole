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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"rodent.software/vole/ci"
)

// MaxServiceLogBytes bounds one service's output in an attempt log. A database
// that fails to start says why at the end; the tail is what the reader needs,
// and the cap keeps three services from crowding out the steps.
const MaxServiceLogBytes = 256 << 10

// DefaultPIDs bounds a container's processes when the operator does not. A build
// that needs more than this many threads or children is misconfigured; the point of
// the default is that a fork bomb costs the job, not the machine.
const DefaultPIDs = 2048

// DefaultTmpfs is the size of the job's /tmp when --container-tmpfs is not given. It
// is a tmpfs, so it is memory, and an unbounded one is a job that can fill the
// machine's RAM without writing a single byte to the workspace.
const DefaultTmpfs = "1g"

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
	// Tmpfs is the size of the job's /tmp, which is a tmpfs in RAM: a compile that
	// writes its output there and then runs it must not be able to take the machine
	// with it. It cannot exceed Memory when both are set, because tmpfs pages are
	// charged to the container's own cgroup.
	Tmpfs string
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
	// Zero means the default, not "no limit": a job that can fork without a bound is
	// a fork bomb away from taking the machine, and a bound nobody set is the easiest
	// one to be missing. An operator who wants a different number sets it.
	if cfg.PIDs == 0 {
		cfg.PIDs = DefaultPIDs
	}
	if cfg.Tmpfs == "" {
		cfg.Tmpfs = DefaultTmpfs
	}
	if strings.ContainsAny(cfg.Tmpfs, " \t\r\n") {
		return Config{}, fmt.Errorf("--container-tmpfs %q is not a size", cfg.Tmpfs)
	}
	return cfg, nil
}

// ProbeTimeout bounds the startup probe. It is generous because the first `info`
// on a machine that has never run a container initializes the runtime's storage;
// on a runner that has run a job it answers in milliseconds.
const ProbeTimeout = 60 * time.Second

// Probe proves the runtime can create a container, not just that its binary is on
// PATH, so a runner that cannot run a job refuses to serve instead of taking one
// and failing it.
//
// A missing OCI runtime, an unwritable run root, a storage driver the kernel will
// not load, and an unset or missing XDG_RUNTIME_DIR all pass the LookPath check in
// Validate and none of them can start a container. They are the states that make a
// runtime exit 125 on the first job, and every one of them makes `info` fail. It is
// cheap, it pulls no image, and it is the same query whether a job is run here or
// on a runner.
//
// The error names the runtime and repeats its own last word, because "exited 125"
// is what left an operator reading a job log to find out that the machine, not the
// repository, was broken.
func Probe(ctx context.Context, cfg Config) error {
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	// Both streams, one buffer: docker reports a daemon it cannot reach on stderr
	// and podman writes a warning there before the error, while the report on
	// success goes to stdout and is not read.
	cmd := exec.CommandContext(ctx, cfg.Runtime, "info")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err == nil {
		return nil
	}
	reason := lastLine(out.String())
	if ctx.Err() == context.DeadlineExceeded {
		reason = fmt.Sprintf("%s info did not finish within %s", cfg.Runtime, ProbeTimeout)
	}
	if reason == "" {
		reason = err.Error()
	}
	return fmt.Errorf("cannot run a container with %s: %s", cfg.Runtime, reason)
}

// lastLine is the runtime's own verdict: podman ends with "Error: default OCI
// runtime \"crun\" not found" after any number of warnings above it, and docker
// says one line. The warnings are not the cause, so they are not repeated.
func lastLine(out string) string {
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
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

// tmpfsArg is the /tmp mount, with its own size. exec is explicit because the
// runtime mounts a tmpfs noexec by default; compilers write their output here and
// then run it, so noexec breaks every Go workflow.
func tmpfsArg(cfg Config) string {
	size := cfg.Tmpfs
	if size == "" {
		// Validate fills this in; a Config built by hand still gets a mounted /tmp with
		// a size rather than one that is unbounded, because "no size" is the failure
		// mode this exists to prevent.
		size = DefaultTmpfs
	}
	return "/tmp:rw,nosuid,nodev,exec,mode=1777,size=" + size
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
		"--tmpfs", tmpfsArg(cfg),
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

// ServiceSpec is one server container started beside a job: a database, a queue,
// or another process the steps reach by name. It has no job tree and no secrets
// file, and it runs the image's own command rather than a keepalive shell.
type ServiceSpec struct {
	// Name is the container's name on the runtime. It is unique to this attempt.
	Name string
	// Alias is the name the job's network resolves to this container. It is the
	// service's declared name, so a step connects to `db:5432`.
	Alias  string
	Image  string
	Env    map[string]string
	Labels map[string]string
}

// ServiceRunArgs is the argument list for a service container. It is the same
// isolation as RunArgs where that makes sense: the job's user, capabilities
// dropped, no-new-privileges, a tmpfs /tmp, the runtime's resource limits, and the
// network the job was given. What is absent is the point: no workspace mount, no
// cache mount, no secrets file, and no entrypoint override.
func ServiceRunArgs(cfg Config, s ServiceSpec) []string {
	args := []string{
		"run", "-d",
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
	args = append(args, "--user", cfg.User)
	if cfg.Userns != "" {
		args = append(args, "--userns", cfg.Userns)
	}
	if s.Alias != "" {
		args = append(args, "--network-alias", s.Alias)
	}
	names := make([]string, 0, len(s.Env))
	for name := range s.Env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		args = append(args, "--env", name+"="+s.Env[name])
	}
	args = append(args,
		"--tmpfs", tmpfsArg(cfg),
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
	return append(args, s.Image)
}

// StartService creates a service container and waits for the runtime to report it
// started. The container is not removed with --rm: the runner reads its log before
// removing it, and a killed runner's leftovers are found by their labels.
func StartService(cfg Config, s ServiceSpec) (*Container, error) {
	c := &Container{cfg: cfg, name: s.Name}
	cmd := exec.Command(cfg.Runtime, ServiceRunArgs(cfg, s)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = exec.Command(cfg.Runtime, "rm", "-f", s.Name).Run()
		return nil, fmt.Errorf("%s could not start service %s: %w: %s",
			cfg.Runtime, s.Alias, err, strings.TrimSpace(stderr.String()))
	}
	return c, nil
}

// Running reports whether the runtime still has the container up. A service that
// exited before the steps begin is a failed job, not a connection error later.
func (c *Container) Running(ctx context.Context) (bool, error) {
	out, err := exec.CommandContext(ctx, c.cfg.Runtime, "inspect",
		"--format", "{{.State.Running}}", c.name).Output()
	if err != nil {
		return false, fmt.Errorf("%s inspect %s: %w", c.cfg.Runtime, c.name, err)
	}
	switch strings.TrimSpace(string(out)) {
	case "true", "running":
		return true, nil
	}
	return false, nil
}

// Logs reads the container's output, keeping the last max bytes. A service that
// failed usually says why at the end, so the tail is the useful part; max also
// bounds what one service can add to an attempt log. A non-zero runtime exit with
// output is not an error here: the output is what the caller wanted.
func (c *Container) Logs(ctx context.Context, max int64) ([]byte, error) {
	if max <= 0 {
		max = 256 << 10
	}
	tail := &tailBuffer{max: max}
	cmd := exec.CommandContext(ctx, c.cfg.Runtime, "logs", c.name)
	cmd.Stdout = tail
	cmd.Stderr = tail
	err := cmd.Run()
	data := tail.Bytes()
	if err != nil && len(data) == 0 {
		return nil, fmt.Errorf("%s logs %s: %w", c.cfg.Runtime, c.name, err)
	}
	return data, nil
}

// tailBuffer keeps the last max bytes written to it. The runtime's stdout and
// stderr are copied by two goroutines, so the writes are serialized here; without
// the lock the two streams would race and corrupt the tail.
type tailBuffer struct {
	mu   sync.Mutex
	max  int64
	data []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if int64(len(p)) >= b.max {
		b.data = append(b.data[:0], p[int64(len(p))-b.max:]...)
		return len(p), nil
	}
	b.data = append(b.data, p...)
	if int64(len(b.data)) > b.max {
		b.data = append(b.data[:0], b.data[int64(len(b.data))-b.max:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.data...)
}

// Network is one user-defined network created for an attempt. The job and its
// services are its only members, so service names resolve inside it and nowhere
// else.
type Network struct {
	cfg  Config
	name string
}

// CreateNetwork makes the per-attempt network. The labels are the same runner and
// run labels a container carries, so a killed runner's network is found the same
// way its containers are.
func CreateNetwork(ctx context.Context, cfg Config, name string, labels map[string]string) (*Network, error) {
	args := []string{"network", "create"}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--label", k+"="+labels[k])
	}
	args = append(args, name)
	cmd := exec.CommandContext(ctx, cfg.Runtime, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s could not create network %s: %w: %s",
			cfg.Runtime, name, err, strings.TrimSpace(stderr.String()))
	}
	return &Network{cfg: cfg, name: name}, nil
}

// Name is what the job container and its services pass as their network.
func (n *Network) Name() string { return n.name }

// Remove deletes the network. It is best effort on a path that is already failing:
// a network with a container still attached cannot be removed, and the container
// cleanup is what runs first.
func (n *Network) Remove(ctx context.Context) error {
	return RemoveNetwork(ctx, n.cfg, n.name)
}

// RemoveNetwork deletes a network by name. Cleanup after a killed runner knows the
// name from the label listing but has no Network value, so the name is the handle.
func RemoveNetwork(ctx context.Context, cfg Config, name string) error {
	return exec.CommandContext(ctx, cfg.Runtime, "network", "rm", name).Run()
}

// ListNetworks returns the networks carrying one label. It is a list rather than a
// count so the caller can inspect each one's owner before removing it.
func ListNetworks(ctx context.Context, cfg Config, label string) ([]string, error) {
	out, err := exec.CommandContext(ctx, cfg.Runtime, "network", "ls",
		"--filter", "label="+label, "--format", "{{.Name}}").Output()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		if name := strings.TrimSpace(line); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// NetworkLabels reads a network's labels, which say which runner and process
// created it. Parsing JSON rather than a template keeps the result the same across
// the three supported runtimes.
func NetworkLabels(ctx context.Context, cfg Config, name string) (map[string]string, error) {
	out, err := exec.CommandContext(ctx, cfg.Runtime, "network", "inspect",
		"--format", "{{json .Labels}}", name).Output()
	if err != nil {
		return nil, err
	}
	var labels map[string]string
	if err := json.Unmarshal(out, &labels); err != nil {
		return nil, err
	}
	return labels, nil
}

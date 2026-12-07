// Package paca implements execute.Executor for Paca's prepared macOS guests.
//
// Paca owns the VM, the guest agent and the shares; this package maps Vole's
// job contract onto Paca's CLI. A job's image is a macOS VM image, not a Linux
// container layer stack; Prepare pulls or prepares it, and its steps run through
// `paca exec`.
package paca

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/execute"
)

const defaultBootTimeout = "180"

// Executor drives one Paca installation.
type Executor struct {
	binary string
	home   string
}

// New returns an executor using binary (empty means PACA_BIN or "paca") and the
// Paca home from PACA_HOME (empty means ~/.paca).
func New(binary string) (*Executor, error) {
	if binary == "" {
		binary = os.Getenv("PACA_BIN")
	}
	if binary == "" {
		binary = "paca"
	}
	path, err := exec.LookPath(binary)
	if err != nil {
		return nil, fmt.Errorf("paca executor: %w", err)
	}
	home := os.Getenv("PACA_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("paca executor: cannot find the home directory: %w", err)
		}
		home = filepath.Join(userHome, ".paca")
	}
	return &Executor{binary: path, home: home}, nil
}

// Capabilities reports what this backend can honour. A Paca VM can be created
// with no network device or with its NAT device, and its CPU and memory are VM
// settings, so those are real limits rather than container approximations. It
// still has no service sidecars, and steps run as the guest's admin user.
func (e *Executor) Capabilities() execute.Capabilities {
	return execute.Capabilities{
		Backend:  "paca",
		Network:  true,
		Services: false,
		Limits:   true,
		Root:     false,
	}
}

// Probe proves the CLI is installed and can talk to the local Paca state.
func (e *Executor) Probe(ctx context.Context) error {
	out, err := e.output(ctx, "version")
	if err != nil {
		return fmt.Errorf("paca executor: %w", err)
	}
	if !strings.Contains(out, "paca") {
		return fmt.Errorf("paca executor: %s does not look like paca", e.binary)
	}
	return nil
}

// Prepare resolves a local prepared Paca image, pulls a registry or paca://
// reference, or builds an image-file recipe into a new prepared image. The
// recipe is the same `from`/`env`/`run` shape a container definition uses, but
// its commands run in a macOS guest and the result is a VM snapshot, not a
// Docker image.
func (e *Executor) Prepare(
	ctx context.Context, in execute.Image, out io.Writer, run execute.Runner,
) (string, func(), error) {
	if in.Ref == "" {
		return e.prepareDefinition(ctx, in, out, run)
	}
	if ref, ok, err := ci.ParsePacaImageRef(in.Ref); err != nil {
		return "", nil, fmt.Errorf("paca executor: %w", err)
	} else if ok {
		return e.prepareRemote(ctx, ref, out, run)
	}
	name, local := e.findImage(ctx, in.Ref)
	if !local {
		name = imageNameForRef(in.Ref)
	}
	if prepared(e.home, name) {
		if out != nil {
			fmt.Fprintf(out, "using prepared paca image %s\n", name)
		}
		return name, func() {}, nil
	}
	if !local {
		if out != nil {
			fmt.Fprintf(out, "pulling paca image %s as %s\n", in.Ref, name)
		}
		if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
			"image", "pull", in.Ref, "--name", name), out); code != 0 {
			return "", nil, prepareError("pull "+in.Ref, code, lost, canceled)
		}
	} else if out != nil {
		fmt.Fprintf(out, "preparing paca image %s\n", name)
	}
	if out != nil {
		fmt.Fprintf(out, "installing the agent in paca image %s\n", name)
	}
	if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
		"image", "prepare", name), out); code != 0 {
		return "", nil, prepareError("prepare "+name, code, lost, canceled)
	}
	if !prepared(e.home, name) {
		return "", nil, fmt.Errorf("paca executor: image %q is still not prepared after prepare", name)
	}
	return name, func() {}, nil
}

// prepareRemote pulls a paca:// reference from the configured Paca remote and
// returns the prepared local image. The runner's SSH identity and Paca's own
// remote configuration are the only auth path: Vole passes no credential of its
// own. A digest-pinned reference is named by its digest, so two tags for one
// image share a pull; a tag is only an alias and is not treated as identity.
func (e *Executor) prepareRemote(
	ctx context.Context, ref ci.PacaImageRef, out io.Writer, run execute.Runner,
) (string, func(), error) {
	reference := ref.String()
	name := imageNameForPacaRef(ref)
	if prepared(e.home, name) {
		if out != nil {
			fmt.Fprintf(out, "using prepared paca image %s\n", name)
		}
		return name, func() {}, nil
	}
	if out != nil {
		fmt.Fprintf(out, "pulling paca image %s as %s\n", reference, name)
	}
	if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
		"image", "pull", reference, "--name", name), out); code != 0 {
		return "", nil, prepareError("pull "+reference, code, lost, canceled)
	}
	if !prepared(e.home, name) {
		return "", nil, fmt.Errorf(
			"paca executor: pulled image %q but it has no agent.json; the image must be prepared before it is published",
			reference)
	}
	if out != nil {
		fmt.Fprintf(out, "using prepared paca image %s\n", name)
	}
	return name, func() {}, nil
}

func (e *Executor) prepareDefinition(
	ctx context.Context, in execute.Image, out io.Writer, run execute.Runner,
) (string, func(), error) {
	if strings.TrimSpace(in.Definition) == "" {
		return "", nil, errors.New("paca executor: image-file definition is empty")
	}
	def, problems := ci.ParseImage(in.File, in.Definition)
	if len(problems) > 0 {
		return "", nil, fmt.Errorf("paca executor: %s", strings.Join(problems, "; "))
	}
	name := imageNameForDigest(in.Digest, in.Definition)
	if prepared(e.home, name) {
		if out != nil {
			fmt.Fprintf(out, "using prepared paca image %s\n", name)
		}
		return name, func() {}, nil
	}
	base, release, err := e.Prepare(ctx, execute.Image{Ref: def.From}, out, run)
	if err != nil {
		return "", nil, err
	}
	defer release()

	build := imageNameForDigest(in.Digest, in.Definition) + "-build"
	e.remove(build)
	defer e.remove(build)

	createArgs := []string{"create", base, "--name", build,
		"--boot-timeout", defaultBootTimeout, "--network", "bridge"}
	if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary, createArgs...), out); code != 0 {
		return "", nil, prepareError("create image build "+name, code, lost, canceled)
	}
	env := make([]string, 0, len(def.Env))
	for key := range def.Env {
		env = append(env, key)
	}
	sort.Strings(env)
	for index, command := range def.Run {
		args := []string{"exec", build, "--user", "root", "--cwd", "/"}
		for _, key := range env {
			args = append(args, "--env", key+"="+def.Env[key])
		}
		args = append(args, "--", "/bin/sh", "-c", command)
		if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary, args...), out); code != 0 {
			return "", nil, prepareError(fmt.Sprintf("image-file run[%d]", index), code, lost, canceled)
		}
	}
	if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
		"exec", build, "--", "/bin/sync"), out); code != 0 {
		return "", nil, prepareError("sync image build", code, lost, canceled)
	}
	if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
		"image", "commit", build, name, "--force"), out); code != 0 {
		return "", nil, prepareError("commit image "+name, code, lost, canceled)
	}
	if !prepared(e.home, name) {
		return "", nil, fmt.Errorf("paca executor: image-file build %q is not prepared", name)
	}
	return name, func() {}, nil
}

func imageNameForDigest(digest, definition string) string {
	key := strings.TrimSpace(digest)
	if key == "" {
		key = definition
	}
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("vole-image-%x", sum[:8])
}

func prepared(home, name string) bool {
	_, err := os.Stat(filepath.Join(home, "vms", name, "agent.json"))
	return err == nil
}

func prepareError(what string, code int, lost, canceled bool) error {
	switch {
	case lost:
		return fmt.Errorf("paca executor: %s: %w", what, execute.ErrLeaseLost)
	case canceled:
		return fmt.Errorf("paca executor: %s: %w", what, execute.ErrCanceled)
	default:
		return fmt.Errorf("paca executor: %s failed with exit status %d", what, code)
	}
}

func imageNameForRef(ref string) string {
	sum := sha256.Sum256([]byte(ref))
	return fmt.Sprintf("vole-%x", sum[:16])
}

// imageNameForPacaRef names the local image a paca:// reference materializes as.
// A digest pin is the identity, so tags for the same digest share one image; a
// reference with no digest is identified by its canonical form.
func imageNameForPacaRef(ref ci.PacaImageRef) string {
	key := ref.Digest
	if key == "" {
		key = ref.String()
	} else {
		key = strings.ToLower(key)
	}
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("vole-paca-%x", sum[:16])
}

// findImage looks for a local image by name or registry reference. The returned
// bool says whether the name came from local state; a local image that is not
// prepared is prepared, not pulled again.
func (e *Executor) findImage(ctx context.Context, ref string) (string, bool) {
	if _, err := os.Stat(filepath.Join(e.home, "vms", ref, "config.json")); err == nil {
		return ref, true
	}
	out, err := e.output(ctx, "image", "list")
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimSpace(fields[0])
		reference := strings.Split(strings.TrimSpace(fields[1]), "@")[0]
		if ref == name || ref == reference {
			return name, true
		}
	}
	return "", false
}

// Start creates one prepared macOS VM, copies the job tree in, and makes the
// cache and run directories available at the paths Vole's steps expect. The
// checkout is copy-in, not a live virtiofs mount: the benchmark measured the
// share ~80x slower on a small-file tree. With the warm pool enabled the cache
// and run shares are copied in and back out too, because a pre-booted guest
// cannot have a new virtiofs device attached at checkout. CopyOut returns them
// and the job tree before artifacts are read.
func (e *Executor) Start(ctx context.Context, spec execute.Spec) (execute.Sandbox, error) {
	if spec.SecretsFile != "" && !strings.HasPrefix(spec.SecretsFile, "/") {
		return nil, fmt.Errorf("paca executor: secrets file %q is not a path in the guest", spec.SecretsFile)
	}
	shares := append([]execute.Share{}, spec.Shares...)
	network := strings.TrimSpace(spec.Network)
	if network == "" {
		network = "none"
	}
	if network != "none" && network != "bridge" {
		return nil, fmt.Errorf("paca executor: network %q is not none or bridge", spec.Network)
	}
	usePool := os.Getenv("PACA_POOL") != "0"
	args := []string{"create", spec.Image, "--name", spec.Name,
		"--boot-timeout", defaultBootTimeout, "--network", network}
	// A warm pool removes macOS boot from the interactive path. A missing or
	// incompatible slot falls back to a cold boot inside paca create; the target
	// is the host's two-guest cap so a runner with --jobs 2 can keep both ready.
	if usePool {
		target := os.Getenv("PACA_POOL_TARGET")
		if target == "" {
			target = "2"
		}
		args = append(args, "--pool", "--pool-target", target)
	}
	if spec.Memory != "" {
		limit, err := memoryMiB(spec.Memory)
		if err != nil {
			return nil, fmt.Errorf("paca executor: memory limit %q: %w", spec.Memory, err)
		}
		args = append(args, "--memory", strconv.Itoa(limit))
	}
	if spec.CPUs != "" {
		cpus, err := strconv.Atoi(strings.TrimSpace(spec.CPUs))
		if err != nil || cpus < 1 {
			return nil, fmt.Errorf("paca executor: CPU limit %q is not a positive whole number", spec.CPUs)
		}
		args = append(args, "--cpu", strconv.Itoa(cpus))
	}
	if !usePool {
		seen := map[string]bool{}
		for _, share := range shares {
			if share.Host == "" || share.Path == "" {
				continue
			}
			tag := shareTag(share.Path)
			if seen[tag] {
				tag = tag + "-2"
			}
			seen[tag] = true
			args = append(args, "--share", share.Host+":"+tag+":"+share.Path)
		}
	}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, e.binary, args...)
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		e.remove(spec.Name)
		return nil, fmt.Errorf("paca create %s: %w: %s", spec.Image, err, strings.TrimSpace(stderr.String()))
	}
	workPath := spec.Work.Path
	if workPath == "" {
		workPath = "/workspace"
	}
	sb := &sandbox{
		executor: e, name: spec.Name, env: spec.Env, secrets: spec.SecretsFile,
		workHost: spec.Work.Host, workPath: workPath,
		copyShares: usePool, shares: shares,
	}
	if spec.Work.Host != "" {
		if err := e.copyIn(ctx, spec.Work.Host, spec.Name+":"+workPath); err != nil {
			e.remove(spec.Name)
			return nil, fmt.Errorf("paca cp %s -> %s: %w", spec.Work.Host, workPath, err)
		}
	}
	if usePool {
		for _, share := range shares {
			if share.Host == "" || share.Path == "" {
				continue
			}
			if err := e.copyIn(ctx, share.Host, spec.Name+":"+share.Path); err != nil {
				e.remove(spec.Name)
				return nil, fmt.Errorf("paca cp %s -> %s: %w", share.Host, share.Path, err)
			}
		}
	}
	return sb, nil
}

func (e *Executor) copyIn(ctx context.Context, source, destination string) error {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, e.binary, "cp", source, destination)
	cmd.Stdout, cmd.Stderr = io.Discard, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// memoryMiB converts a Vole/Podman-style size to the MiB Paca's create flag
// takes. Binary suffixes are the ones the container runtimes use for --memory;
// a bare number is bytes.
func memoryMiB(value string) (int, error) {
	text := strings.ToLower(strings.TrimSpace(value))
	if text == "" {
		return 0, errors.New("empty size")
	}
	multipliers := []struct {
		suffix string
		bytes  float64
	}{
		{"gib", 1 << 30}, {"mib", 1 << 20}, {"kib", 1 << 10},
		{"gb", 1e9}, {"mb", 1e6}, {"kb", 1e3},
		{"g", 1 << 30}, {"m", 1 << 20}, {"k", 1 << 10},
	}
	multiplier := float64(1)
	for _, candidate := range multipliers {
		if strings.HasSuffix(text, candidate.suffix) {
			text = strings.TrimSpace(strings.TrimSuffix(text, candidate.suffix))
			multiplier = candidate.bytes
			break
		}
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("not a positive size")
	}
	mib := int(math.Ceil(number * multiplier / (1 << 20)))
	if mib < 1 {
		mib = 1
	}
	return mib, nil
}

func shareTag(path string) string {
	switch path {
	case "/workspace":
		return "workspace"
	case "/cache":
		return "cache"
	case "/run/vole":
		return "run"
	}
	tag := strings.Trim(strings.ReplaceAll(path, "/", "-"), "-")
	if tag == "" {
		tag = "share"
	}
	return tag
}

type sandbox struct {
	executor   *Executor
	name       string
	env        map[string]string
	secrets    string
	workHost   string
	workPath   string
	copyShares bool
	shares     []execute.Share
}

func (s *sandbox) Exec(ctx context.Context, script string) *exec.Cmd {
	script = execute.StepScript(script, s.secrets)
	work := s.workPath
	if work == "" {
		work = "/workspace"
	}
	args := []string{"exec", s.name, "--cwd", work, "--user", "admin"}
	for _, key := range []string{"CI", "VOLE_CI", "GIT_TERMINAL_PROMPT", "HOME", "TMPDIR"} {
		value := map[string]string{
			"CI":                  "true",
			"VOLE_CI":             "1",
			"GIT_TERMINAL_PROMPT": "0",
			"HOME":                "/tmp",
			"TMPDIR":              "/tmp",
		}[key]
		args = append(args, "--env", key+"="+value)
	}
	keys := make([]string, 0, len(s.env))
	for key := range s.env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		args = append(args, "--env", key+"="+s.env[key])
	}
	args = append(args, "--", "/bin/sh", "-c", script)
	return exec.CommandContext(ctx, s.executor.binary, args...)
}

// CopyOut returns the job tree and, when the warm pool is in use, the copied
// cache and run directories to the host before artifacts are read.
func (s *sandbox) CopyOut(ctx context.Context) error {
	if s.workHost != "" {
		if err := s.copyOut(ctx, s.name+":"+s.workPath, s.workHost); err != nil {
			return err
		}
	}
	if s.copyShares {
		for _, share := range s.shares {
			if share.Host == "" || share.Path == "" {
				continue
			}
			if err := s.copyOut(ctx, s.name+":"+share.Path, share.Host); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *sandbox) copyOut(ctx context.Context, source, destination string) error {
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, s.executor.binary, "cp", source, destination)
	cmd.Stdout, cmd.Stderr = io.Discard, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("paca cp %s -> %s: %w: %s",
			source, destination, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (s *sandbox) StopJob()                                                { _ = s.executor.stop(s.name) }
func (s *sandbox) Stop()                                                   { s.executor.remove(s.name) }
func (s *sandbox) ServiceLogs(context.Context, int64) []execute.ServiceLog { return nil }

func (e *Executor) stop(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, e.binary, "stop", name).Run()
}

func (e *Executor) remove(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, e.binary, "rm", "--force", name).Run()
}

// Reconcile removes runs left by a killed runner. They are identified by the
// vole- prefix the runner puts on every attempt name.
func (e *Executor) Reconcile(ctx context.Context) error {
	out, err := e.output(ctx, "ps", "--format", "json")
	if err != nil {
		return nil // a backend that cannot list must not block startup
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, `"id":"vole-`) {
			continue
		}
		id := between(line, `"id":"`, `"`)
		if id != "" {
			e.remove(id)
		}
	}
	return nil
}

// Prune reclaims unreferenced blobs and, with --images, local VM images older
// than age that no run references. A zero age keeps everything, matching the
// caller's policy.
func (e *Executor) Prune(ctx context.Context, age time.Duration) (int64, error) {
	if age <= 0 {
		return 0, nil
	}
	out, err := e.output(ctx, "image", "prune", "--images", "--age",
		strconv.Itoa(int(age.Seconds())))
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "reclaimed" {
			bytes, err := strconv.ParseInt(fields[1], 10, 64)
			if err == nil {
				return bytes, nil
			}
		}
	}
	return 0, nil
}

func (e *Executor) output(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, e.binary, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w: %s", e.binary,
			strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func between(s, prefix, suffix string) string {
	start := strings.Index(s, prefix)
	if start < 0 {
		return ""
	}
	start += len(prefix)
	end := strings.Index(s[start:], suffix)
	if end < 0 {
		return ""
	}
	return s[start : start+end]
}

var _ execute.Executor = (*Executor)(nil)
var _ execute.Sandbox = (*sandbox)(nil)

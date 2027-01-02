// Package paca implements execute.Executor for Paca's Linux and macOS guests.
//
// Paca owns the VM, the guest agent and the shares; this package maps Vole's
// job contract onto Paca's CLI. A job's image is a Paca artifact, not an OCI
// layer stack; Prepare pulls or builds it, and its steps run through `paca exec`.
package paca

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/execute"
)

const (
	defaultBootTimeout = "180"
	// Per-operation ceilings keep a wedged Paca child from holding a job slot or a
	// lease forever. The runner still cancels these commands on a heartbeat; the
	// timeout is the last-resort bound when Paca or a helper process stops answering.
	imageBuildTimeout = 20 * time.Minute
	createTimeout     = 6 * time.Minute
	copyTimeout       = 10 * time.Minute
	maxCreateAttempts = 2
	createRetryDelay  = 2 * time.Second
	// secretsMountID names the one secret mount Vole passes to Paca. The source is
	// a host file Vole renders; the target is the guest path every step sources.
	secretsMountID = "vole-secrets"
)

// Executor drives one Paca installation.
type Executor struct {
	binary string
	home   string
	// locks serializes preparation of one image across job slots. Two jobs that
	// name the same definition must not build it twice into the same directory.
	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
	// active names the environments this runner currently owns so periodic
	// reconciliation removes only leftovers from crashed or expired jobs.
	activeMu sync.Mutex
	active   map[string]bool
}

// New returns an executor using binary (empty means PACA_BIN or "paca") and the
// Paca home from PACA_HOME (empty means the platform default Paca uses:
// ~/.paca, or %ProgramData%\Paca on Windows).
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
	home, err := defaultPacaHome(runtime.GOOS, os.Getenv, os.UserHomeDir)
	if err != nil {
		return nil, err
	}
	return &Executor{
		binary: path, home: home,
		locks:  map[string]*sync.Mutex{},
		active: map[string]bool{},
	}, nil
}

// NewWithRemote is retained for callers that still pass a runner remote. Vole
// stores no images remotely, so the remote is ignored.
func NewWithRemote(binary, _ string) (*Executor, error) {
	return New(binary)
}

// defaultPacaHome matches Paca's own home resolution so the executor and the
// paca CLI agree on where images and the guest assets live.
func defaultPacaHome(goos string, getenv func(string) string, userHomeDir func() (string, error)) (string, error) {
	if home := getenv("PACA_HOME"); home != "" {
		return home, nil
	}
	if goos == "windows" {
		if programData := getenv("ProgramData"); programData != "" {
			return filepath.Join(programData, "Paca"), nil
		}
	}
	userHome, err := userHomeDir()
	if err != nil {
		return "", fmt.Errorf("paca executor: cannot find the home directory: %w", err)
	}
	return filepath.Join(userHome, ".paca"), nil
}

// lockImage waits for another slot preparing the same image and returns the
// unlock function.
func (e *Executor) lockImage(name string) func() {
	e.locksMu.Lock()
	lock := e.locks[name]
	if lock == nil {
		lock = &sync.Mutex{}
		e.locks[name] = lock
	}
	e.locksMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// Capabilities reports what this backend can honour. A Paca VM can be created
// with no network device or with its NAT device, and its CPU and memory are VM
// settings, so those are real limits rather than container approximations. Steps
// run as the guest's admin user.
func (e *Executor) Capabilities() execute.Capabilities {
	return execute.Capabilities{
		Backend: "paca",
		Network: true,
		// Paca enforces v1 egress policies on the host for every supported guest
		// cell (via its netstack gateway or Windows HCN endpoint ACLs).
		Policy: true,
		Limits: true,
		// A Linux agent runs as root, so the step's environment is writable by
		// the job. A macOS agent runs as admin. The warning is advisory.
		Root:   runtime.GOOS == "linux",
		Guests: e.hostGuests(),
	}
}

// hostGuests is what this Paca installation can boot, derived from the host and
// from the assets the runtime needs. Paca's macOS host runs an arm64 macOS disk
// image and an arm64 Linux rootfs image; a Linux host runs Linux guests of its
// own architecture; a Windows host runs windows/amd64 disk guests and linux/amd64
// rootfs guests through HCS. A host whose architecture the schema does not name
// advertises nothing rather than a pair no workflow can ask for.
//
// A Linux pair is only advertised when the guest assets are actually installed: a
// runner that claims a guest it cannot boot takes the job and fails it, which is
// worse than waiting for a machine that can. Windows guests do not use those
// assets, so they are advertised independently of them.
func (e *Executor) hostGuests() []string {
	return hostGuestsFor(runtime.GOOS, runtime.GOARCH, e.checkLinuxAssets())
}

func hostGuestsFor(goos, arch string, linuxAssetsErr error) []string {
	if arch != ci.ArchAMD64 && arch != ci.ArchARM64 {
		return nil
	}
	var guests []string
	if goos == "windows" && arch == ci.ArchAMD64 {
		guests = append(guests, ci.PlatformWindows+"/"+ci.ArchAMD64)
	}
	if goos == "darwin" && arch == ci.ArchARM64 {
		guests = append(guests, ci.PlatformMacOS+"/"+arch)
	}
	if linuxAssetsErr == nil {
		switch goos {
		case "linux", "darwin":
			guests = append(guests, ci.PlatformLinux+"/"+arch)
		case "windows":
			if arch == ci.ArchAMD64 {
				guests = append(guests, ci.PlatformLinux+"/"+ci.ArchAMD64)
			}
		}
	}
	return guests
}

// checkImageGuest refuses an image whose own guest is not the one the job asked
// for. The image is the ground truth: a manifest annotation, a Paca config, or a
// recipe's base all say what the image actually boots, and a workflow that asks
// for linux/amd64 while naming a linux/arm64 image should fail here rather than
// halfway through a build in the wrong guest. An image that does not record its
// guest is left to the executor's own start path, which will report a boot
// failure with the image's name in it.
func (e *Executor) checkImageGuest(name string, in execute.Image) error {
	if strings.TrimSpace(in.Platform) == "" && strings.TrimSpace(in.Architecture) == "" {
		return nil
	}
	facts := e.facts(name)
	platform := ci.NormalizePlatform(facts.OS)
	if platform == "" || facts.Arch == "" {
		return nil
	}
	if platform == in.Platform && facts.Arch == in.Architecture {
		return nil
	}
	return fmt.Errorf("paca executor: image %q boots %s/%s, but the job asks for %s/%s",
		name, platform, facts.Arch, in.Platform, in.Architecture)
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

// checkLinuxAssets refuses a Linux job on a host that cannot boot a Linux guest.
// Paca keeps the kernel and initramfs outside the package for now, and a job
// that starts without them fails halfway through. amd64 and arm64 use Paca's
// built-in direct VMMs, and HCS uses its direct kernel boot, so Cloud Hypervisor
// is not required here. Windows installs the initramfs as
// paca-initramfs.cpio.gz.
func (e *Executor) checkLinuxAssets() error {
	return checkLinuxAssets(runtime.GOOS, e.home)
}

func checkLinuxAssets(goos, home string) error {
	kernel := os.Getenv("PACA_LINUX_KERNEL")
	if kernel == "" {
		kernel = filepath.Join(home, "assets", "linux", "vmlinuz")
	}
	if _, err := os.Stat(kernel); err != nil {
		return fmt.Errorf("paca executor: Linux guest kernel %s is missing; install Paca's Linux guest assets (paca assets install-linux on Windows, scripts/install-linux-assets.sh in a Paca checkout on Linux and macOS)", kernel)
	}
	initramfs := os.Getenv("PACA_LINUX_INITRAMFS")
	if initramfs == "" {
		name := "initramfs.cpio.gz"
		if goos == "windows" {
			name = "paca-initramfs.cpio.gz"
		}
		initramfs = filepath.Join(home, "assets", "linux", name)
	}
	if _, err := os.Stat(initramfs); err != nil {
		return fmt.Errorf("paca executor: Linux guest initramfs %s is missing; install Paca's Linux guest assets (paca assets install-linux on Windows, scripts/install-linux-assets.sh in a Paca checkout on Linux and macOS)", initramfs)
	}
	return nil
}

// Prepare builds a pinned .vole/images PacaFile into a local prepared image on
// this host. Vole does not pull images from a remote store; every image is
// self-contained from installation media and built where the job runs.
func (e *Executor) Prepare(
	ctx context.Context, in execute.Image, out io.Writer, run execute.Runner,
) (string, func(), error) {
	if strings.TrimSpace(in.Definition) == "" {
		return "", nil, fmt.Errorf("paca executor: image %q is not a PacaFile definition; Vole builds every image from .vole/images", in.Ref)
	}
	def, problems := ci.ParseImage(in.File, in.Definition)
	if len(problems) > 0 {
		return "", nil, fmt.Errorf("paca executor: %s", strings.Join(problems, "; "))
	}
	name := imageNameForDefinition(def)
	unlock := e.lockImage(name)
	defer unlock()
	ref, release, err := e.prepareDefinition(ctx, in, def, out, run)
	if err != nil {
		return "", nil, err
	}
	if err := e.checkImageGuest(ref, in); err != nil {
		if release != nil {
			release()
		}
		return "", nil, err
	}
	return ref, release, nil
}

func (e *Executor) prepareDefinition(
	ctx context.Context, in execute.Image, def *ci.ImageDef, out io.Writer, run execute.Runner,
) (string, func(), error) {
	name := imageNameForDefinition(def)
	if prepared(e.home, name) {
		if out != nil {
			fmt.Fprintf(out, "using prepared paca image %s\n", name)
		}
		return name, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "vole-image-build-*")
	if err != nil {
		return "", nil, fmt.Errorf("paca executor: image temp dir: %w", err)
	}
	defer os.RemoveAll(dir)
	file := in.File
	if strings.TrimSpace(file) == "" || strings.ContainsAny(file, `/\`) || file == "." || file == ".." {
		file = def.Name
	}
	path := filepath.Join(dir, file+".yaml")
	if err := os.WriteFile(path, []byte(in.Definition), 0o644); err != nil {
		return "", nil, fmt.Errorf("paca executor: write Pacafile: %w", err)
	}
	buildCtx, cancel := context.WithTimeout(ctx, imageBuildTimeout)
	defer cancel()
	if code, lost, canceled := run.Run(buildCtx, exec.CommandContext(buildCtx, e.binary,
		"build", "-f", path, "-t", name), out); code != 0 {
		_ = os.RemoveAll(filepath.Join(e.home, "vms", name))
		if errors.Is(buildCtx.Err(), context.DeadlineExceeded) {
			return "", nil, fmt.Errorf("paca executor: image build %s timed out after %s", name, imageBuildTimeout)
		}
		return "", nil, prepareError("image build "+name, code, lost, canceled)
	}
	if !prepared(e.home, name) {
		return "", nil, fmt.Errorf("paca executor: image-file build %q is not prepared", name)
	}
	return name, func() {}, nil
}

// imageNameForDefinition names the prepared image from the definition's
// build-affecting inputs, not its raw text. Comment, whitespace, and name edits
// reuse the same runner-local image; changing bootstrap, steps, environment, or
// any other build input gives it a new name.
func imageNameForDefinition(def *ci.ImageDef) string {
	key := ci.ImageBuildDigest(def)
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("vole-image-%x", sum[:8])
}

func prepared(home, name string) bool {
	_, err := os.Stat(filepath.Join(home, "vms", name, "agent.json"))
	return err == nil
}

// facts are the parts of a local Paca image Vole needs to run a job in it: the
// guest OS chooses the user, and a missing marker means the image is macOS (the
// only backend before Linux rootfs images).
type imageFacts struct {
	OS   string
	Arch string
	User string
	Env  map[string]string
}

func (e *Executor) facts(name string) imageFacts {
	result := imageFacts{OS: "darwin"}
	if data, err := os.ReadFile(filepath.Join(e.home, "vms", name, "config.json")); err == nil {
		var config struct {
			OS      string `json:"os"`
			Arch    string `json:"arch"`
			Process *struct {
				Env []string `json:"env"`
			} `json:"process"`
		}
		if json.Unmarshal(data, &config) == nil {
			if config.OS != "" {
				result.OS = config.OS
			}
			result.Arch = config.Arch
			if config.Process != nil {
				result.Env = make(map[string]string, len(config.Process.Env))
				for _, entry := range config.Process.Env {
					key, value, ok := strings.Cut(entry, "=")
					if ok {
						result.Env[key] = value
					}
				}
			}
		}
	}
	if data, err := os.ReadFile(filepath.Join(e.home, "vms", name, "agent.json")); err == nil {
		var marker struct {
			User    string `json:"user"`
			GuestOS string `json:"guestOS"`
		}
		if json.Unmarshal(data, &marker) == nil {
			if marker.GuestOS != "" {
				result.OS = marker.GuestOS
			}
			result.User = marker.User
		}
	}
	return result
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

// networkArg maps Vole's network names onto what Paca's guest takes. Linux and
// Windows guests call their NAT device nat; a macOS guest calls it bridge.
func networkArg(guestOS, network string) string {
	if (guestOS == "linux" || guestOS == "windows") && network == "bridge" {
		return "nat"
	}
	return network
}

// policyLayers validates the job's policy layers and turns pinned documents into
// private scratch files Paca can read for the create call. Paca snapshots the
// effective layered policy into the run directory before boot, so the scratch
// files only need to live for the create command.
func policyLayers(layers []execute.PolicyLayer) ([]string, func(), error) {
	if len(layers) == 0 {
		return nil, func() {}, nil
	}
	var dir string
	cleanup := func() {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}
	sources := make([]string, 0, len(layers))
	for i, layer := range layers {
		source := strings.TrimSpace(layer.Source)
		document := layer.Document
		switch {
		case source != "" && document != "":
			cleanup()
			return nil, func() {}, fmt.Errorf("paca executor: policy layer %d sets both a source and a document", i+1)
		case document != "":
			if err := ci.ValidatePolicy("policy", document); err != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("paca executor: %w", err)
			}
			if dir == "" {
				var err error
				dir, err = os.MkdirTemp("", "vole-policy-*")
				if err != nil {
					return nil, func() {}, fmt.Errorf("paca executor: policy temp dir: %w", err)
				}
				if err := os.Chmod(dir, 0o700); err != nil {
					cleanup()
					return nil, func() {}, fmt.Errorf("paca executor: policy temp dir: %w", err)
				}
			}
			path := filepath.Join(dir, fmt.Sprintf("policy-%d.yaml", i+1))
			if err := os.WriteFile(path, []byte(document), 0o600); err != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("paca executor: write policy: %w", err)
			}
			sources = append(sources, path)
		case source != "":
			if err := ci.ValidatePolicySource(source); err != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("paca executor: %w", err)
			}
			sources = append(sources, source)
		default:
			cleanup()
			return nil, func() {}, fmt.Errorf("paca executor: policy layer %d is empty", i+1)
		}
	}
	return sources, cleanup, nil
}

// Start creates one prepared VM, makes the job tree and shares available at the
// paths Vole's steps expect, and mounts declared secrets read-only when the job
// has delivered values. The checkout on macOS is copy-in, not a live virtiofs
// mount: the benchmark measured the share ~80x slower on a small-file tree. The
// cache and run shares are attached live at create. CopyOut returns the job tree
// before artifacts are read.
func (e *Executor) Start(ctx context.Context, spec execute.Spec) (execute.Sandbox, error) {
	facts := e.facts(spec.Image)
	if (spec.SecretsSource == "") != (spec.SecretsFile == "") {
		return nil, fmt.Errorf("paca executor: secrets source and guest target must be set together")
	}
	if spec.SecretsFile != "" && !absoluteGuestPath(facts.OS, spec.SecretsFile) {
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
	if len(spec.Policies) > 0 && network != "bridge" {
		return nil, fmt.Errorf("paca executor: an egress policy requires network bridge; network %q has no network to filter", network)
	}
	policyArgs, cleanupPolicies, err := policyLayers(spec.Policies)
	if err != nil {
		return nil, err
	}
	defer cleanupPolicies()
	run := spec.Runner
	if run == nil {
		run = execute.Direct{}
	}
	if facts.OS == "linux" {
		if err := e.checkLinuxAssets(); err != nil {
			return nil, err
		}
	}
	args := []string{"create", spec.Image, "--name", spec.Name,
		"--boot-timeout", defaultBootTimeout, "--network", networkArg(facts.OS, network)}
	for _, source := range policyArgs {
		args = append(args, "--policy", source)
	}
	if spec.SecretsSource != "" {
		args = append(args, "--secret", secretsMountID+"=file:"+spec.SecretsSource+",target="+spec.SecretsFile)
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
	seen := map[string]bool{}
	for _, share := range shares {
		if share.Host == "" || share.Path == "" {
			continue
		}
		tag := shareTag(facts.OS, share.Path)
		key := tag
		if facts.OS == "windows" {
			key = strings.ToLower(tag)
		}
		if seen[key] {
			tag = tag + "-2"
			key = tag
			if facts.OS == "windows" {
				key = strings.ToLower(tag)
			}
		}
		seen[key] = true
		shareArg := share.Host + ":" + tag + ":" + share.Path
		if share.ReadOnly {
			shareArg += ":ro"
		}
		args = append(args, "--share", shareArg)
	}
	if err := e.create(ctx, args, spec.Image, spec.Name, run); err != nil {
		e.remove(spec.Name)
		return nil, err
	}
	if facts.OS == "linux" {
		if err := e.hardenLinuxGuest(ctx, run, spec.Name, spec.SecretsFile); err != nil {
			e.remove(spec.Name)
			return nil, err
		}
	}
	workPath := spec.Work.Path
	if workPath == "" {
		workPath = ci.PathsFor(facts.OS).Work
	}
	execUser := "admin"
	switch facts.OS {
	case "linux":
		execUser = "root"
	case "windows":
		execUser = ""
	}
	sb := &sandbox{
		executor: e, name: spec.Name, env: spec.Env, secrets: spec.SecretsFile,
		workHost: spec.Work.Host, workPath: workPath,
		guestOS: facts.OS, execUser: execUser, imageEnv: facts.Env, runner: run,
	}
	if spec.Work.Host != "" {
		if err := sb.copyIn(ctx, spec.Work.Host, spec.Name+":"+workPath); err != nil {
			e.remove(spec.Name)
			return nil, fmt.Errorf("paca cp %s -> %s: %w", spec.Work.Host, workPath, err)
		}
		if shouldRestoreExecutableBits(runtime.GOOS, facts.OS) {
			if err := e.restoreExecutableBits(ctx, sb, spec.Work.Host); err != nil {
				e.remove(spec.Name)
				return nil, fmt.Errorf("restore executable bits for %s: %w", spec.Work.Host, err)
			}
		}
	}
	return sb, nil
}

// create runs `paca create` with the job's lease heartbeat and operation
// deadline, retrying a known transient guest-boot failure once after cleaning up.
func (e *Executor) create(ctx context.Context, args []string, image, name string, run execute.Runner) error {
	var lastErr error
	for attempt := 1; attempt <= maxCreateAttempts; attempt++ {
		e.markActive(name, true)
		createCtx, cancel := context.WithTimeout(ctx, createTimeout)
		var out bytes.Buffer
		cmd := exec.CommandContext(createCtx, e.binary, args...)
		code, lost, canceled := run.Run(createCtx, cmd, &out)
		timedOut := errors.Is(createCtx.Err(), context.DeadlineExceeded)
		cancel()
		if lost {
			return fmt.Errorf("paca create %s: %w", image, execute.ErrLeaseLost)
		}
		if canceled {
			return fmt.Errorf("paca create %s: %w", image, execute.ErrCanceled)
		}
		if code == 0 {
			return nil
		}
		msg := strings.TrimSpace(out.String())
		if timedOut {
			lastErr = fmt.Errorf("paca create %s timed out after %s: %s", image, createTimeout, msg)
		} else {
			lastErr = fmt.Errorf("paca create %s: exit status %d: %s", image, code, msg)
		}
		if attempt == maxCreateAttempts || ctx.Err() != nil || (!timedOut && !transientCreateFailure(msg)) {
			return lastErr
		}
		e.remove(name)
		if !sleepContext(ctx, createRetryDelay) {
			return lastErr
		}
	}
	return lastErr
}

// transientCreateFailure matches the Paca boot failures that leave no usable VM
// behind and are safe to retry once after `paca rm --force`. Deterministic errors
// such as a bad image definition or a refused secret mount do not match and fail
// immediately.
func transientCreateFailure(stderr string) bool {
	text := strings.ToLower(stderr)
	for _, marker := range []string{
		"vm host exited during boot",
		"did not become ready",
		"waiting for the guest agent",
		"i/o timeout",
		"connection reset by peer",
		"resource temporarily unavailable",
		"cannot allocate memory",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func sleepContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (s *sandbox) copyIn(ctx context.Context, source, destination string) error {
	return s.runCopy(ctx, "in", source, destination)
}

func (s *sandbox) runCopy(ctx context.Context, direction, source, destination string) error {
	copyCtx, cancel := context.WithTimeout(ctx, copyTimeout)
	defer cancel()
	run := s.runner
	if run == nil {
		run = execute.Direct{}
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(copyCtx, s.executor.binary, "cp", source, destination)
	code, lost, canceled := run.Run(copyCtx, cmd, &out)
	if lost {
		return fmt.Errorf("paca cp %s -> %s: %w", source, destination, execute.ErrLeaseLost)
	}
	if canceled {
		return fmt.Errorf("paca cp %s -> %s: %w", source, destination, execute.ErrCanceled)
	}
	if code != 0 {
		if errors.Is(copyCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("paca cp %s -> %s timed out after %s: %s", source, destination, copyTimeout, strings.TrimSpace(out.String()))
		}
		return fmt.Errorf("paca cp %s -> %s: exit status %d: %s", source, destination, code, strings.TrimSpace(out.String()))
	}
	return nil
}

// memoryMiB converts a Vole/Podman-style size to the MiB Paca's create flag
// takes. Binary suffixes are the ones a size flag uses;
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

func shareTag(guestOS, path string) string {
	if guestOS == "windows" {
		normalized := strings.ToLower(strings.ReplaceAll(path, "/", `\`))
		switch strings.TrimSuffix(normalized, `\`) {
		case `c:\workspace`:
			return "workspace"
		case `c:\cache`:
			return "cache"
		case `c:\run\vole`:
			return "run"
		}
		var b strings.Builder
		lastDash := false
		for _, r := range path {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
				r == '.', r == '_', r == '-':
				b.WriteRune(r)
				lastDash = r == '-'
			default:
				if !lastDash {
					b.WriteByte('-')
					lastDash = true
				}
			}
		}
		tag := strings.Trim(b.String(), "-.")
		if len(tag) > 64 {
			tag = strings.TrimRight(tag[:64], "-.")
		}
		if tag == "" {
			return "share"
		}
		return tag
	}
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

// absoluteGuestPath reports whether path is an absolute path inside a guest of
// this OS. POSIX guests use /; Windows guests need a drive-qualified path.
func absoluteGuestPath(guestOS, path string) bool {
	if guestOS == "windows" {
		if len(path) < 3 {
			return false
		}
		c := path[0]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			return false
		}
		return path[1] == ':' && (path[2] == '\\' || path[2] == '/')
	}
	return strings.HasPrefix(path, "/")
}

type sandbox struct {
	executor *Executor
	name     string
	env      map[string]string
	secrets  string
	workHost string
	workPath string
	guestOS  string
	execUser string
	imageEnv map[string]string
	runner   execute.Runner
}

func (s *sandbox) Exec(ctx context.Context, script string) *exec.Cmd {
	script = execute.StepScriptFor(s.guestOS, script, s.secrets)
	if s.guestOS == "linux" {
		// The guest agent starts with the kernel's default soft limit, which is
		// smaller than a parallel Go test suite needs. The step shell runs as
		// root, so it can raise the limit for itself and its children.
		script = "ulimit -Hn 65536 2>/dev/null || true\n" +
			"ulimit -Sn 65536 2>/dev/null || true\n" + script
	}
	work := s.workPath
	if work == "" {
		work = ci.PathsFor(s.guestOS).Work
	}
	// Vole owns the step budget (up to ci.MaxTimeout). Paca's exec CLI otherwise
	// defaults to a ten-minute read deadline, which cuts off long steps with an
	// "i/o timeout" even when the workflow allows more time. Zero selects Paca's
	// long ceiling; the context still cancels the process at the workflow timeout.
	args := []string{"exec", s.name, "--cwd", work, "--timeout", "0"}
	if s.execUser != "" {
		args = append(args, "--user", s.execUser)
	}
	variables := map[string]string{}
	for key, value := range s.imageEnv {
		variables[key] = value
	}
	variables["CI"] = "true"
	variables["VOLE_CI"] = "1"
	variables["GIT_TERMINAL_PROMPT"] = "0"
	// The job tree is copied in as the runner's uid, and a Linux step runs as
	// root. Git refuses a repository owned by another account, so trust the
	// disposable checkout explicitly. A workflow that sets its own Git config
	// count overrides this.
	variables["GIT_CONFIG_COUNT"] = "1"
	variables["GIT_CONFIG_KEY_0"] = "safe.directory"
	variables["GIT_CONFIG_VALUE_0"] = "*"
	if s.guestOS == "darwin" {
		variables["HOME"] = "/tmp"
		variables["TMPDIR"] = "/tmp"
	}
	for key, value := range s.env {
		variables[key] = value
	}
	keys := make([]string, 0, len(variables))
	for key := range variables {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		args = append(args, "--env", key+"="+variables[key])
	}
	if s.guestOS == "windows" {
		args = append(args, "--", "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	} else {
		args = append(args, "--", "/bin/sh", "-c", script)
	}
	return exec.CommandContext(ctx, s.executor.binary, args...)
}

// CopyOut returns the job tree to the host before artifacts are read. Cache and
// run directories are live shares, so they are already visible on the host.
func (s *sandbox) CopyOut(ctx context.Context) error {
	if s.workHost != "" {
		if err := s.runCopy(ctx, "out", s.name+":"+s.workPath, s.workHost); err != nil {
			return err
		}
	}
	return nil
}

func (s *sandbox) StopJob() { _ = s.executor.stop(s.name) }
func (s *sandbox) Stop()    { s.executor.remove(s.name) }

func (e *Executor) stop(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, e.binary, "stop", name).Run()
}

func (e *Executor) markActive(name string, active bool) {
	if name == "" {
		return
	}
	e.activeMu.Lock()
	if e.active == nil {
		e.active = map[string]bool{}
	}
	if active {
		e.active[name] = true
	} else {
		delete(e.active, name)
	}
	e.activeMu.Unlock()
}

func (e *Executor) isActive(name string) bool {
	e.activeMu.Lock()
	defer e.activeMu.Unlock()
	return e.active[name]
}

func (e *Executor) remove(name string) {
	defer e.markActive(name, false)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, e.binary, "rm", "--force", name).Run()
}

// Reconcile removes runs left by a killed runner. They are identified by the
// vole- prefix the runner puts on every attempt name.
func (e *Executor) Reconcile(ctx context.Context) error {
	listCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := e.output(listCtx, "ps", "--format", "json")
	if err != nil {
		return nil //nolint:nilerr // a backend that cannot list must not block startup
	}
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(line, `"id":"vole-`) {
			continue
		}
		id := between(line, `"id":"`, `"`)
		if id != "" && !e.isActive(id) {
			e.remove(id)
		}
	}
	return nil
}

// Prune reclaims built local images older than age that no run references. A
// zero age keeps everything, matching the caller's policy.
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

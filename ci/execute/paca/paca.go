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
	"net/url"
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
	// secretsMountID names the one secret mount Vole passes to Paca. The source is
	// a host file Vole renders; the target is the guest path every step sources.
	secretsMountID = "vole-secrets"
)

// Executor drives one Paca installation.
type Executor struct {
	binary string
	home   string
	// instanceRemote is the runner's --remote SSH URL. It is the fallback
	// remote for paca:// references into the instance's paca repository when
	// Paca has no remote configuration of its own.
	instanceRemote string
	// locks serializes preparation of one image across job slots. Two jobs that
	// name the same new definition must not build, pull, or import it twice into
	// the same directory.
	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
}

// New returns an executor using binary (empty means PACA_BIN or "paca") and the
// Paca home from PACA_HOME (empty means the platform default Paca uses:
// ~/.paca, or %ProgramData%\Paca on Windows).
func New(binary string) (*Executor, error) {
	return NewWithRemote(binary, "")
}

// NewWithRemote returns an executor for a runner whose --remote is remote. A
// paca:// reference into that instance's paca repository is pulled with a
// self-contained locator when Paca has no remote configured, so a stock runner
// does not fail an image pull just because PACA_REMOTE was not exported.
func NewWithRemote(binary, remote string) (*Executor, error) {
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
		binary: path, home: home, instanceRemote: strings.TrimSpace(remote),
		locks: map[string]*sync.Mutex{},
	}, nil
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
		Limits:  true,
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

// Prepare resolves a local prepared Paca image, pulls a paca:// reference, or
// builds a pinned Pacafile into a new prepared image. Its base is another Paca
// image. Vole does not pull, flatten, or import OCI images, so an OCI reference
// is refused here even if a caller got past the workflow and runner validators.
func (e *Executor) Prepare(
	ctx context.Context, in execute.Image, out io.Writer, run execute.Runner,
) (string, func(), error) {
	ref, release, err := e.prepare(ctx, in, out, run)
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

// prepare does the work Prepare wraps: resolve, pull, or build the image, then
// check that what it made is the guest the job asked for.
func (e *Executor) prepare(
	ctx context.Context, in execute.Image, out io.Writer, run execute.Runner,
) (string, func(), error) {
	if in.Ref == "" {
		unlock := e.lockImage(imageNameForDigest(in.Digest, in.Definition))
		defer unlock()
		return e.prepareDefinition(ctx, in, out, run)
	}
	if ref, ok, err := ci.ParsePacaImageRef(in.Ref); err != nil {
		return "", nil, fmt.Errorf("paca executor: %w", err)
	} else if ok {
		unlock := e.lockImage(imageNameForPacaRef(ref))
		defer unlock()
		return e.prepareRemote(ctx, ref, out, run)
	}
	if err := ci.ValidImageRef(in.Ref); err != nil {
		return "", nil, fmt.Errorf("paca executor: %w", err)
	}
	name, local := e.findImage(ctx, in.Ref)
	if !local {
		return "", nil, fmt.Errorf(
			"paca executor: image %q is not a local prepared Paca image; name a direct Git locator, a paca:// reference, or a local image",
			in.Ref)
	}
	unlock := e.lockImage(name)
	defer unlock()
	if prepared(e.home, name) {
		if out != nil {
			fmt.Fprintf(out, "using prepared paca image %s\n", name)
		}
		return name, func() {}, nil
	}
	if out != nil {
		fmt.Fprintf(out, "preparing paca image %s\n", name)
	}
	if out != nil {
		fmt.Fprintf(out, "installing the agent in paca image %s\n", name)
	}
	if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
		"image", "prepare", name), out); code != 0 {
		_ = os.RemoveAll(filepath.Join(e.home, "vms", name))
		return "", nil, prepareError("prepare "+name, code, lost, canceled)
	}
	if !prepared(e.home, name) {
		_ = os.RemoveAll(filepath.Join(e.home, "vms", name))
		return "", nil, fmt.Errorf("paca executor: image %q is still not prepared after prepare", name)
	}
	return name, func() {}, nil
}

// prepareRemote pulls a paca:// reference or direct Git+LFS locator and
// returns the prepared local image. A direct locator names its Git endpoint;
// a logical reference uses the configured Paca remote, or the runner's
// --remote instance for its paca repository. The runner's SSH identity is the
// only auth path: Vole passes no credential of its own. A digest-pinned
// reference is named by its digest, so two tags for one image share a pull; a
// tag is only an alias and is not treated as identity.
func (e *Executor) prepareRemote(
	ctx context.Context, ref ci.PacaImageRef, out io.Writer, run execute.Runner,
) (string, func(), error) {
	reference := ref.String()
	pullRef := e.pullReference(ref)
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
		"image", "pull", pullRef, "--name", name), out); code != 0 {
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

// pacaRemoteConfigured reports whether Paca has remote configuration of its own.
// Paca prefers PACA_REMOTE over remotes.json, so the fallback must not shadow
// either.
func (e *Executor) pacaRemoteConfigured() bool {
	if strings.TrimSpace(os.Getenv("PACA_REMOTE")) != "" {
		return true
	}
	_, err := os.Stat(filepath.Join(e.home, "remotes.json"))
	return err == nil
}

// pullReference returns the argument for `paca image pull`. A direct locator is
// already self-contained and is used as written. Paca's logical paca://
// references need a configured remote; a runner already knows the instance it
// leases from (--remote), so when Paca has no remote configuration and the
// reference names the instance's paca repository, Vole hands Paca a direct
// locator instead. Explicit Paca configuration always wins.
func (e *Executor) pullReference(ref ci.PacaImageRef) string {
	logical := ref.String()
	if ref.Locator != "" || e.instanceRemote == "" || e.pacaRemoteConfigured() {
		return logical
	}
	remote, err := url.Parse(e.instanceRemote)
	if err != nil || !strings.EqualFold(remote.Scheme, "ssh") || remote.Hostname() == "" {
		return logical
	}
	host, rest, ok := strings.Cut(ref.Name, "/")
	if !ok || !strings.EqualFold(host, remote.Hostname()) {
		return logical
	}
	key, ok := strings.CutPrefix(rest, "paca/")
	if !ok || key == "" {
		return logical
	}
	repo := *remote
	repo.Scheme = "ssh"
	repo.Path = "/paca.git"
	repo.RawPath = ""
	repo.RawQuery = ""
	repo.Fragment = ""
	var b strings.Builder
	b.WriteString(repo.String())
	b.WriteString("/")
	b.WriteString(key)
	if ref.Tag != "" {
		b.WriteString(":")
		b.WriteString(ref.Tag)
	}
	if ref.Digest != "" {
		b.WriteString("@")
		b.WriteString(strings.ToLower(ref.Digest))
	}
	return b.String()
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
	if def.File.IsScratch() {
		if err := e.buildScratchImage(ctx, name, in, def, out, run); err != nil {
			return "", nil, err
		}
	} else {
		base, release, err := e.Prepare(ctx, execute.Image{Ref: def.From}, out, run)
		if err != nil {
			return "", nil, err
		}
		defer release()

		build := name + "-build"
		e.remove(build)
		defer e.remove(build)

		baseFacts := e.facts(base)
		if baseFacts.OS == "linux" {
			if err := e.buildLinuxImage(ctx, base, name, build, def, out, run); err != nil {
				return "", nil, err
			}
		} else {
			createArgs := []string{"create", base, "--name", build,
				"--boot-timeout", defaultBootTimeout, "--network", networkArg(baseFacts.OS, "bridge")}
			if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary, createArgs...), out); code != 0 {
				return "", nil, prepareError("create image build "+name, code, lost, canceled)
			}
			if err := e.runImageSteps(ctx, build, def, baseFacts.OS, out, run); err != nil {
				return "", nil, err
			}
			if baseFacts.OS != "windows" {
				if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
					"exec", build, "--", "/bin/sync"), out); code != 0 {
					return "", nil, prepareError("sync image build", code, lost, canceled)
				}
			}
			if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
				"image", "commit", build, name, "--force"), out); code != 0 {
				return "", nil, prepareError("commit image "+name, code, lost, canceled)
			}
		}
	}
	if err := e.mergeProcessEnv(name, def.Env); err != nil {
		return "", nil, err
	}
	if !prepared(e.home, name) {
		return "", nil, fmt.Errorf("paca executor: image-file build %q is not prepared", name)
	}
	return name, func() {}, nil
}

// buildScratchImage builds an image-file definition whose from is scratch.
// Paca owns the platform-specific installation (Linux rootfs archive, macOS
// restore image, or Windows installation ISO), so the runner hands the pinned
// definition to `paca build` and asks for the image under Vole's digest name.
func (e *Executor) buildScratchImage(
	ctx context.Context, name string, in execute.Image, def *ci.ImageDef,
	out io.Writer, run execute.Runner,
) error {
	dir, err := os.MkdirTemp("", "vole-image-scratch-*")
	if err != nil {
		return fmt.Errorf("paca executor: scratch image temp dir: %w", err)
	}
	defer os.RemoveAll(dir)
	file := in.File
	if strings.TrimSpace(file) == "" || strings.ContainsAny(file, `/\`) || file == "." || file == ".." {
		file = def.Name
	}
	path := filepath.Join(dir, file+".yaml")
	if err := os.WriteFile(path, []byte(in.Definition), 0o644); err != nil {
		return fmt.Errorf("paca executor: write scratch Pacafile: %w", err)
	}
	target := "paca://local/" + name + ":latest"
	if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
		"build", "-f", path, "-t", target), out); code != 0 {
		_ = os.RemoveAll(filepath.Join(e.home, "vms", name))
		return prepareError("scratch image build "+name, code, lost, canceled)
	}
	if !prepared(e.home, name) {
		return fmt.Errorf("paca executor: scratch image-file build %q is not prepared", name)
	}
	return nil
}

// buildLinuxImage builds a Pacafile in a Linux guest. A package
// manager chowns files, and a virtiofs copy of a host rootfs cannot satisfy that
// as an unprivileged runner: the guest's root is not the host's root. So the
// build runs with a disk-backed overlay, where root owns everything, and Paca
// commits the live guest rootfs as the new image.
func (e *Executor) buildLinuxImage(
	ctx context.Context, base, name, build string, def *ci.ImageDef,
	out io.Writer, run execute.Runner,
) error {
	create := []string{
		"create", base, "--name", build,
		"--boot-timeout", defaultBootTimeout,
		"--network", networkArg("linux", "bridge"),
		// The merged rootfs is larger than the 2 GiB default RAM, so put the
		// writable overlay on the scratch disk rather than in guest memory.
		"--rootfs", "disk",
	}
	if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary, create...), out); code != 0 {
		return prepareError("create image build "+name, code, lost, canceled)
	}
	defer e.remove(build)
	if err := e.runImageSteps(ctx, build, def, "linux", out, run); err != nil {
		return err
	}
	// Paca exports the live guest rootfs through the agent, imports it with the
	// archive's modes, and carries the run's config and agent marker forward.
	if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary,
		"image", "commit", build, name, "--force"), out); code != 0 {
		_ = os.RemoveAll(filepath.Join(e.home, "vms", name))
		return prepareError("commit image "+name, code, lost, canceled)
	}
	if !prepared(e.home, name) {
		return fmt.Errorf("paca executor: image-file build %q is not prepared", name)
	}
	return nil
}

// runImageSteps runs a Pacafile's build steps in a created guest, one `paca exec`
// per step. A step's own env, cwd, user and shell override the build's, which is
// the same precedence Paca's builder applies.
func (e *Executor) runImageSteps(
	ctx context.Context, build string, def *ci.ImageDef, guestOS string, out io.Writer, run execute.Runner,
) error {
	for index, step := range def.Steps {
		env := make(map[string]string, len(def.BuildEnv)+len(step.Env))
		for key, value := range def.BuildEnv {
			env[key] = value
		}
		for key, value := range step.Env {
			env[key] = value
		}
		keys := make([]string, 0, len(env))
		for key := range env {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		args := []string{"exec", build}
		if guestOS != "windows" {
			args = append(args, "--user", firstNonEmpty(step.User, def.User, "root"))
		}
		defaultWorkdir := "/"
		if guestOS == "windows" {
			defaultWorkdir = `C:\`
		}
		args = append(args, "--cwd", firstNonEmpty(step.Cwd, def.Workdir, defaultWorkdir))
		for _, key := range keys {
			args = append(args, "--env", key+"="+env[key])
		}
		args = append(args, "--")
		shell := firstNonEmpty(step.Shell, def.Shell)
		if shell == "" {
			if guestOS == "windows" {
				shell = "cmd /c"
			} else {
				shell = "/bin/sh -c"
			}
		}
		args = append(args, shellCommand(shell, step.Run)...)
		if code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, e.binary, args...), out); code != 0 {
			return prepareError(fmt.Sprintf("image-file run[%d]", index), code, lost, canceled)
		}
	}
	return nil
}

// shellCommand turns a Pacafile shell prefix and a step command into the argv a
// guest runs. The shell is a command line, like /bin/sh -euc, not a path.
func shellCommand(shell, command string) []string {
	fields := strings.Fields(shell)
	if len(fields) == 0 {
		fields = []string{"/bin/sh", "-c"}
	}
	return append(fields, command)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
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

// imageNameForPacaRef names the local image a remote reference materializes as.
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

// findImage looks for a local image by name or by the reference Paca recorded
// for it. The returned bool says whether the name came from local state; a local
// image that is not prepared is prepared, not pulled again.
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
	if facts.OS == "linux" {
		if err := e.checkLinuxAssets(); err != nil {
			return nil, err
		}
	}
	args := []string{"create", spec.Image, "--name", spec.Name,
		"--boot-timeout", defaultBootTimeout, "--network", networkArg(facts.OS, network)}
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
		args = append(args, "--share", share.Host+":"+tag+":"+share.Path)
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
		guestOS: facts.OS, execUser: execUser, imageEnv: facts.Env,
	}
	if spec.Work.Host != "" {
		if err := e.copyIn(ctx, spec.Work.Host, spec.Name+":"+workPath); err != nil {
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
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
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
	args := []string{"exec", s.name, "--cwd", work}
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
		if err := s.copyOut(ctx, s.name+":"+s.workPath, s.workHost); err != nil {
			return err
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

func (s *sandbox) StopJob() { _ = s.executor.stop(s.name) }
func (s *sandbox) Stop()    { s.executor.remove(s.name) }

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

// mergeProcessEnv adds or replaces image-level environment variables after an
// image-file build. The definition's env: is part of the environment the image
// promises, not only of the commands that built it.
func (e *Executor) mergeProcessEnv(name string, values map[string]string) error {
	if len(values) == 0 {
		return nil
	}
	path := filepath.Join(e.home, "vms", name, "config.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("paca executor: read %s: %w", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("paca executor: decode %s: %w", path, err)
	}
	process, _ := doc["process"].(map[string]any)
	if process == nil {
		process = map[string]any{}
	}
	existing := []string{}
	if raw, ok := process["env"].([]any); ok {
		for _, entry := range raw {
			if value, ok := entry.(string); ok {
				existing = append(existing, value)
			}
		}
	}
	merged := map[string]string{}
	for _, entry := range existing {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			merged[key] = value
		}
	}
	for key, value := range values {
		merged[key] = value
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+merged[key])
	}
	process["env"] = env
	doc["process"] = process
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, encoded, 0o644); err != nil {
		return fmt.Errorf("paca executor: write %s: %w", path, err)
	}
	return nil
}

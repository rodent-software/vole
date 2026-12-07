package container

// ci/container as an execute.Executor.
//
// The package below this file is a thin CLI wrapper: it turns a Config and a Spec
// into `docker run` arguments and runs them. This file is the part a caller talks
// to: it owns the per-attempt orchestration (services, the private network they
// share, and the job's container), the image build and its lease-keeping, and the
// cleanup of what a killed runner left behind. It is the OCI implementation of
// ci/execute, and the reason that interface exists is a second implementation whose
// "image" is a virtual machine disk rather than a layer stack.
//
// Keeping the orchestration here rather than in the caller is what makes a second
// backend possible at all. A job's services and network are created differently by
// a hypervisor — usually not at all — so a caller that created them itself would
// have to know which backend it was talking to.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/execute"
)

// imageBuildTimeout bounds one image-file build. A definition that needs longer is
// a definition that will not finish on a runner at all, and the bound is what keeps
// a hung build from holding a lease until the job's own timeout.
const imageBuildTimeout = 30 * time.Minute

// Backend is the container runtime as an execute.Executor. It is created once per
// runner process: the build and prune coordination below is shared by every slot.
type Backend struct {
	cfg Config
	// id and pid label what this process creates, so a restarted runner can tell its
	// own leftovers from another runner's work under the same --dir.
	id  string
	pid int
	// builds is shared by every slot, so two jobs that name the same image-file build
	// it once. A nil value (a Backend built by hand in a test) builds alone.
	builds *imageBuilds
	// images keeps a prune pass away from an image a job is resolving or starting.
	images *imageUse
}

// New returns the container backend for these settings. id must be stable for one
// cache directory and one instance, which is what lets Reconcile find this runner's
// leftovers after a restart.
func New(cfg Config, id string) *Backend {
	return &Backend{
		cfg:    cfg,
		id:     id,
		pid:    os.Getpid(),
		builds: &imageBuilds{},
		images: &imageUse{},
	}
}

// Config is the runtime settings this backend was built with. A caller that has to
// print one of them — the runner's startup line names the runtime — reads it here
// rather than keeping a second copy.
func (b *Backend) Config() Config { return b.cfg }

// Capabilities implements execute.Executor. A container always has a network and
// always enforces what it was given; whether it may offer a bridge is the operator's
// decision, taken at startup.
func (b *Backend) Capabilities() execute.Capabilities {
	return execute.Capabilities{
		Backend:  b.cfg.Runtime,
		Network:  b.cfg.Network == "bridge",
		Services: true,
		Limits:   true,
		Root:     RunsAsRoot(b.cfg),
	}
}

// Probe implements execute.Executor.
func (b *Backend) Probe(ctx context.Context) error { return Probe(ctx, b.cfg) }

// Reconcile implements execute.Executor: containers first, then the networks they
// were attached to, because a network with a member cannot be removed.
func (b *Backend) Reconcile(context.Context) error {
	b.cleanupStaleContainers()
	b.cleanupStaleNetworks()
	return nil
}

// Prune implements execute.Executor. A pass gives way to a job that is preparing or
// starting an image: the lease is the thing that must not lose, and a skipped pass
// costs nothing because the next beat tries again.
func (b *Backend) Prune(ctx context.Context, age time.Duration) (int64, error) {
	release, ok := b.images.exclusive()
	if !ok {
		return 0, nil
	}
	defer release()
	// --container-pull never means this runner may have no network to fetch an image
	// again, so every tagged image is kept. Dangling layers are still unreachable by
	// any tag or container and are safe to reclaim.
	return PruneImages(ctx, b.cfg, age, b.cfg.Pull != "never")
}

// Prepare implements execute.Executor. A registry reference is used as written; an
// image-file definition is built locally and cached under a digest tag, so a second
// job with the same definition reuses the first build.
func (b *Backend) Prepare(ctx context.Context, in execute.Image, out io.Writer, run execute.Runner) (string, func(), error) {
	// Hold the image in use until the job's container is up: a prune pass takes the
	// same guard exclusively, so a tag this job is about to run cannot disappear
	// between the two. A running container already protects its image from the
	// runtime's own prune; this closes the gap before one exists.
	release := b.images.hold()
	if in.Ref != "" {
		if err := ci.ValidImageRef(in.Ref); err != nil {
			release()
			return "", nil, fmt.Errorf("the job image: %w", err)
		}
		if _, paca, _ := ci.ParsePacaImageRef(in.Ref); paca {
			release()
			return "", nil, fmt.Errorf(
				"the job image: %q is a paca:// reference, which this container executor cannot run; use --executor paca", in.Ref)
		}
		return in.Ref, release, nil
	}
	if in.Definition == "" {
		release()
		return "", nil, fmt.Errorf("image-file %q has no pinned definition", in.File)
	}
	if in.Digest == "" {
		release()
		return "", nil, fmt.Errorf("image-file %q has no definition digest", in.File)
	}
	tag := ImageTag(in.File, in.Digest)
	// The pull policy is the operator's, not the job's: it is a setting of this
	// machine ("this runner may have no network"), which is why it is not part of
	// the image the workflow asked for.
	if b.cfg.Pull != "always" && Exists(b.cfg.Runtime, tag) {
		fmt.Fprintf(out, "image-file %s: using cached %s\n", in.File, tag)
		return tag, release, nil
	}
	if b.builds == nil {
		// A Backend built by hand (a test, or a caller that never validated) has no
		// shared state to join; building alone is the behaviour before --jobs.
		if err := b.buildImage(ctx, in, tag, out, run); err != nil {
			release()
			return "", nil, err
		}
		return tag, release, nil
	}

	build, mine := b.builds.join(tag)
	if mine {
		err := b.buildImage(ctx, in, tag, out, run)
		build.err = err
		// Leave before closing, so a job that arrives after this one has taken the
		// finished entry starts a fresh build instead of reading an answer about a
		// digest it did not ask for. Waiters already on done are unaffected.
		b.builds.leave(tag)
		close(build.done)
		if err != nil {
			release()
			return "", nil, err
		}
		return tag, release, nil
	}

	// Another slot is building it. The line goes in this job's log so a reader knows
	// why the steps have not started.
	fmt.Fprintf(out, "image-file %s: %s is being built by another job; waiting\n", in.File, tag)
	if err := waitForBuild(build, out, run); err != nil {
		release()
		return "", nil, err
	}
	if build.err != nil {
		// A failed build is this job's failure too: the same definition would fail the
		// same way, and a second attempt would only spend the time again. A lease that
		// went away belongs to the builder, though, and means only that nobody may run
		// this image on this runner's word.
		release()
		if errors.Is(build.err, execute.ErrLeaseLost) || errors.Is(build.err, execute.ErrCanceled) {
			return "", nil, build.err
		}
		return "", nil, fmt.Errorf("image-file %q: %w", in.File, build.err)
	}
	return tag, release, nil
}

// buildImage renders the pinned definition, builds it, and tags the result by its
// digest. The build goes through run so a half-hour build keeps its lease.
func (b *Backend) buildImage(ctx context.Context, in execute.Image, tag string, out io.Writer, run execute.Runner) error {
	dockerfile, err := ci.RenderImage(in.Definition)
	if err != nil {
		return fmt.Errorf("image-file %q: %w", in.File, err)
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
	case b.cfg.Pull == "always" && b.cfg.Runtime == "podman":
		args = append(args, "--pull=always")
	case b.cfg.Pull == "always":
		args = append(args, "--pull")
	}
	ctx, cancel := context.WithTimeout(ctx, imageBuildTimeout)
	defer cancel()
	code, lost, canceled := run.Run(ctx, exec.CommandContext(ctx, b.cfg.Runtime, args...), out)
	if lost {
		return execute.ErrLeaseLost
	}
	if canceled {
		return execute.ErrCanceled
	}
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("building image-file %q timed out after %s", in.File, imageBuildTimeout)
	}
	if code != 0 {
		return fmt.Errorf("building image-file %q exited %d", in.File, code)
	}
	if !Exists(b.cfg.Runtime, tag) {
		return fmt.Errorf("building image-file %q produced no image tagged %s", in.File, tag)
	}
	fmt.Fprintf(out, "\nimage-file %s: built %s\n", in.File, tag)
	return nil
}

// Start implements execute.Executor. The returned sandbox is never nil: when Start
// fails partway, it holds whatever was created before the failure so the caller can
// collect the services' output and stop them. A caller that gets an error must
// still call Stop.
func (b *Backend) Start(ctx context.Context, spec execute.Spec) (execute.Sandbox, error) {
	sb := &sandbox{cfg: b.cfg, name: spec.Name, secrets: spec.SecretsFile}
	if spec.Work.Host != "" {
		sb.work, sb.workPath = spec.Work.Host, spec.Work.Path
	}
	if err := validateSpec(spec); err != nil {
		return sb, err
	}
	// The caller resolves the job's `network:` against this executor's own offering,
	// so what arrives here is what the job gets; only a job that declared services
	// gets something else, because they need a network of their own.
	cfg := b.cfg
	cfg.Network = spec.Network
	if spec.Memory != "" {
		cfg.Memory = spec.Memory
	}
	if spec.CPUs != "" {
		cfg.CPUs = spec.CPUs
	}
	// The attempt's labels carry this process's identity, not the caller's: they are
	// what Reconcile matches on, and a caller that forgot the pid would make a live
	// sibling's containers look abandoned.
	labels := make(map[string]string, len(spec.Labels)+3)
	for k, v := range spec.Labels {
		labels[k] = v
	}
	labels["vole.runner"] = "1"
	labels["vole.runner.id"] = b.id
	labels["vole.runner.pid"] = strconv.Itoa(b.pid)
	// Services need a network of their own so their declared names resolve inside
	// the attempt and nowhere else. The job joins that network instead of the runtime
	// default, which is what the per-attempt name is for.
	if len(spec.Services) > 0 {
		net, err := CreateNetwork(ctx, cfg, spec.Name+"-net", labels)
		if err != nil {
			return sb, err
		}
		sb.network = net
		cfg.Network = net.Name()
		for _, svc := range spec.Services {
			c, err := StartService(cfg, ServiceSpec{
				Name:   spec.Name + "-svc-" + svc.ID,
				Alias:  svc.ID,
				Image:  svc.Image,
				Env:    svc.Env,
				Labels: labels,
			})
			if err != nil {
				return sb, err
			}
			sb.services = append(sb.services, c)
			sb.serviceIDs = append(sb.serviceIDs, svc.ID)
		}
		// A service that exited before the steps begin is a failed job, not a
		// connection error in the first step that talks to it.
		for i, c := range sb.services {
			running, err := c.Running(ctx)
			if err != nil {
				return sb, fmt.Errorf("service %s: %w", spec.Services[i].ID, err)
			}
			if !running {
				return sb, fmt.Errorf("service %s exited before the steps started", spec.Services[i].ID)
			}
		}
	}
	mounts := make([]Mount, 0, len(spec.Shares))
	for _, m := range spec.Shares {
		mounts = append(mounts, Mount{Host: m.Host, Path: m.Path})
	}
	job, err := Start(cfg, Spec{
		Image:       spec.Image,
		Name:        spec.Name,
		Work:        spec.Work.Host,
		Labels:      labels,
		Mounts:      mounts,
		Env:         spec.Env,
		SecretsFile: spec.SecretsFile,
	})
	if err != nil {
		return sb, err
	}
	sb.job = job
	return sb, nil
}

// validateSpec refuses a spec whose paths cannot be passed as `--volume` arguments.
// The separator is a colon, so a path containing one would be read as an extra
// field; a NUL or a newline would end or split the argument the runtime sees. The
// caller builds these paths itself, so this is the check that keeps that assumption
// true rather than the check that discovers it.
func validateSpec(spec execute.Spec) error {
	if spec.Network != ci.NetworkNone && spec.Network != ci.NetworkBridge {
		return fmt.Errorf("network %q is not a network mode", spec.Network)
	}
	paths := []string{spec.Work.Host, spec.Work.Path}
	for _, m := range spec.Shares {
		paths = append(paths, m.Host, m.Path)
	}
	if spec.SecretsFile != "" {
		if !strings.HasPrefix(spec.SecretsFile, "/") {
			return fmt.Errorf("the secrets file %q is not a path in the environment", spec.SecretsFile)
		}
		paths = append(paths, spec.SecretsFile)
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

// sandbox is one job's container, the services started beside it, and the network
// they share.
type sandbox struct {
	cfg Config
	// name is the attempt's environment name, used for derived names and messages.
	name string
	// work is the job tree on the host and workPath is where the job sees it. The
	// host path is also the client's working directory, which lets a test runtime
	// execute a step in the same place without pretending to be a container.
	work     string
	workPath string
	secrets  string
	job      *Container
	services []*Container
	// serviceIDs are the workflow's names for the services, parallel to services.
	serviceIDs []string
	network    *Network
}

// Exec implements execute.Sandbox.
func (s *sandbox) Exec(ctx context.Context, script string) *exec.Cmd {
	script = execute.StepScript(script, s.secrets)
	work := s.workPath
	if work == "" {
		work = "/workspace"
	}
	cmd := exec.CommandContext(ctx, s.cfg.Runtime, "exec",
		"-w", work, s.name, "/bin/sh", "-c", script)
	cmd.Dir = s.work
	return cmd
}

// CopyOut implements execute.Sandbox. A bind mount already shares the tree.
func (s *sandbox) CopyOut(context.Context) error { return nil }

// Stop implements execute.Sandbox.
func (s *sandbox) Stop() { s.StopJob(); s.StopServices(); s.removeNetwork() }

// StopJob implements execute.Sandbox.
func (s *sandbox) StopJob() {
	if s.job != nil {
		s.job.Stop()
		s.job = nil
	}
}

// StopServices ends the services and leaves the network for Stop.
func (s *sandbox) StopServices() {
	for _, svc := range s.services {
		svc.Stop()
	}
	s.services, s.serviceIDs = nil, nil
}

func (s *sandbox) removeNetwork() {
	if s.network != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = s.network.Remove(ctx)
		cancel()
		s.network = nil
	}
}

// ServiceLogs implements execute.Sandbox. A service whose runtime will not answer is
// skipped: this runs on a path that is already failing.
func (s *sandbox) ServiceLogs(ctx context.Context, max int64) []execute.ServiceLog {
	if max <= 0 {
		max = execute.MaxServiceLogBytes
	}
	out := make([]execute.ServiceLog, 0, len(s.services))
	for i, svc := range s.services {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		data, err := svc.Logs(ctx, max)
		cancel()
		if err != nil || len(data) == 0 {
			continue
		}
		out = append(out, execute.ServiceLog{ID: s.serviceIDs[i], Data: data})
	}
	return out
}

// cleanupStaleContainers removes containers from an earlier process that used this
// runner's cache. Normally the executor removes its own container, but a killed
// runner leaves the keepalive process behind.
func (b *Backend) cleanupStaleContainers() {
	out, err := exec.Command(b.cfg.Runtime, "ps", "-a",
		"--filter", "label=vole.runner.id="+b.id,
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
	_ = exec.Command(b.cfg.Runtime, args...).Run()
}

// cleanupStaleNetworks removes networks a killed runner left behind. It runs after
// cleanupStaleContainers, because a network with a member cannot be removed.
func (b *Backend) cleanupStaleNetworks() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	names, err := ListNetworks(ctx, b.cfg, "vole.runner.id="+b.id)
	if err != nil {
		return // the first job will report a runtime problem with more context
	}
	for _, name := range names {
		labels, err := NetworkLabels(ctx, b.cfg, name)
		if err != nil {
			continue
		}
		pid, _ := strconv.Atoi(labels["vole.runner.pid"])
		if pid > 0 && processAlive(pid) {
			continue // another runner using the same cache is still working
		}
		_ = RemoveNetwork(ctx, b.cfg, name)
	}
}

// One build per digest, per process.
//
// With --jobs, two slots can lease jobs that name the same image-file: same bytes,
// same tag, twice the CPU and twice the disk, and two processes racing to tag the
// result. The first slot builds; the others wait on the same answer.
//
// Waiting is not free. A build can run for half an hour, and a runner that stops
// hearing from the queue loses the run it is holding, so a waiter keeps its lease
// alive exactly as a build of its own would have, and stops when the lease or the
// run goes away.
//
// Two runners sharing a --dir can still both build the digest. That is waste, not
// damage: the definition is pinned by digest, so both builds produce the same image
// under the same tag. Serialising that too would need a lock file per digest beside
// the caches, which is more machinery than the case is worth.

// imageBuild is one in-flight build of a digest. done closes when the attempt has an
// answer, success or failure; err is that answer.
type imageBuild struct {
	done chan struct{}
	err  error
}

// imageBuilds is the set of builds this process has in flight, shared by its slots.
type imageBuilds struct {
	mu      sync.Mutex
	running map[string]*imageBuild
}

// join makes this caller the builder of tag, or hands it the build already running.
func (b *imageBuilds) join(tag string) (build *imageBuild, mine bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if cur, ok := b.running[tag]; ok {
		return cur, false
	}
	if b.running == nil {
		b.running = make(map[string]*imageBuild)
	}
	build = &imageBuild{done: make(chan struct{})}
	b.running[tag] = build
	return build, true
}

// leave forgets a finished build, so the next job that wants the digest asks the
// runtime again — which is also how an image somebody deleted gets rebuilt.
func (b *imageBuilds) leave(tag string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.running, tag)
}

// waitForBuild waits for another slot's build, keeping this job's lease alive for as
// long as a build of its own would have. Beat blocks for one lease interval, so the
// published result is noticed within one beat of the builder finishing.
func waitForBuild(build *imageBuild, out io.Writer, run execute.Runner) error {
	for {
		select {
		case <-build.done:
			return nil
		default:
		}
		held, canceled := run.Beat(out)
		if canceled {
			return execute.ErrCanceled
		}
		if !held {
			return execute.ErrLeaseLost
		}
	}
}

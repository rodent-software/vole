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
//
// The container itself lives in ci/container, which `vole workflow run` shares, so
// a local run and a pushed run cannot disagree about how a step executes.

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/container"
)

// runnerBox is the validated container settings plus the identity this runner
// process uses to find containers a killed predecessor left behind, and the builds
// it has in flight.
type runnerBox struct {
	container.Config
	id  string
	pid int
	// builds is shared by every slot in the process, so two jobs that name the same
	// image-file build it once. Nil means the caller never validated these options,
	// which only a test does.
	builds *imageBuilds
	// images keeps a prune pass away from an image a job is resolving or starting.
	// It is shared with the trimmer, which lives in Run, for the length of the
	// process.
	images *imageUse
}

// containerOptions validates the runner's container settings and fills in the
// defaults. It runs before the runner connects, so a missing runtime or an invalid
// option is a startup error rather than a job that fails mysteriously after it has
// been leased.
func containerOptions(opts Options, cache string) (runnerBox, error) {
	cfg, err := container.Validate(container.Config{
		Runtime: strings.TrimSpace(opts.ContainerRuntime),
		Network: strings.TrimSpace(opts.ContainerNetwork),
		Pull:    strings.TrimSpace(opts.ContainerPull),
		User:    strings.TrimSpace(opts.ContainerUser),
		Userns:  strings.TrimSpace(opts.ContainerUserns),
		Memory:  strings.TrimSpace(opts.ContainerMemory),
		CPUs:    strings.TrimSpace(opts.ContainerCPUs),
		PIDs:    opts.ContainerPIDs,
		Tmpfs:   strings.TrimSpace(opts.ContainerTmpfs),
	})
	if err != nil {
		return runnerBox{}, err
	}
	// One stable id per cache directory: the cache belongs to a runner, and the id
	// lets a restarted runner find containers a killed predecessor left behind.
	sum := sha256.Sum256([]byte(cache + "\x00" + opts.Remote))
	return runnerBox{
		Config: cfg,
		id:     fmt.Sprintf("%x", sum[:6]),
		pid:    os.Getpid(),
		builds: &imageBuilds{},
		images: &imageUse{},
	}, nil
}

// networkFor is the container settings for one job. A job that names a network gets
// exactly that: `network: none` withholds the network even on a runner that could
// give one, and `network: bridge` is refused here on a runner that cannot, because
// running it without the network it asked for would fail later and less clearly than
// saying so at the start. A job that names nothing gets the runner's own default,
// which is what every workflow meant before the field existed.
func (b runnerBox) networkFor(job *runnerJob) (container.Config, error) {
	cfg := b.Config
	// A service is reached over the job's network. A job that declares one without
	// asking for bridge would otherwise get a network its workflow never requested,
	// or wait forever on a runner whose default is none, so it is refused here as
	// well as at push time.
	if len(job.Services) > 0 && job.Network != ci.NetworkBridge {
		return cfg, fmt.Errorf("job %s declares services but not network: bridge", job.ID)
	}
	if job.Network == "" {
		return cfg, nil
	}
	if err := ci.ValidNetwork(job.Network); err != nil {
		return cfg, fmt.Errorf("job %s: %w", job.ID, err)
	}
	if job.Network == ci.NetworkBridge && cfg.Network != ci.NetworkBridge {
		return cfg, fmt.Errorf("job %s asks for network: bridge but this runner was started with "+
			"--container-network %s, so it cannot provide one", job.ID, cfg.Network)
	}
	cfg.Network = job.Network
	return cfg, nil
}

// labels are how a container says which runner and run it belongs to.
func (b runnerBox) labels(job *runnerJob) map[string]string {
	return map[string]string{
		"vole.runner":     "1",
		"vole.runner.id":  b.id,
		"vole.runner.pid": strconv.Itoa(b.pid),
		"vole.run":        job.ID,
	}
}

func containerName(box runnerBox, job *runnerJob) string {
	return fmt.Sprintf("vole-%s-%s-%d", box.id, strings.ToLower(job.ID), job.Attempt)
}

// cleanupStaleContainers removes containers from an earlier process that used this
// runner's cache. Normally the executor removes its own container, but a killed
// runner leaves the keepalive process behind.
func cleanupStaleContainers(cfg runnerBox) {
	out, err := exec.Command(cfg.Runtime, "ps", "-a",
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
	_ = exec.Command(cfg.Runtime, args...).Run()
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// jobSandbox is the job container, the services started beside it, and the network
// they share. Stop is idempotent: the failure paths stop early so the service logs
// can go into the attempt, and the deferred call still runs.
type jobSandbox struct {
	job        *container.Container
	services   []*container.Container
	serviceIDs []string
	network    *container.Network
}

func (s *jobSandbox) Stop() { s.StopWithLogs(nil) }

// StopJob stops the job container and leaves the services and network for the
// caller's final Stop. The job is stopped before artifacts and a site are read so a
// background step cannot change the tree while it is being published; a service
// does not touch that tree, and keeping it up means a publish failure can still
// attach its output.
func (s *jobSandbox) StopJob() {
	if s.job != nil {
		s.job.Stop()
		s.job = nil
	}
}

// StopWithLogs stops the job, then the services, then removes the network. When w
// is not nil, each service's last output is written under its own heading first:
// a job that failed after a database refused to start should not make the reader
// find the database's log in a second place.
func (s *jobSandbox) StopWithLogs(w io.Writer) {
	s.StopJob()
	if w != nil {
		for i, svc := range s.services {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			data, err := svc.Logs(ctx, container.MaxServiceLogBytes)
			cancel()
			if err != nil || len(data) == 0 {
				continue
			}
			fmt.Fprintf(w, "\n=== service %s ===\n", s.serviceIDs[i])
			_, _ = w.Write(data)
			if data[len(data)-1] != '\n' {
				fmt.Fprintln(w)
			}
		}
	}
	for _, svc := range s.services {
		svc.Stop()
	}
	s.services, s.serviceIDs = nil, nil
	if s.network != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = s.network.Remove(ctx)
		cancel()
		s.network = nil
	}
}

// serviceNetworkName is the per-attempt network the job and its services join.
// The attempt is part of the name because two attempts of the same run must not
// share a network.
func serviceNetworkName(box runnerBox, job *runnerJob) string {
	return fmt.Sprintf("vole-%s-%s-%d-net", box.id, strings.ToLower(job.ID), job.Attempt)
}

func serviceContainerName(box runnerBox, job *runnerJob, id string) string {
	return fmt.Sprintf("vole-%s-%s-%d-svc-%s", box.id, strings.ToLower(job.ID), job.Attempt, id)
}

// cleanupStaleNetworks removes networks a killed runner left behind. It runs after
// cleanupStaleContainers, because a network with a member cannot be removed.
func cleanupStaleNetworks(cfg runnerBox) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	names, err := container.ListNetworks(ctx, cfg.Config, "vole.runner.id="+cfg.id)
	if err != nil {
		return // the first job will report a runtime problem with more context
	}
	for _, name := range names {
		labels, err := container.NetworkLabels(ctx, cfg.Config, name)
		if err != nil {
			continue
		}
		pid, _ := strconv.Atoi(labels["vole.runner.pid"])
		if pid > 0 && processAlive(pid) {
			continue // another runner using the same cache is still working
		}
		_ = container.RemoveNetwork(ctx, cfg.Config, name)
	}
}

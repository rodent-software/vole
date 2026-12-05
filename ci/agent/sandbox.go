package agent

// Execution for one job, as the runner sees it.
//
// The runner process stays on the host: it holds the SSH key, the trusted Git
// cache, the job cache, and the result channel. What runs the steps is an
// execute.Executor, and this file is the part of the runner that decides whether a
// job may be handed to it. Everything an executor does — the container, the guest,
// the network, the services — lives behind that interface, so adding a backend does
// not change the lease, the log, the cache, or the record.
//
// A runner's own offering is what decides the answer here: a job that asks for a
// network or for services only goes to a machine whose executor can give one.

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/container"
	"rodent.software/vole/ci/execute"
	"rodent.software/vole/ci/execute/paca"
)

// runnerBox is the executor this runner leases for, the settings it was started
// with, and the identity this process uses to find the work a killed predecessor
// left behind.
type runnerBox struct {
	exec execute.Executor
	caps execute.Capabilities
	// cfg is the container settings as given: the runner's own flags, kept for the
	// messages that name them. What executes a job is exec.
	cfg container.Config
	// id is one stable id per cache directory, derived from the cache and the
	// instance, so a restarted runner recognises its own leftovers.
	id string
}

// newRunnerBox builds the executor for these options.
//
// This function is the one place a second backend is added. A hypervisor is another
// execute.Executor; the flags that describe it, the capability check below, and
// nothing else in the runner has to change for it.
func newRunnerBox(opts Options, cache string) (runnerBox, error) {
	// One stable id per cache directory: the cache belongs to a runner, and the id
	// lets a restarted runner find what a killed predecessor left behind.
	sum := sha256.Sum256([]byte(cache + "\x00" + opts.Remote))
	id := fmt.Sprintf("%x", sum[:6])
	switch strings.TrimSpace(opts.Executor) {
	case "", "container":
	case "paca":
		exec, err := paca.New("")
		if err != nil {
			return runnerBox{}, err
		}
		return runnerBox{
			exec: exec, caps: exec.Capabilities(),
			cfg: container.Config{
				Network: "none",
				Memory:  strings.TrimSpace(opts.ContainerMemory),
				CPUs:    strings.TrimSpace(opts.ContainerCPUs),
			}, id: id,
		}, nil
	default:
		return runnerBox{}, fmt.Errorf("--executor %q is not supported; use container or paca",
			opts.Executor)
	}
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
	b := container.New(cfg, id)
	return runnerBox{exec: b, caps: b.Capabilities(), cfg: cfg, id: id}, nil
}

// networkFor is the network policy for one job. A job that names a network gets
// exactly that: `network: none` withholds the network even on a runner that could
// give one, and `network: bridge` is refused here on a runner that cannot, because
// running it without the network it asked for would fail later and less clearly than
// saying so at the start. A job that names nothing gets the runner's own default,
// which is what every workflow meant before the field existed.
func (b runnerBox) networkFor(job *runnerJob) (string, error) {
	if len(job.Services) > 0 && job.Network != ci.NetworkBridge {
		return "", fmt.Errorf("job %s declares services but not network: bridge", job.ID)
	}
	if len(job.Services) > 0 && !b.caps.Services {
		return "", fmt.Errorf("job %s declares services, which %s cannot start beside a job",
			job.ID, b.caps.Backend)
	}
	if job.Network == "" {
		return b.cfg.Network, nil
	}
	if err := ci.ValidNetwork(job.Network); err != nil {
		return "", fmt.Errorf("job %s: %w", job.ID, err)
	}
	if job.Network == ci.NetworkBridge && !b.caps.Network {
		return "", fmt.Errorf("job %s asks for network: bridge but this runner cannot provide one "+
			"with %s", job.ID, b.caps.Backend)
	}
	return job.Network, nil
}

// labels say which run something belongs to. The executor adds its own machine and
// process identity, because those are what it reconciles on and a caller cannot know
// them; a backend with no such notion may ignore the set entirely.
func (b runnerBox) labels(job *runnerJob) map[string]string {
	return map[string]string{"vole.run": job.ID}
}

func containerName(box runnerBox, job *runnerJob) string {
	return fmt.Sprintf("vole-%s-%s-%d", box.id, strings.ToLower(job.ID), job.Attempt)
}

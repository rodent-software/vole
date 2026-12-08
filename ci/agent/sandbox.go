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
	"rodent.software/vole/ci/execute"
	"rodent.software/vole/ci/execute/paca"
)

// runnerBox is the executor this runner leases for, the settings it was started
// with, and the identity this process uses to find the work a killed predecessor
// left behind.
type boxConfig struct {
	// Network is this machine's default for a job that does not name one.
	Network string
	// Memory and CPUs are the VM limits passed to every job. Empty leaves Paca's
	// own image defaults.
	Memory string
	CPUs   string
}

type runnerBox struct {
	exec execute.Executor
	caps execute.Capabilities
	// guests is the platform/architecture set this runner advertises: the executor's
	// own answer unless --guest overrode it.
	guests []ci.Guest
	// cfg is the runner's own offering: the default network and the VM limits.
	cfg boxConfig
	// id is one stable id per cache directory, derived from the cache and the
	// instance, so a restarted runner recognises its own leftovers.
	id string
}

// newRunnerBox builds the executor for these options. Paca is the only backend:
// a job runs in a Linux microVM or a macOS guest, never in a host container.
func newRunnerBox(opts Options, cache string) (runnerBox, error) {
	// One stable id per cache directory: the cache belongs to a runner, and the id
	// lets a restarted runner find what a killed predecessor left behind.
	sum := sha256.Sum256([]byte(cache + "\x00" + opts.Remote))
	id := fmt.Sprintf("%x", sum[:6])
	if executor := strings.TrimSpace(opts.Executor); executor != "" && executor != "paca" {
		return runnerBox{}, fmt.Errorf("--executor %q is not supported; Vole runs every job on Paca", executor)
	}
	switch network := strings.TrimSpace(opts.Network); network {
	case "", ci.NetworkNone, ci.NetworkBridge:
	default:
		return runnerBox{}, fmt.Errorf("--network %q is not supported; use none or bridge", network)
	}
	exec, err := paca.New("")
	if err != nil {
		return runnerBox{}, err
	}
	caps := exec.Capabilities()
	guests, err := ci.ParseGuests(caps.Guests)
	if err != nil {
		return runnerBox{}, fmt.Errorf("the executor advertises an invalid guest: %w", err)
	}
	// An operator override replaces what the executor woke up able to do. It is a
	// deliberate restriction, or an expansion the operator knows this machine can
	// honour; the image's own guest is still checked before a VM starts, so a wrong
	// expansion fails the job rather than silently running the wrong guest.
	if len(opts.Guests) > 0 {
		guests, err = ci.ParseGuests(opts.Guests)
		if err != nil {
			return runnerBox{}, fmt.Errorf("--guest %w", err)
		}
	}
	return runnerBox{
		exec: exec, caps: caps, guests: guests,
		cfg: boxConfig{
			Network: strings.TrimSpace(opts.Network),
			Memory:  strings.TrimSpace(opts.Memory),
			CPUs:    strings.TrimSpace(opts.CPUs),
		},
		id: id,
	}, nil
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

// guestFor is the platform contract for one job. The scheduler should only hand
// this runner a pair it advertises, but the runner is the party that acts on the
// lease: a pair it cannot boot is refused with a sentence at the start of the
// attempt rather than a VM that fails to boot halfway through. A job with no pair
// predates the field and is left to the image and the executor.
func (b runnerBox) guestFor(job *runnerJob) (ci.Guest, error) {
	if job.Platform == "" && job.Architecture == "" {
		return ci.Guest{}, nil
	}
	if err := ci.ValidPlatform(job.Platform); err != nil {
		return ci.Guest{}, fmt.Errorf("job %s: platform: %w", job.ID, err)
	}
	if err := ci.ValidArchitecture(job.Architecture); err != nil {
		return ci.Guest{}, fmt.Errorf("job %s: architecture: %w", job.ID, err)
	}
	want := ci.Guest{Platform: job.Platform, Arch: job.Architecture}
	for _, guest := range b.guests {
		if guest == want {
			return want, nil
		}
	}
	offered := ci.GuestStrings(b.guests)
	if len(offered) == 0 {
		offered = []string{"none"}
	}
	return ci.Guest{}, fmt.Errorf("job %s asks for %s, but this runner offers %s",
		job.ID, want, strings.Join(offered, ", "))
}

// labels say which run something belongs to. The executor adds its own machine and
// process identity, because those are what it reconciles on and a caller cannot know
// them; a backend with no such notion may ignore the set entirely.
func (b runnerBox) labels(job *runnerJob) map[string]string {
	return map[string]string{"vole.run": job.ID}
}

func jobName(box runnerBox, job *runnerJob) string {
	return fmt.Sprintf("vole-%s-%s-%d", box.id, strings.ToLower(job.ID), job.Attempt)
}

// Package execute is the boundary between the runner and the thing that runs a
// job's steps.
//
// Everything around a job — the lease, the saved checkout, the job cache, the log
// stream, the artifact publish, the record — belongs to ci/agent and is the same
// whatever the steps run in. This package is the part that is not: taking a pinned
// image, creating an environment for one job, running a shell step in it while the
// lease stays alive, and removing it afterwards.
//
// An Executor is one way to do that. ci/container is the OCI implementation: one
// container per job, started by docker, podman, or nerdctl. A second implementation
// is the reason this package exists — a job whose steps run in a virtual machine
// (Paca for macOS, or a Linux microVM), where the "image" is a VM disk rather than
// a layer stack and there is no container runtime on the host at all. That backend
// implements the same interface, so the lease, the log, the cache, the secrets, and
// the record do not learn that anything changed.
//
// The interface is deliberately smaller than ci/container's API. It has to be,
// because the two kinds of backend agree about far less than they disagree about:
// there is no `--userns`, no `--pids-limit`, no `--tmpfs`, and no `--cap-drop` for
// a virtual machine, and a VM can be reached only through a guest channel rather
// than a runtime's exec. So the contract here is stated in terms of what a job
// needs, and a backend that cannot honour part of it says so through Capabilities
// instead of quietly dropping the flag. The caller checks that before the job
// starts, which is the difference between a workflow that fails with a sentence and
// one that fails halfway through a build.
//
// Two rules keep a second backend honest:
//
//   - Nothing outside an environment is reachable from inside it. A step can see
//     its job tree, its cache, and its event directory, and nothing else of the
//     runner's: not the SSH key, not the saved checkout, not another job.
//   - The caller owns the clock and the lease. Anything long — pulling a 60 GB VM
//     image, building a definition, booting a guest — goes through Runner so it
//     keeps its lease alive and stops when the run is cancelled.
package execute

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strings"
	"time"
)

// Executor is one implementation of job execution.
//
// An Executor is safe for concurrent use: a runner with --jobs 4 leases four jobs
// at once and calls Start on all of them.
type Executor interface {
	// Capabilities describes what this executor can honour and what it is called.
	// It is fixed for the life of the process and is read before a job is accepted.
	Capabilities() Capabilities

	// Probe proves the executor can start a job on this host, and is run before the
	// runner connects. Being installed is not being able to execute: a runtime whose
	// daemon is down, a hypervisor without the entitlement, and an unenlightened
	// `/dev/kvm` all pass a lookup and none of them can start a job. A machine that
	// cannot execute is a startup failure, not a job that fails later and blames the
	// commit.
	Probe(ctx context.Context) error

	// Prepare makes the job's image available and returns the reference Start takes.
	//
	// in.Ref is a registry reference, used as written. Otherwise in carries a pinned
	// definition: the executor builds, pulls, or provisions that exact content and
	// returns a handle that names it, so two jobs with the same definition share one
	// preparation. The work can take an hour, so it goes through run and writes its
	// progress to out.
	//
	// The release function marks the image no longer in flight and must be called
	// once Start has the environment up. It is non-nil only on success: a failed
	// Prepare has already released the image and returns a nil release.
	Prepare(ctx context.Context, in Image, out io.Writer, run Runner) (ref string, release func(), err error)

	// Start creates the environment for one job and returns the handle the steps run
	// in. spec has already been validated against Capabilities by the caller.
	Start(ctx context.Context, spec Spec) (Sandbox, error)

	// Reconcile removes work an earlier process left behind: a container or a guest
	// whose runner was killed before it could clean up. It runs at startup, before
	// the first lease, and must not fail because there is nothing to remove.
	Reconcile(ctx context.Context) error

	// Prune bounds the executor's own storage, which is the one thing a runner cannot
	// measure or quota itself because the backend owns it. age of zero keeps
	// everything. A pass must give way to a job that is preparing or starting an
	// image, and a backend that cannot prune reports it once rather than failing.
	Prune(ctx context.Context, age time.Duration) (reclaimed int64, err error)
}

// Capabilities is what an executor can honour, and what it is.
//
// These are promises, not hints: the caller refuses a job whose workflow asks for
// something the executor reports false, before anything is started. A backend that
// silently degraded a job would produce a green run that did not test what the
// workflow said it tested, which is worse than a job that waits for the right
// machine.
type Capabilities struct {
	// Backend names the implementation, for the run record and the log header:
	// "podman" or "docker" for a container runtime, "paca" for a macOS guest.
	Backend string
	// Network reports whether a job that asks for network: bridge can be served. A
	// job that asks for none is always servable.
	Network bool
	// Services reports whether service environments can be started beside a job and
	// reached by their declared names.
	Services bool
	// Limits reports whether Memory and CPU are enforced per job. When false the
	// caller must not present them as a bound.
	Limits bool
	// Root reports that steps run as a privileged user in their environment (uid 0,
	// or Administrator in a Windows guest), so the environment's own files are
	// writable by the job. It is a warning at startup, not a refusal.
	Root bool
}

// Image is what a job asked to run in, before the executor has made it available.
//
// Exactly one of Ref and Definition is set: a workflow names a registry image or a
// pinned .vole/images definition, and the workflow validator refuses both or
// neither. How the rest is interpreted belongs to the backend — Definition is a
// build recipe for a container and the identity of a guest image for a VM — but the
// pinning rule is the same: the digest, not the name, is what runs.
type Image struct {
	// Ref is a registry reference, used exactly as written.
	Ref string
	// File is the .vole/images name the definition came from, used to name what is
	// built. Empty when Ref is set.
	File string
	// Definition is the pinned definition text. Empty when Ref is set.
	Definition string
	// Digest is the definition's pinned digest. It is the identity of the image, so a
	// changed definition is a different image and an unchanged one is reused.
	Digest string
}

// Runner runs one host-side command while keeping the job's lease alive.
//
// It exists so that a backend can perform an operation that outlives a lease
// interval without owning the lease. The agent's implementation heartbeats, watches
// the runner's free space, and turns a cancellation request into a killed process;
// a backend that ran the command itself would go quiet and be requeued mid-build.
//
// Run returns the command's exit code and reports a lease that went away (lost) or
// a run a maintainer cancelled (canceled). Both mean the backend must stop and must
// not start an environment: the queue no longer considers this job the runner's.
type Runner interface {
	Run(ctx context.Context, cmd *exec.Cmd, out io.Writer) (code int, lost, canceled bool)
	// Beat confirms the lease is still held, for a backend that has to wait for work
	// it did not start: another slot is already pulling or building the same image,
	// and a waiter that went quiet would be requeued and then go on to run a job the
	// queue no longer considers its own. It blocks for one beat and reports held=false
	// when the lease is gone; canceled reports a maintainer's stop, and out is where
	// the reason goes.
	Beat(out io.Writer) (held, canceled bool)
}

// A backend reports these two through its error, wrapping the cause of the stop, so
// the caller can tell "the machine could not do this" from "this job is no longer
// yours" without knowing which backend ran it.
var (
	// ErrLeaseLost means the queue gave the job to another runner. Nothing is
	// reported: that runner states the result now.
	ErrLeaseLost = errors.New("the lease was lost")
	// ErrCanceled means a maintainer asked the run to stop. What did happen is still
	// reported, because a partial attempt is what a reader wants first.
	ErrCanceled = errors.New("the run was canceled")
)

// Direct runs a command with no lease to keep, which is what a local
// `vole workflow run` and a test need. It is the same behaviour a backend would
// have if it ran the command itself: no heartbeat, no disk check, and a context
// that kills the process.
type Direct struct{}

// Run implements Runner.
func (Direct) Run(ctx context.Context, cmd *exec.Cmd, out io.Writer) (int, bool, bool) {
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	if err == nil {
		return 0, false, false
	}
	var code *exec.ExitError
	if errors.As(err, &code) {
		return code.ExitCode(), false, false
	}
	fmt.Fprintf(out, "\n%v\n", err)
	return 1, false, false
}

// Beat implements Runner: a local run holds no lease, so it never loses one.
func (Direct) Beat(io.Writer) (bool, bool) { return true, false }

// Nothing is a sandbox that was never started. The caller holds one before Start so
// its failure paths can stop "the sandbox" without a nil check on every branch.
func Nothing() Sandbox { return nothing{} }

type nothing struct{}

func (nothing) Exec(context.Context, string) *exec.Cmd          { return nil }
func (nothing) CopyOut(context.Context) error                   { return nil }
func (nothing) StopJob()                                        {}
func (nothing) Stop()                                           {}
func (nothing) ServiceLogs(context.Context, int64) []ServiceLog { return nil }

// Spec is one job's environment, in the terms a workflow uses rather than the terms
// a runtime uses.
type Spec struct {
	// Name identifies this attempt's environment when a backend has to name things:
	// containers, guests, and the network they share are all derived from it. It is
	// unique to the attempt, so two attempts of the same run never meet.
	Name string
	// Image is what Prepare returned.
	Image string
	// Work is the job tree: a fresh checkout that the steps may write. The backend
	// makes Work.Host visible at Work.Path and starts each step there.
	Work Share
	// Shares are extra directories the job may write: the cache, and the directory
	// holding the pinned event and the secrets file. They are owned by the runner's
	// user, so a job can fill one; bounding them is the caller's job.
	Shares []Share
	// Env is the job's environment on top of the fixed set the runner sets. Names
	// here cannot collide with the reserves: the workflow validator refuses those.
	Env map[string]string
	// SecretsFile, when set, is the path of a file *inside* the environment holding
	// `export NAME='value'` lines, which every step sources before its own script. A
	// secret then reaches the step's shell and never its argv, which matters because
	// a runtime's or a hypervisor's argument list is visible to every process on the
	// host. The caller writes the file; the caller owns what is in it.
	SecretsFile string
	// Network is the network mode this job gets, already resolved against the
	// executor's own default: ci.NetworkNone or ci.NetworkBridge. Services are reached
	// over a private network created for the attempt, so requesting them requires
	// NetworkBridge.
	Network string
	// Memory and CPUs are per-job resource limits. They are honoured only when
	// Capabilities reports Limits.
	Memory string
	CPUs   string
	// Services are environments started beside the job, reachable by their declared
	// names, and stopped with it. Empty when the workflow declared none.
	Services []Service
	// Labels are how the backend's own tooling finds what this attempt created,
	// including after a killed runner. A backend that has no labels may ignore them.
	Labels map[string]string
}

// Share is one directory the runner makes visible inside the environment. A
// container bind-mounts it; a virtual machine shares it (virtiofs) or, where a
// backend cannot share, copies it in and back out. The guarantee the interface
// makes is only this: the host directory is readable and writable by the job at
// Path for the length of the job.
type Share struct {
	Host string
	Path string
}

// Service is one server started beside a job: a database, a queue, or another
// process the steps reach by name. It gets no job tree, no cache, and no secrets,
// and it runs the image's own command rather than a keepalive shell.
type Service struct {
	// ID is the name the workflow declared, and the name the job's steps resolve.
	ID    string
	Image string
	Env   map[string]string
}

// ServiceLog is one service's last output, read before the service is removed so a
// job that failed after a database refused to start says why in one place.
type ServiceLog struct {
	ID   string
	Data []byte
}

// MaxServiceLogBytes bounds one service's output in an attempt log. A database that
// fails to start says why at the end; the tail is what the reader needs, and the cap
// keeps three services from crowding out the steps.
const MaxServiceLogBytes = 256 << 10

// Sandbox is one job's running environment: the job itself, the services started
// beside it, and the network they share. Stop and StopJob are idempotent, because
// the failure paths stop early so the service logs can go into the attempt and the
// deferred call still runs.
type Sandbox interface {
	// Exec prepares one step. Each step is a separate exec, which is what gives it
	// its own log, timeout, and exit status while keeping the filesystem and any
	// background process shared with the steps around it.
	//
	// The returned command runs on the host — a runtime's exec, or a client talking
	// to a guest — and the caller starts it through Runner, which is what keeps the
	// lease alive and kills the process group on a timeout. Its output is the step's
	// log.
	Exec(ctx context.Context, script string) *exec.Cmd
	// CopyOut copies the job tree back from the environment to the host before
	// artifacts and a site are read. A bind-mounted backend has nothing to do; a
	// guest that copied the tree in must return it, or the job's output is missing.
	CopyOut(ctx context.Context) error
	// StopJob ends the job and leaves the services and the network for Stop. It is
	// called before artifacts and a site are read, so a background step cannot change
	// the tree while it is being published.
	StopJob()
	// Stop ends everything: the job, the services, and the network. Logs are not read
	// here, so an ordinary successful finish does not spend time collecting them.
	Stop()
	// ServiceLogs reads each service's last output, keeping the last max bytes of
	// each. It is called on a path that is already failing, so it returns what it
	// could read and skips a service whose runtime would not answer.
	ServiceLogs(ctx context.Context, max int64) []ServiceLog
}

// StepScript is the shell text one step runs: the secrets file is sourced first, so
// every step's own shell exports the values and no value is ever an argument. A
// step that shadows one of its own is the step's business; the file is its
// environment.
func StepScript(script, secretsFile string) string {
	if secretsFile == "" {
		return script
	}
	return ". " + secretsFile + "\n" + script
}

// SecretsEnv renders the values a job runs with as the file every step sources.
// Each line exports one variable and the value is POSIX single-quoted, so a quote
// becomes '\” and a newline stays a newline; nothing is interpolated. Names are
// sorted so the same values produce the same bytes.
//
// It lives here rather than in a backend because every backend that runs shell
// steps reads the same file, and two renderings that disagreed about quoting would
// be a secret that leaks or a step that fails depending on which executor ran it.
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

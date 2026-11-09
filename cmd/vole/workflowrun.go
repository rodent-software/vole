package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"rodent.software/vole/ci"
	jobcache "rodent.software/vole/ci/cache"
	"rodent.software/vole/ci/container"
	"rodent.software/vole/ci/redact"
	"rodent.software/vole/client"
	"rodent.software/vole/internal/format"
)

// workflowJob is one job selected for a local run.
type workflowJob struct {
	workflow *ci.Workflow
	job      ci.Job
}

// localExitError carries the status of the step that stopped a local run, so the
// command exits with the same code a shell pipeline would see.
type localExitError struct {
	code int
	msg  string
}

func (e localExitError) Error() string { return e.msg }
func (e localExitError) ExitCode() int { return e.code }

// cmdWorkflowRun executes workflows from the working tree. It needs no server and
// no runner: the point is to check the steps before a push. They run in the image
// the workflow names, so the answer here is the answer CI gives.
func cmdWorkflowRun(dir string, f *flags) error {
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	wfs, problems, err := ci.CheckDir(root)
	if err != nil {
		return err
	}
	for _, p := range problems {
		fmt.Fprintln(os.Stderr, p)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d problem(s) in %s", len(problems), ci.Dir)
	}
	if len(wfs) == 0 {
		fmt.Fprintf(os.Stderr, "no workflows in %s\n",
			filepath.Join(root, filepath.FromSlash(ci.Dir)))
		return nil
	}

	targets, err := selectWorkflowJobs(wfs, f.rest, f.all("job"))
	if err != nil {
		return err
	}
	cfg, err := localContainerConfig(f)
	if err != nil {
		return err
	}
	// The run is about to build and start a container, so find out now whether this
	// machine can, rather than at the first step with the runtime's exit code.
	if err := container.Probe(context.Background(), cfg); err != nil {
		return err
	}
	if container.RunsAsRoot(cfg) {
		fmt.Fprintln(os.Stderr, "note: running as root, so a step can rewrite its own container; "+
			"run vole as an unprivileged user to have the image's permissions keep it immutable")
	}
	cacheRoot, reuse, err := localCacheRoot(f)
	if err != nil {
		return err
	}
	return runWorkflowJobs(root, targets, cfg, cacheRoot, reuse)
}

// localContainerConfig reads the container flags. The default network is bridge
// here, not none: CI's own runner needs the network to fetch modules, and a local
// run that cannot build is not the run CI performs. The isolation a pushed job
// needs is still the same container, so nothing about how a step executes differs.
// This is only the default: a job that declares network: decides for itself, which
// localNetwork applies per job.
func localContainerConfig(f *flags) (container.Config, error) {
	network := f.one("container-network")
	if network == "" {
		network = "bridge"
	}
	return container.Validate(container.Config{
		Runtime: f.one("container-runtime"),
		Network: network,
		Pull:    f.one("container-pull"),
		User:    f.one("container-user"),
		Userns:  f.one("container-userns"),
	})
}

// localNetwork applies the job's `network:` to a local run the way a runner applies
// it to a pushed one: the job decides, and the default only fills in for a job that
// says nothing. A job that asks for the bridge is refused here when this run was
// started without one, because a local run that silently has less than CI does is
// the difference this command exists to remove.
func localNetwork(cfg container.Config, job ci.Job) (container.Config, error) {
	if len(job.Services) > 0 && job.Network != ci.NetworkBridge {
		return cfg, fmt.Errorf("%s declares services but not network: bridge", job.ID)
	}
	if job.Network == "" {
		return cfg, nil
	}
	if err := ci.ValidNetwork(job.Network); err != nil {
		return cfg, fmt.Errorf("%s.network: %w", job.ID, err)
	}
	if job.Network == ci.NetworkBridge && cfg.Network != ci.NetworkBridge {
		return cfg, fmt.Errorf("%s asks for network: bridge, but this run was started with "+
			"--container-network %s; run it again with --container-network bridge", job.ID, cfg.Network)
	}
	cfg.Network = job.Network
	return cfg, nil
}

// localCacheRoot is where a local run keeps the caches it shares between runs. It
// is the same layout the runner uses, under the user cache directory, so the second
// run of a job is as fast here as it is on a runner. The directory is mounted even
// with --no-cache, because an image that points at /cache must work either way;
// reuse says whether anything survives the job.
func localCacheRoot(f *flags) (root string, reuse bool, err error) {
	max := jobcache.DefaultBytes
	if raw := f.one("cache-size"); raw != "" {
		parsed, err := jobcache.ParseSize(raw)
		if err != nil {
			return "", false, usagef("--cache-size %v", err)
		}
		max = parsed
	}
	base, err := os.UserCacheDir()
	if err != nil {
		base = os.TempDir()
	}
	root = filepath.Join(base, "vole", "workflows")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", false, fmt.Errorf("prepare the job cache: %w", err)
	}
	if f.has("no-cache") {
		if err := jobcache.Clear(root); err != nil {
			return "", false, fmt.Errorf("empty the job cache: %w", err)
		}
		return root, false, nil
	}
	if removed, err := jobcache.Trim(root, max); err == nil && removed > 0 {
		fmt.Fprintf(os.Stderr, "note: trimmed %s from the job cache\n", format.Bytes(removed))
	}
	return root, true, nil
}

// selectWorkflowJobs applies the positional workflow names and the --job
// filter. A filter that matches nothing is a usage mistake, and the error lists
// what could have matched: a local run that silently does nothing looks exactly
// like one that passed.
func selectWorkflowJobs(wfs []*ci.Workflow, workflows, jobs []string) ([]workflowJob, error) {
	selected := make([]*ci.Workflow, 0, len(wfs))
	for _, wf := range wfs {
		if workflowMatches(wf, workflows) {
			selected = append(selected, wf)
		}
	}
	if len(selected) == 0 {
		names := make([]string, 0, len(wfs))
		for _, wf := range wfs {
			names = append(names, filepath.Base(wf.Path))
		}
		return nil, usagef("no workflow matches %s; available: %s (use --job to select a job)",
			strings.Join(workflows, ", "), strings.Join(names, ", "))
	}

	var out []workflowJob
	for _, wf := range selected {
		for _, job := range wf.Jobs {
			if jobMatches(job, jobs) {
				out = append(out, workflowJob{workflow: wf, job: job})
			}
		}
	}
	if len(out) > 0 {
		return out, nil
	}

	available := make([]string, 0, len(selected))
	for _, wf := range selected {
		ids := make([]string, 0, len(wf.Jobs))
		for _, job := range wf.Jobs {
			ids = append(ids, job.ID)
		}
		available = append(available, fmt.Sprintf("%s: %s", filepath.Base(wf.Path), strings.Join(ids, ", ")))
	}
	return nil, usagef("no job matches %s; available: %s",
		strings.Join(jobs, ", "), strings.Join(available, "; "))
}

func workflowMatches(wf *ci.Workflow, filters []string) bool {
	if len(filters) == 0 {
		return true
	}
	base := filepath.Base(wf.Path)
	stem := workflowStem(base)
	for _, raw := range filters {
		f := strings.TrimSpace(raw)
		if f == "" {
			continue
		}
		f = filepath.ToSlash(filepath.Clean(f))
		if f == wf.Path {
			return true
		}
		f = filepath.Base(f)
		if f == base || workflowStem(f) == stem {
			return true
		}
	}
	return false
}

func workflowStem(name string) string {
	return strings.TrimSuffix(strings.TrimSuffix(name, ".yaml"), ".yml")
}

func jobMatches(job ci.Job, filters []string) bool {
	if len(filters) == 0 {
		return true
	}
	for _, raw := range filters {
		if strings.TrimSpace(raw) == job.ID {
			return true
		}
	}
	return false
}

// runWorkflowJobs runs the selected jobs in declaration order. It stops at the
// first failing step: a local run is for finding the problem, not for collecting
// every failure.
func runWorkflowJobs(root string, targets []workflowJob, cfg container.Config, cacheRoot string, cacheReuse bool) error {
	for _, target := range targets {
		fmt.Fprintf(os.Stderr, "=== %s · %s\n", target.workflow.Path, target.job.ID)
		if err := runJobInContainer(root, target, cfg, cacheRoot, cacheReuse); err != nil {
			return err
		}
		if len(target.job.Artifacts) > 0 {
			fmt.Fprintln(os.Stderr, "note: a local run does not publish artifacts")
		}
		if target.job.Pages != nil {
			fmt.Fprintln(os.Stderr, "note: a local run does not deploy the site")
		}
	}
	fmt.Fprintf(os.Stderr, "ok: %d job(s)\n", len(targets))
	return nil
}

// runJobInContainer runs the job's steps in the image the workflow names. The
// working tree is bound into the container, so the run sees uncommitted edits and
// leaves its outputs where the steps would have put them.
func runJobInContainer(root string, target workflowJob, cfg container.Config, cacheRoot string, cacheReuse bool) error {
	cfg, err := localNetwork(cfg, target.job)
	if err != nil {
		return err
	}
	image, err := resolveLocalImage(target.job, cfg)
	if err != nil {
		return err
	}
	// A local run starts the same service containers on the same kind of private
	// network a runner would, so the answer here is the answer CI gives. The job
	// stops before the services; a failed run keeps their output in the terminal.
	var localNetworkValue *container.Network
	var localServices []*container.Container
	var localServiceIDs []string
	succeeded := false
	if len(target.job.Services) > 0 {
		netName := fmt.Sprintf("vole-workflow-run-%d-%s-net", os.Getpid(), strings.ToLower(target.job.ID))
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		network, err := container.CreateNetwork(ctx, cfg, netName, map[string]string{"vole.workflowrun": "1"})
		cancel()
		if err != nil {
			return err
		}
		localNetworkValue = network
		cfg.Network = netName
		defer func() {
			if !succeeded {
				for i, svc := range localServices {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					data, logErr := svc.Logs(ctx, container.MaxServiceLogBytes)
					cancel()
					if logErr != nil || len(data) == 0 {
						continue
					}
					fmt.Fprintf(os.Stderr, "\n=== service %s ===\n", localServiceIDs[i])
					_, _ = os.Stderr.Write(data)
					if data[len(data)-1] != '\n' {
						fmt.Fprintln(os.Stderr)
					}
				}
			}
			for _, svc := range localServices {
				svc.Stop()
			}
			if localNetworkValue != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				_ = localNetworkValue.Remove(ctx)
				cancel()
			}
		}()
		for _, svc := range target.job.Services {
			c, err := container.StartService(cfg, container.ServiceSpec{
				Name:   fmt.Sprintf("vole-workflow-run-%d-%s-svc-%s", os.Getpid(), strings.ToLower(target.job.ID), svc.ID),
				Alias:  svc.ID,
				Image:  svc.Image,
				Env:    svc.Env,
				Labels: map[string]string{"vole.workflowrun": "1"},
			})
			if err != nil {
				return err
			}
			localServices = append(localServices, c)
			localServiceIDs = append(localServiceIDs, svc.ID)
		}
		for i, c := range localServices {
			running, err := c.Running(context.Background())
			if err != nil {
				return fmt.Errorf("service %s: %w", target.job.Services[i].ID, err)
			}
			if !running {
				return fmt.Errorf("service %s exited before the steps started", target.job.Services[i].ID)
			}
		}
	}
	name := fmt.Sprintf("vole-workflow-run-%d-%s", os.Getpid(), strings.ToLower(target.job.ID))
	mounts, releaseCache := localCache(cacheRoot, root, target.job, cacheReuse)
	defer releaseCache()
	if !cacheReuse {
		defer func() {
			// This defer runs before the namespace lock is released, so nothing else
			// is inside a local run's cache while it is emptied.
			for _, m := range mounts {
				_ = os.RemoveAll(m.Host)
			}
		}()
	}
	// A local run sees the secrets the pushed job would see, read with the
	// developer's own credential. What it cannot read is left unset with a note, the
	// same answer a runner gives, because the alternative is a step that runs with a
	// value nobody chose.
	values, notes := localSecrets(root, target.job)
	for _, note := range notes {
		fmt.Fprintln(os.Stderr, "note: "+note)
	}
	output := stepOutput{stdout: os.Stdout, stderr: os.Stderr}
	if len(values) > 0 {
		// The same redaction a runner applies to its log, so a step that prints a
		// secret does not leave it in the terminal's scrollback either.
		list := make([]string, 0, len(values))
		for _, value := range values {
			list = append(list, value)
		}
		stdout := redact.NewWriter(os.Stdout, list)
		stderr := redact.NewWriter(os.Stderr, list)
		output = stepOutput{stdout: stdout, stderr: stderr, flush: func() {
			_ = stdout.Flush()
			_ = stderr.Flush()
		}}
	}
	secretsFile := ""
	if len(values) > 0 {
		runDir, err := os.MkdirTemp("", "vole-workflow-run-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(runDir)
		env, err := container.SecretsEnv(values)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(runDir, "secrets.env"), env, 0o600); err != nil {
			return err
		}
		mounts = append(mounts, container.Mount{Host: runDir, Path: "/run/vole"})
		secretsFile = "/run/vole/secrets.env"
	}
	sandbox, err := container.Start(cfg, container.Spec{
		Image:       image,
		Name:        name,
		Work:        root,
		Labels:      map[string]string{"vole.workflowrun": "1"},
		Mounts:      mounts,
		Env:         target.job.Env,
		SecretsFile: secretsFile,
	})
	if err != nil {
		return err
	}
	defer sandbox.Stop()

	// The job's budget starts with its first step, the way a runner spends it: an
	// image build has its own cap and does not come out of this clock.
	var deadline time.Time
	if target.job.Timeout > 0 {
		deadline = time.Now().Add(target.job.Timeout)
	}
	for _, step := range target.job.Steps {
		fmt.Fprintf(os.Stderr, "--- %s\n", step.Name)
		limit := ci.StepLimit(ci.BudgetLeft(deadline, time.Now()), step.Timeout)
		if limit <= 0 {
			fmt.Fprintf(os.Stderr, "the job's %s budget ran out before step %q\n", target.job.Timeout, step.Name)
			return localExitError{
				code: 1,
				msg:  fmt.Sprintf("job %q ran out of its %s budget at step %q", target.job.ID, target.job.Timeout, step.Name),
			}
		}
		if err := runStep(target.job.ID, step, sandbox, limit, output); err != nil {
			return err
		}
	}
	succeeded = true
	return nil
}

// localSecrets reads the secrets a job declared, with the account the developer
// pushes as. A tree with no remote, or an instance that cannot be reached, leaves
// the variables unset and says which ones: a local run is for finding problems, and
// a missing staging token is a note rather than a refused run.
func localSecrets(root string, job ci.Job) (map[string]string, []string) {
	if len(job.Secrets) == 0 {
		return nil, nil
	}
	_, _, path, err := client.SSHTarget(root, "origin")
	repoName := ""
	if err == nil {
		repoName = client.RepoNameFromPath(path)
	}
	if err != nil || repoName == "" {
		notes := make([]string, 0, len(job.Secrets))
		for _, name := range job.Secrets {
			notes = append(notes, name+" is not set for this repository, so this job runs without it")
		}
		return nil, notes
	}
	values := make(map[string]string, len(job.Secrets))
	var notes []string
	for _, name := range job.Secrets {
		value, err := client.GetSecret(root, "origin", repoName, name)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s cannot be read (%v), so this job runs without it", name, err))
			continue
		}
		values[name] = value
	}
	return values, notes
}

// localCache is the mount one local job gets, mirroring what a runner does: one
// directory per repository and image, so two checkouts do not share a namespace by
// accident. As on a runner, the job decides whether to use it.
// localCache is the runner's cacheFor for a local run: one namespace, held for as
// long as the container may be inside it, so two `vole workflow run`s in the same
// checkout do not delete each other's cache. The release function is always
// non-nil.
func localCache(cacheRoot, root string, job ci.Job, reuse bool) ([]container.Mount, func()) {
	if cacheRoot == "" {
		return nil, func() {}
	}
	ns := jobcache.Namespace(cacheRoot, filepath.Base(root), "local",
		jobcache.ImageKey(job.ImageSHA, job.Image))
	var release func()
	var err error
	if reuse {
		release, err = jobcache.Lock(cacheRoot, ns)
	} else {
		release, err = jobcache.LockExclusive(cacheRoot, ns)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "note: cannot lock a job cache: %v\n", err)
		return nil, func() {}
	}
	if err := os.MkdirAll(ns, 0o755); err != nil {
		release()
		fmt.Fprintf(os.Stderr, "note: cannot prepare a job cache: %v\n", err)
		return nil, func() {}
	}
	return []container.Mount{{Host: ns, Path: jobcache.Mount}}, release
}

// resolveLocalImage returns the reference to run, building an image-file
// definition when the local cache does not already hold it.
func resolveLocalImage(job ci.Job, cfg container.Config) (string, error) {
	if job.ImageFile == "" {
		if err := ci.ValidImageRef(job.Image); err != nil {
			return "", fmt.Errorf("the job image: %w", err)
		}
		fmt.Fprintf(os.Stderr, "--- image %s\n", job.Image)
		return job.Image, nil
	}
	if job.ImageDefinition == "" || job.ImageSHA == "" {
		return "", fmt.Errorf("image-file %q has no definition in %s", job.ImageFile, ci.ImageDir)
	}
	tag := container.ImageTag(job.ImageFile, job.ImageSHA)
	if cfg.Pull != "always" && container.Exists(cfg.Runtime, tag) {
		fmt.Fprintf(os.Stderr, "--- image %s (cached)\n", tag)
		return tag, nil
	}
	fmt.Fprintf(os.Stderr, "--- image %s (building)\n", tag)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := container.Build(ctx, cfg, job.ImageDefinition, tag, os.Stderr); err != nil {
		return "", err
	}
	return tag, nil
}

// stepOutput is where a local step's output goes. A job with secrets masks the
// values first; flush writes whatever the mask held back at the end of the step.
type stepOutput struct {
	stdout io.Writer
	stderr io.Writer
	flush  func()
}

// runStep applies the step's limit and turns its exit status into the error the
// command reports. limit is what is left of the job's budget or the step's own
// timeout, already resolved by StepLimit. Stdin is left unattached so a command that
// asks a question fails instead of parking a build on a prompt.
func runStep(jobID string, step ci.Step, sandbox *container.Container, limit time.Duration, output stepOutput) error {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()

	c := sandbox.Exec(ctx, step.Run)
	c.Stdout = output.stdout
	c.Stderr = output.stderr
	err := c.Run()
	if output.flush != nil {
		output.flush()
	}

	if err == nil {
		return nil
	}
	if ctx.Err() == context.DeadlineExceeded {
		fmt.Fprintf(os.Stderr, "step %q timed out after %s\n", step.Name, limit.Round(time.Millisecond))
		return localExitError{
			code: 1,
			msg:  fmt.Sprintf("job %q timed out at step %q", jobID, step.Name),
		}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code := exit.ExitCode()
		if code <= 0 {
			code = 1
		}
		fmt.Fprintf(os.Stderr, "step %q exited %d\n", step.Name, code)
		return localExitError{
			code: code,
			msg:  fmt.Sprintf("job %q failed at step %q", jobID, step.Name),
		}
	}
	return fmt.Errorf("run step %q: %w", step.Name, err)
}

package main

import (
	"context"
	"encoding/json"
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
	"rodent.software/vole/ci/execute"
	"rodent.software/vole/ci/execute/paca"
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
	wfs, problems, err := ci.CheckDirWithResolver(root, newWorkflowImageResolver(root, f.one("remote")))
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
	// A local run uses the same executor a runner does, so the environment a step sees
	// here is the environment CI gives it.
	if executor := strings.TrimSpace(f.one("executor")); executor != "" && executor != "paca" {
		return fmt.Errorf("--executor %q is not supported; Vole runs every job on Paca", executor)
	}
	backend, err := paca.New("")
	if err != nil {
		return err
	}
	network := f.one("network")
	if network == "" {
		network = f.one("container-network")
	}
	if network == "" {
		// A local run is a check of what CI will do, and CI fetches modules and
		// tools. A job that says network: none still withholds it per job.
		network = ci.NetworkBridge
	}
	adminPolicies := append([]string{}, f.all("policy")...)
	adminPolicies = append(adminPolicies, f.all("network-policy")...)
	adminLayers, err := localAdminPolicies(adminPolicies)
	if err != nil {
		return err
	}
	if len(adminLayers) > 0 && network != ci.NetworkBridge {
		return fmt.Errorf("--policy requires --network bridge; this local run offers network %q", network)
	}
	memory := f.one("memory")
	if memory == "" {
		memory = f.one("container-memory")
	}
	cpus := f.one("cpus")
	if cpus == "" {
		cpus = f.one("container-cpus")
	}
	// The run is about to build and start an environment, so find out now whether this
	// machine can, rather than at the first step with the runtime's exit code.
	if err := backend.Probe(context.Background()); err != nil {
		return err
	}
	if backend.Capabilities().Root {
		fmt.Fprintln(os.Stderr, "note: running as root in the VM, so a step can rewrite its own image; "+
			"the VM is discarded when the job ends")
	}
	cacheRoot, reuse, err := localCacheRoot(f)
	if err != nil {
		return err
	}
	guests, err := localGuests(backend, f)
	if err != nil {
		return err
	}
	return runWorkflowJobs(root, targets, backend, cacheRoot, reuse, guests, network, memory, cpus, adminLayers)
}

// localGuests is the guest set this local run accepts. With no flag it is
// everything the executor can boot; naming one is a deliberate override for a
// machine whose real capability the operator knows better than the binary does.
func localGuests(backend execute.Executor, f *flags) ([]ci.Guest, error) {
	raw := strings.TrimSpace(f.one("guest"))
	if raw == "" {
		guests, err := ci.ParseGuests(backend.Capabilities().Guests)
		if err != nil {
			return nil, fmt.Errorf("this executor advertises an invalid guest: %w", err)
		}
		return guests, nil
	}
	guest, err := ci.ParseGuestSlug(raw)
	if err != nil {
		return nil, usagef("--guest %s: %v", raw, err)
	}
	return []ci.Guest{guest}, nil
}

// localGuestFor refuses a job this run cannot host before the image is built. A
// job for another guest is a different machine, not a slower one, and running
// it in the wrong guest would test something the workflow never asked for.
func localGuestFor(job ci.Job, guests []ci.Guest) error {
	want := ci.Guest{Platform: job.Platform, Arch: job.Architecture}
	if want.IsZero() {
		return nil // a workflow from before the fields existed
	}
	for _, guest := range guests {
		if guest == want {
			return nil
		}
	}
	offered := ci.GuestStrings(guests)
	if len(offered) == 0 {
		offered = []string{"none"}
	}
	return fmt.Errorf("job %s runs on %s, but this run offers %s; use --platform %s --architecture %s to override",
		job.ID, want, strings.Join(offered, ", "), want.Platform, want.Arch)
}

// localNetwork applies the job's `network:` to a local run the way a runner applies
// it to a pushed one: the job decides, and the default only fills in for a job that
// says nothing. A job that asks for the bridge is refused here when this run was
// started without one, because a local run that silently has less than CI does is
// the difference this command exists to remove.
func localNetwork(network string, job ci.Job) (string, error) {
	if job.Network == "" {
		return network, nil
	}
	if err := ci.ValidNetwork(job.Network); err != nil {
		return "", fmt.Errorf("%s.network: %w", job.ID, err)
	}
	if job.Network == ci.NetworkBridge && network != ci.NetworkBridge {
		return "", fmt.Errorf("%s asks for network: bridge, but this run offers "+
			"network %q; use --network bridge", job.ID, network)
	}
	return job.Network, nil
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
func runWorkflowJobs(root string, targets []workflowJob, backend execute.Executor, cacheRoot string, cacheReuse bool, guests []ci.Guest, network, memory, cpus string, adminLayers []execute.PolicyLayer) error {
	for _, target := range targets {
		if len(target.job.Inputs) > 0 {
			return fmt.Errorf("job %q declares artifact inputs; a local run cannot resolve pinned artifacts from the instance — run it on a runner",
				target.job.ID)
		}
		if err := localGuestFor(target.job, guests); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "=== %s · %s\n", target.workflow.Path, target.job.ID)
		if err := runJobLocally(root, target, backend, cacheRoot, cacheReuse, network, memory, cpus, adminLayers); err != nil {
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

const (
	localDefinitionEventKind   = "workflow_dispatch"
	localDefinitionEventAction = "dispatched"
)

// localDefinitionEventPayload is the event file a locally resolved shared job
// definition reads at VOLE_EVENT_PATH. A local run has no triggering event of
// its own, so it uses the manual-run kind and pins the resolved with/default
// inputs exactly as a queued job does.
type localEventPayload struct {
	Event      string            `json:"event"`
	Action     string            `json:"action"`
	Repository string            `json:"repository,omitempty"`
	Workflow   string            `json:"workflow,omitempty"`
	Job        string            `json:"job,omitempty"`
	Inputs     map[string]string `json:"inputs"`
}

func localDefinitionEventPayload(root string, target workflowJob) (string, error) {
	inputs := target.job.InputValues
	if inputs == nil {
		inputs = map[string]string{}
	}
	body, err := json.Marshal(localEventPayload{
		Event: localDefinitionEventKind, Action: localDefinitionEventAction,
		Repository: filepath.Base(root), Workflow: target.workflow.Path, Job: target.job.ID,
		Inputs: inputs,
	})
	if err != nil {
		return "", fmt.Errorf("job %q: cannot build the event payload: %w", target.job.ID, err)
	}
	if len(body) > ci.MaxEventPayloadBytes {
		return "", fmt.Errorf("job %q: event payload is %d bytes, limit %d",
			target.job.ID, len(body), ci.MaxEventPayloadBytes)
	}
	return string(body), nil
}

// runJobLocally runs the job's steps in the environment the workflow names. The
// working tree is bound in, so the run sees uncommitted edits and leaves its
// outputs where the steps would have put them.
func runJobLocally(root string, target workflowJob, backend execute.Executor, cacheRoot string, cacheReuse bool, defaultNetwork, memory, cpus string, adminLayers []execute.PolicyLayer) error {
	paths := ci.PathsFor(target.job.Platform)
	network, err := localNetwork(defaultNetwork, target.job)
	if err != nil {
		return err
	}
	policies, err := localPolicies(network, target.job, adminLayers)
	if err != nil {
		return err
	}
	callEvent := ""
	if target.job.JobDefinition != nil {
		callEvent, err = localDefinitionEventPayload(root, target)
		if err != nil {
			return err
		}
	}
	if target.job.ImageRepo != "" {
		fmt.Fprintf(os.Stderr, "image source: %s (sha256 %s)\n",
			ci.PinProvenance(target.job.ImageRepo+":"+target.job.ImagePath, target.job.ImageRequestedRef, target.job.ImageRef), target.job.ImageSHA)
	}
	wanted := execute.Image{
		File:         target.job.ImageFile,
		Definition:   target.job.ImageDefinition,
		Digest:       target.job.ImageSHA,
		Platform:     target.job.Platform,
		Architecture: target.job.Architecture,
	}
	if target.job.ImageFile == "" {
		// An image-file job also carries a `file:` reference in Image; it is the
		// definition that runs, so only a direct-image job names a reference.
		wanted.Ref = target.job.Image
	}
	image, release, err := backend.Prepare(context.Background(), wanted, os.Stderr, execute.Direct{})
	if err != nil {
		return err
	}
	// Every local run of one checkout gets its own names, keyed by the pid and the job
	// ID, so two runs in the same checkout do not collide on a container name.
	name := fmt.Sprintf("vole-workflow-run-%d-%s", os.Getpid(), strings.ToLower(target.job.ID))
	shares, releaseCache := localCache(cacheRoot, root, target.job, cacheReuse)
	defer releaseCache()
	if !cacheReuse {
		defer func() {
			// This defer runs before the namespace lock is released, so nothing else is
			// inside a local run's cache while it is emptied.
			for _, m := range shares {
				_ = os.RemoveAll(m.Host)
			}
		}()
	}
	libraryDir := ""
	if target.job.JobDefinition != nil {
		libraryDir, err = os.MkdirTemp("", "vole-library-*")
		if err != nil {
			return fmt.Errorf("prepare job definition library: %w", err)
		}
		if err := ci.MaterializeLibrary(libraryDir, target.job.JobDefinition.Files); err != nil {
			_ = ci.RemoveLibrary(libraryDir)
			return err
		}
		defer func() { _ = ci.RemoveLibrary(libraryDir) }()
		fmt.Fprintf(os.Stderr, "job definition source: %s (definition blob %s sha256 %s; files sha256 %s)\n",
			ci.PinProvenance(target.job.JobDefinition.Repo+"/"+target.job.JobDefinition.Path, target.job.JobDefinition.RequestedRef, target.job.JobDefinition.Ref),
			target.job.JobDefinition.DefinitionSHA, target.job.JobDefinition.DefinitionDigest, target.job.JobDefinition.Digest)
		shares = append(shares, execute.Share{Host: libraryDir, Path: paths.Library, ReadOnly: true})
	}
	env := target.job.Env
	if callEvent != "" {
		runDir, err := os.MkdirTemp("", "vole-workflow-event-*")
		if err != nil {
			return fmt.Errorf("prepare the event payload: %w", err)
		}
		defer os.RemoveAll(runDir)
		if err := os.WriteFile(filepath.Join(runDir, "event.json"), []byte(callEvent), 0o600); err != nil {
			return fmt.Errorf("write the event payload: %w", err)
		}
		copied := make(map[string]string, len(env)+3)
		for name, value := range env {
			copied[name] = value
		}
		copied["VOLE_EVENT"] = localDefinitionEventKind
		copied["VOLE_EVENT_ACTION"] = localDefinitionEventAction
		copied["VOLE_EVENT_PATH"] = paths.Event
		env = copied
		shares = append(shares, execute.Share{Host: runDir, Path: paths.Run})
	}
	if target.job.JobDefinition != nil {
		copied := make(map[string]string, len(env)+1)
		for name, value := range env {
			copied[name] = value
		}
		copied["VOLE_LIBRARY_ROOT"] = paths.Library
		env = copied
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
	secretsSource := ""
	secretsDir := ""
	if len(values) > 0 {
		env, err := execute.SecretsEnvFor(target.job.Platform, values)
		if err != nil {
			return err
		}
		// The host file is private and outside /run/vole. Paca resolves it at
		// create time and stages its own read-only copy, so the source is removed
		// as soon as Start returns (and on every earlier failure path).
		secretsDir, err = os.MkdirTemp("", "vole-workflow-secrets-*")
		if err != nil {
			return err
		}
		defer func() {
			if secretsDir != "" {
				_ = os.RemoveAll(secretsDir)
			}
		}()
		if err := os.Chmod(secretsDir, 0o700); err != nil {
			return err
		}
		secretsSource = filepath.Join(secretsDir, "secrets.env")
		if err := os.WriteFile(secretsSource, env, 0o600); err != nil {
			return err
		}
		secretsFile = paths.Secrets
	}
	if len(policies) > 0 {
		fmt.Fprintf(os.Stderr, "network policy: %s; decisions: paca network log %s (network.jsonl in the run directory)\n",
			localPolicyDescription(target.job, adminLayers), name)
	}
	sandbox, err := backend.Start(context.Background(), execute.Spec{
		Name:          name,
		Image:         image,
		Work:          execute.Share{Host: root, Path: paths.Work},
		Shares:        shares,
		Env:           env,
		SecretsFile:   secretsFile,
		SecretsSource: secretsSource,
		Network:       network,
		Policies:      policies,
		Memory:        memory,
		CPUs:          cpus,
		Labels:        map[string]string{"vole.workflowrun": "1"},
	})
	if secretsDir != "" {
		// Paca has staged its own copy once Start returns; the host source is no
		// longer needed whether the create succeeded or failed.
		_ = os.RemoveAll(secretsDir)
		secretsDir = ""
	}
	// The image is in the environment now, so a prune pass may run again; and the
	// sandbox is stopped on every path, including the ones that return an error.
	release()
	if sandbox == nil {
		sandbox = execute.Nothing()
	}
	succeeded := false
	defer func() {
		if !succeeded {
			// A copy-in backend still has the failed step's files, and a local run is
			// for the developer's next attempt: return them before stopping.
			_ = sandbox.CopyOut(context.Background())
			sandbox.StopJob()
		}
		sandbox.Stop()
	}()
	if err != nil {
		return err
	}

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
	if err := sandbox.CopyOut(context.Background()); err != nil {
		return err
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
			label := name
			if mapped, ok := job.SecretSources[name]; ok && mapped != "" {
				label = name + " (source " + mapped + ")"
			}
			notes = append(notes, label+" is not set for this repository, so this job runs without it")
		}
		return nil, notes
	}
	values := make(map[string]string, len(job.Secrets))
	var notes []string
	for _, name := range job.Secrets {
		source := name
		label := name
		if mapped, ok := job.SecretSources[name]; ok && mapped != "" {
			source = mapped
			label = name + " (source " + mapped + ")"
		}
		value, err := client.GetSecret(root, "origin", repoName, source)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s cannot be read (%v), so this job runs without it", label, err))
			continue
		}
		values[name] = value
	}
	return values, notes
}

// localAdminPolicies validates operator --policy layers once for a local run and
// turns file sources into pinned documents so the same layer is used for every job.
func localAdminPolicies(sources []string) ([]execute.PolicyLayer, error) {
	var layers []execute.PolicyLayer
	for _, raw := range sources {
		source := strings.TrimSpace(raw)
		if source == "" {
			continue
		}
		if ci.IsPolicyPreset(source) {
			layers = append(layers, execute.PolicyLayer{Source: source})
			continue
		}
		data, err := os.ReadFile(source)
		if err != nil {
			return nil, fmt.Errorf("--policy %q: %w", source, err)
		}
		if err := ci.ValidatePolicy(source, string(data)); err != nil {
			return nil, fmt.Errorf("--policy %q: %w", source, err)
		}
		layers = append(layers, execute.PolicyLayer{Document: string(data)})
	}
	return layers, nil
}

// localPolicies resolves the job's pinned policy plus the operator layers the way
// a runner does: job policy requires bridge networking, and none has no network to
// filter so no policy flags are passed.
func localPolicies(network string, job ci.Job, adminLayers []execute.PolicyLayer) ([]execute.PolicyLayer, error) {
	hasJobPolicy := ci.HasPolicyDeclaration(job.Policy, job.PolicyFile, job.PolicyDefinition)
	if hasJobPolicy {
		if err := ci.ValidatePolicyDeclaration(job.Policy, job.PolicyFile, job.PolicyDefinition, job.PolicySHA); err != nil {
			return nil, fmt.Errorf("%s.policy: %w", job.ID, err)
		}
		if network != ci.NetworkBridge {
			return nil, fmt.Errorf("%s declares an egress policy, but this run offers network %q; use --network bridge", job.ID, network)
		}
	}
	if network != ci.NetworkBridge {
		return nil, nil
	}
	layers := append([]execute.PolicyLayer{}, adminLayers...)
	if job.Policy != "" {
		layers = append(layers, execute.PolicyLayer{Source: job.Policy})
	} else if job.PolicyDefinition != "" {
		layers = append(layers, execute.PolicyLayer{Document: job.PolicyDefinition})
	}
	return layers, nil
}

func localPolicyDescription(job ci.Job, adminLayers []execute.PolicyLayer) string {
	var parts []string
	for _, layer := range adminLayers {
		if layer.Source != "" {
			parts = append(parts, "runner:"+layer.Source)
			continue
		}
		parts = append(parts, "runner:file")
	}
	switch {
	case job.Policy != "":
		parts = append(parts, "job:"+job.Policy)
	case job.PolicyDefinition != "":
		label := "job:inline"
		if job.PolicyFile != "" {
			label = "job:file:" + job.PolicyFile
		}
		if len(job.PolicySHA) >= 12 {
			label += " (sha256:" + job.PolicySHA[:12] + ")"
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, ", ")
}

// localCache is the mount one local job gets, mirroring what a runner does: one
// directory per repository and image, so two checkouts do not share a namespace by
// accident. As on a runner, the job decides whether to use it.
// localCache is the runner's cacheFor for a local run: one namespace, held for as
// long as the container may be inside it, so two `vole workflow run`s in the same
// checkout do not delete each other's cache. The release function is always
// non-nil.
func localCache(cacheRoot, root string, job ci.Job, reuse bool) ([]execute.Share, func()) {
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
	return []execute.Share{{Host: ns, Path: ci.PathsFor(job.Platform).Cache}}, release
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
func runStep(jobID string, step ci.Step, sandbox execute.Sandbox, limit time.Duration, output stepOutput) error {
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

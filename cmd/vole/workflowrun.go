package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rodent-software/vole/ci"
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

// cmdWorkflowRun executes workflows from the working tree. It needs no server
// and no runner: the point is to check the commands before a push, not to
// simulate one.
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
	return runWorkflowJobs(root, targets)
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
// every failure in a shared working tree.
func runWorkflowJobs(root string, targets []workflowJob) error {
	for _, target := range targets {
		fmt.Fprintf(os.Stderr, "=== %s · %s\n", target.workflow.Path, target.job.ID)
		for _, step := range target.job.Steps {
			fmt.Fprintf(os.Stderr, "--- %s\n", step.Name)
			if err := runLocalStep(root, target.job.ID, step); err != nil {
				return err
			}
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

// runLocalStep runs one step in the working tree. Stdin is left unattached so a
// command that asks a question fails instead of parking a build on a prompt.
func runLocalStep(root, jobID string, step ci.Step) error {
	ctx, cancel := context.WithTimeout(context.Background(), step.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "sh", "-c", step.Run)
	cmd.Dir = root
	cmd.Env = localStepEnv()
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()

	if err == nil {
		return nil
	}
	if ctx.Err() == context.DeadlineExceeded {
		fmt.Fprintf(os.Stderr, "step %q timed out after %s\n", step.Name, step.Timeout)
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

// localStepEnv is the environment a pushed run provides. Existing values are
// replaced rather than appended, and PWD is dropped so the shell derives it from
// the working tree instead of wherever vole happened to be run.
func localStepEnv() []string {
	env := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		key, _, ok := strings.Cut(kv, "=")
		if ok && (key == "PWD" || key == "OLDPWD" ||
			key == "CI" || key == "VOLE_CI" || key == "VOLE_CI_LOCAL") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, "CI=true", "VOLE_CI=1", "VOLE_CI_LOCAL=1")
}

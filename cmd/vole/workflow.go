package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/rodent-software/vole/ci"
	"github.com/rodent-software/vole/client"
)

func workflowUsage() string {
	return `usage: vole workflow <command>

  check   [--dir <path>]                validate .vole/workflows in a working tree
  list    [--dir <path>]                show what each workflow runs on
  run     [--dir <path>] [<workflow>...]  run workflows locally, without a server
  dispatch --remote <name|url> --workflow <path> [--ref <branch>] [--input k=v]...
                                           queue a manual run on the instance
          [--job <id>]...                 only jobs with this id
          [--container-runtime <name>]    docker (default), podman, or nerdctl
          [--container-network <mode>]    bridge (default here): what this run can give a
                                          job whose workflow asks for a network
          [--container-pull <mode>]       missing (default), always, or never
          [--container-user <uid:gid>]    user to run as
          [--container-userns <mode>]     user namespace mode, e.g. keep-id
          [--cache-size <size>]           cap for the reused job cache (default 5G)
          [--no-cache]                    run with an empty cache

A local run executes the steps in the image the workflow names, bound to this
working tree, and stops at the first failure. That makes it the run CI performs,
not a rehearsal on whatever this machine has installed, so it needs a container
runtime. It still ignores trigger filters and runs-on, publishes no artifacts, and
deploys no site.

Each job gets a cache at /cache, kept under the user cache directory and reused by
later runs of the same repository and image. As on a runner, nothing is cached
until the image's env: (or the step) points a tool at /cache; --no-cache mounts it
and empties it after every job.

The same validator runs in pre-receive, so a file that passes check will not be
rejected at push time for its contents.`
}

// cmdWorkflow validates and runs workflow files locally. Validation is the same
// code the hook runs, so the two cannot disagree about what a valid workflow is.
func cmdWorkflow(args []string) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(os.Stdout, workflowUsage())
		return nil
	}
	sub := "check"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	if sub == "help" {
		fmt.Fprintln(os.Stdout, workflowUsage())
		return nil
	}
	if sub != "check" && sub != "list" && sub != "run" && sub != "dispatch" {
		fmt.Fprintln(os.Stderr, workflowUsage())
		return usagef("unknown workflow subcommand %q", sub)
	}
	specs := []flagSpec{configFlag(), {long: "dir", short: "C"}}
	if sub == "dispatch" {
		specs = append(specs,
			flagSpec{long: "remote"},
			flagSpec{long: "workflow"},
			flagSpec{long: "ref"},
			flagSpec{long: "input"},
		)
	}
	if sub == "run" {
		specs = append(specs,
			flagSpec{long: "job", short: "j"},
			flagSpec{long: "container-runtime"},
			flagSpec{long: "container-network"},
			flagSpec{long: "container-pull"},
			flagSpec{long: "container-user"},
			flagSpec{long: "container-userns"},
			flagSpec{long: "cache-size"},
			flagSpec{long: "no-cache", boolean: true},
		)
	}
	f, err := parseFlags(args, specs...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, workflowUsage())
		return nil
	}
	if sub == "check" || sub == "list" || sub == "dispatch" {
		if len(f.rest) > 0 {
			return usagef("unexpected argument %q", f.rest[0])
		}
	}
	dir := f.one("dir")
	if dir == "" {
		dir = "."
	}

	switch sub {
	case "run":
		return cmdWorkflowRun(dir, f)
	case "dispatch":
		return cmdWorkflowDispatch(dir, f)
	case "check", "list":
		wfs, problems, err := ci.CheckDir(dir)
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
			fmt.Fprintf(os.Stderr, "no workflows in %s/%s\n", strings.TrimSuffix(dir, "/"), ci.Dir)
			return nil
		}
		if sub == "check" {
			fmt.Printf("ok: %d workflow(s)\n", len(wfs))
			return nil
		}
		for _, wf := range wfs {
			var jobs []string
			for _, j := range wf.Jobs {
				jobs = append(jobs, fmt.Sprintf("%s(%d steps)", j.ID, len(j.Steps)))
			}
			fmt.Printf("%s\ton %s\t%s\n", wf.Path, strings.Join(wf.Branches, ","), strings.Join(jobs, " "))
		}
		return nil
	}
	return nil
}

// cmdWorkflowDispatch queues a manual run on the instance. The workflow is named by
// its path because that is its identity: the display name belongs to a page.
func cmdWorkflowDispatch(dir string, f *flags) error {
	workflow := strings.TrimSpace(f.one("workflow"))
	if workflow == "" {
		return usagef("--workflow is required")
	}
	inputs := map[string]string{}
	for _, pair := range f.all("input") {
		name, value, ok := strings.Cut(pair, "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" {
			return usagef("--input takes name=value, got %q", pair)
		}
		inputs[name] = value
	}
	out, err := client.DispatchWorkflow(dir, f.one("remote"), workflow, f.one("ref"), inputs)
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

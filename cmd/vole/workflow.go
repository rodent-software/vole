package main

import (
	"fmt"
	"os"
	"strings"

	"rodent.software/vole/ci"
	"rodent.software/vole/client"
)

var workflowGroup = &group{
	Name:    "workflow",
	Summary: "validate workflow files, run them locally, and queue a manual run",
	Flags: []flagSpec{
		configFlag(),
		{long: "dir", short: "C", arg: "<path>", desc: "the working tree to read .vole/workflows and .vole/jobs from (default the current directory)"},
		{long: "remote", arg: "<name|url>", desc: "the remote naming the instance"},
		{long: "workflow", arg: "<path>", desc: "the workflow file to queue"},
		{long: "ref", arg: "<branch>", desc: "the branch to run it on; default the default branch"},
		{long: "input", arg: "<k=v>", desc: "a declared input; repeatable"},
		{long: "job", short: "j", arg: "<id>", desc: "only jobs with this id; repeatable"},
		{long: "executor", arg: "<name>", desc: "accepted for compatibility; the only backend is paca"},
		{long: "guest", arg: "<os>-<arch>", desc: "the guest this local run offers, such as linux-amd64"},
		{long: "network", arg: "<mode>", desc: "none, or bridge (the default for a local run)"},
		{long: "policy", arg: "<preset|file>", desc: "operator egress policy layer for networked jobs (closed, open, or a policy file); repeatable"},
		{long: "network-policy", arg: "<preset|file>", desc: "alias for --policy"},
		{long: "memory", arg: "<size>", desc: "memory limit per VM (for example 4G)"},
		{long: "cpus", arg: "<n>", desc: "CPU count per VM"},
		{long: "container-network", arg: "<mode>", desc: "deprecated alias for --network"},
		{long: "container-memory", arg: "<size>", desc: "deprecated alias for --memory"},
		{long: "container-cpus", arg: "<n>", desc: "deprecated alias for --cpus"},
		{long: "cache-size", arg: "<size>", desc: "cap for the reused job cache (default 20G)"},
		{long: "no-cache", boolean: true, desc: "run with an empty cache"},
	},
	Subs: []subcommand{
		{Name: "check", Synopsis: "workflow check [--dir <path>] [--remote <name|url>]", Flags: []string{"config", "dir", "remote"}, Notes: []string{"Validates workflows and shared job definitions under .vole/jobs. The same validator runs in pre-receive, so a file that passes check will not be rejected at push time for its contents."}},
		{Name: "list", Synopsis: "workflow list [--dir <path>] [--remote <name|url>]", Flags: []string{"config", "dir", "remote"}, Notes: []string{"Shows what each workflow in the tree runs on."}},
		{Name: "run", Synopsis: "workflow run [--dir <path>] [<workflow>...] [--job <id>]... [--guest <os>-<arch>] [--network <mode>] [--policy <preset|file>]... [--memory <size>] [--cpus <n>] [--cache-size <size>] [--no-cache] [--remote <name|url>]", Flags: []string{"config", "dir", "remote", "job", "executor", "guest", "network", "policy", "network-policy", "memory", "cpus", "container-network", "container-memory", "container-cpus", "cache-size", "no-cache"}, Notes: []string{"Runs workflows locally, without a server: the steps run in the job's environment against this checkout, and it stops at the first failure."}},
		{Name: "dispatch", Synopsis: "workflow dispatch --remote <name|url> --workflow <path> [--ref <branch>] [--input k=v]...", Flags: []string{"config", "dir", "remote", "workflow", "ref", "input"}, Notes: []string{"Queues a manual run on the instance; the workflow must declare `on.workflow-dispatch`. Only a maintainer or instance admin may dispatch."}},
	},
	Notes: []string{
		"A local run executes the steps in the Paca VM the workflow names, bound to this\n" +
			"working tree, and stops at the first failure. That makes it the run CI performs,\n" +
			"not a rehearsal on whatever this machine has installed. It ignores trigger\n" +
			"filters and runs-on, publishes no artifacts, and deploys no site. A job whose\n" +
			"guest this machine does not offer is refused before any image is built;\n" +
			"--guest names one deliberately, as <os>-<arch>.",
		"Each job gets a cache at /cache (C:\\cache on Windows), kept under the user\n" +
			"cache directory and reused by later runs of the same repository and image.\n" +
			"As on a runner, nothing is cached until the image's env: (or the step) points\n" +
			"a tool at /cache; --no-cache mounts it and empties it after every job.",
	},
	See: []seeAlso{{"Workflows", "workflows.md"}, {"Workflow reference", "workflows.md#workflow-reference"}},
}

// cmdWorkflow validates and runs workflow files locally. Validation is the same
// code the hook runs, so the two cannot disagree about what a valid workflow is.
func cmdWorkflow(args []string) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprint(os.Stdout, renderHelpText(workflowGroup))
		return nil
	}
	sub := "check"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	if sub == "help" {
		fmt.Fprint(os.Stdout, renderHelpText(workflowGroup))
		return nil
	}
	if !hasSubcommand("workflow", sub) {
		fmt.Fprint(os.Stderr, renderHelpText(workflowGroup))
		return usagef("unknown workflow subcommand %q", sub)
	}
	f, err := parseFlags(args, workflowGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(workflowGroup))
		return nil
	}
	if err := f.checkAllowed("vole workflow " + sub); err != nil {
		return err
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
		wfs, problems, err := ci.CheckDirWithResolver(dir, newWorkflowImageResolver(dir, f.one("remote")))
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

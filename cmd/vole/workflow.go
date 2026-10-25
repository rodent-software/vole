package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/rodent-software/vole/ci"
)

func workflowUsage() string {
	return `usage: vole workflow <command>

  check   [--dir <path>]                validate .vole/workflows in a working tree
  list    [--dir <path>]                show what each workflow runs on
  run     [--dir <path>] [<workflow>...]  run workflows locally, without a server
          [--job <id>]...                 only jobs with this id

A local run executes steps in the working tree and stops at the first failure.
It ignores trigger filters, runs-on, and the job image, publishes no artifacts,
and deploys no site. The same validator runs in pre-receive, so a file that passes check will
not be rejected at push time for its contents.`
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
	if sub != "check" && sub != "list" && sub != "run" {
		fmt.Fprintln(os.Stderr, workflowUsage())
		return usagef("unknown workflow subcommand %q", sub)
	}
	specs := []flagSpec{configFlag(), {long: "dir", short: "C"}}
	if sub == "run" {
		specs = append(specs, flagSpec{long: "job", short: "j"})
	}
	f, err := parseFlags(args, specs...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, workflowUsage())
		return nil
	}
	if sub == "check" || sub == "list" {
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

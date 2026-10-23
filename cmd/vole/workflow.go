package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/rodent-software/vole/internal/workflow"
)

func workflowUsage() string {
	return `usage: vole workflow <command>

  check   [--dir <path>]   validate .vole/workflows in a working tree
  list    [--dir <path>]   show what each workflow runs on

The same validator runs in pre-receive, so a file that passes here will not be
rejected at push time for its contents.`
}

// cmdWorkflow validates workflow files locally. It is the same code the hook
// runs, so the two cannot disagree about what a valid workflow is.
func cmdWorkflow(args []string) error {
	sub := "check"
	if len(args) > 0 {
		sub = args[0]
		args = args[1:]
	}
	f, err := parseFlags(args, configFlag(), flagSpec{long: "dir", short: "C"})
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stderr, workflowUsage())
		return nil
	}
	dir := f.one("dir")
	if dir == "" {
		dir = "."
	}

	switch sub {
	case "check", "list":
		wfs, problems, err := workflow.CheckDir(dir)
		if err != nil {
			return err
		}
		for _, p := range problems {
			fmt.Fprintln(os.Stderr, p)
		}
		if len(problems) > 0 {
			return fmt.Errorf("%d problem(s) in %s", len(problems), workflow.Dir)
		}
		if len(wfs) == 0 {
			fmt.Fprintf(os.Stderr, "no workflows in %s/%s\n", strings.TrimSuffix(dir, "/"), workflow.Dir)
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
	return usagef("unknown workflow subcommand %q", sub)
}

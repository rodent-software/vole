package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"rodent.software/vole/client"
	"rodent.software/vole/internal/format"
)

func runUsage() string {
	return `usage: vole run <command>

  list   [--state <state>] [--branch <branch>] [--commit <sha>] [--limit <n>]
         [--format <fmt>] [--remote <name|url>]
                        list this repository's runs, newest first
  show   <id> [--remote <name|url>]
                        show one run: status, steps, logs and artifacts
  logs   <id> [--attempt <n>] [--step <n>] [--remote <name|url>]
                        write one attempt's log, or one step's range, to stdout
  cancel <id> [--remote <name|url>]
                        cancel a queued run, or ask a running one to stop
  rerun  <id> [--remote <name|url>]
                        queue a finished run again with the same pinned job

The id is the 26-character one in the run page URL. ` + "`list`" + ` narrows by the
status, branch or commit prefix a failure gives you; ` + "`--format`" + ` understands
%(id), %(shortid), %(status), %(workflow), %(job), %(branch), %(sha), %(trigger),
%(trigger_title), %(exit), %(attempts), %(log) and %(created).

` + "`logs`" + ` defaults to the attempt the run is on, or its newest logged attempt
once it has finished, and writes the bytes the runner wrote. ` + "`--step`" + ` narrows
that to one step's output. A queued run is canceled outright; a running one is asked
to stop, and its runner stops at the next heartbeat. Only a finished run can be
rerun, and only a maintainer or instance admin may cancel or rerun.`
}

// cmdRun is the CLI half of the run page. The queue and its logs live on the
// instance, so every subcommand goes over the same key-authenticated channel as a
// push; the server checks the repository capability and records the audit line for
// the two that change the queue.
func cmdRun(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, runUsage()+"\n")
		return usageErr{msg: "no run subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(os.Stdout, runUsage())
		return nil
	}
	sub := args[0]
	specs := []flagSpec{
		{long: "remote"},
		{long: "state"},
		{long: "branch"},
		{long: "commit"},
		{long: "limit"},
		{long: "format"},
		{long: "attempt"},
		{long: "step"},
	}
	f, err := parseFlags(args[1:], specs...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, runUsage())
		return nil
	}
	switch sub {
	case "list":
		return runList(f)
	case "show":
		return runShow(f)
	case "logs":
		return runLogs(f)
	case "cancel", "rerun":
		return runAction(sub, f)
	default:
		fmt.Fprint(os.Stderr, runUsage()+"\n")
		return usagef("unknown run subcommand %q", sub)
	}
}

func runList(f *flags) error {
	if err := f.checkAllowed("vole run list", "remote", "state", "branch", "commit", "limit", "format"); err != nil {
		return err
	}
	if len(f.rest) != 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
	state := strings.TrimSpace(f.one("state"))
	if state == "all" {
		state = ""
	}
	switch state {
	case "", "queued", "running", "success", "failed", "canceled", "error":
	default:
		return usagef("--state must be queued, running, success, failed, canceled, error or all")
	}
	limit := 20
	if raw := strings.TrimSpace(f.one("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return usagef("--limit must be a positive number")
		}
		limit = n
	}
	list, err := client.ListRuns("", runRemote(f), state, strings.TrimSpace(f.one("branch")),
		strings.TrimSpace(f.one("commit")), limit)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(os.Stderr, "no runs")
		return nil
	}
	layout := f.one("format")
	for _, r := range list {
		if layout != "" {
			fmt.Println(formatRunSummary(layout, r))
			continue
		}
		fmt.Printf("%s\t%s\t%s/%s\t%s\t%s\t%s\n",
			r.ID, r.Status, r.Workflow, r.Job, r.Branch, format.SHA(r.SHA), r.TriggerTitle)
	}
	return nil
}

func runShow(f *flags) error {
	if err := f.checkAllowed("vole run show", "remote"); err != nil {
		return err
	}
	if len(f.rest) != 1 {
		return usagef("usage: vole run show <id> [--remote <name|url>]")
	}
	out, err := client.ShowRun("", runRemote(f), f.rest[0])
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

func runLogs(f *flags) error {
	if err := f.checkAllowed("vole run logs", "remote", "attempt", "step"); err != nil {
		return err
	}
	if len(f.rest) != 1 {
		return usagef("usage: vole run logs <id> [--attempt <n>] [--step <n>] [--remote <name|url>]")
	}
	attempt, err := positiveOrZero(f.one("attempt"), "--attempt")
	if err != nil {
		return err
	}
	step, err := positiveOrZero(f.one("step"), "--step")
	if err != nil {
		return err
	}
	return client.StreamRunLog("", runRemote(f), f.rest[0], attempt, step, os.Stdout)
}

func runAction(sub string, f *flags) error {
	if err := f.checkAllowed("vole run "+sub, "remote"); err != nil {
		return err
	}
	if len(f.rest) != 1 {
		return usagef("usage: vole run %s <id> [--remote <name|url>]", sub)
	}
	action := client.CancelRun
	if sub == "rerun" {
		action = client.RerunRun
	}
	out, err := action("", runRemote(f), f.rest[0])
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

// runRemote is the instance every run verb talks to. An omitted --remote means
// origin, the same default the metadata commands use; the client needs a name, and
// an empty one is not "whatever git picks".
func runRemote(f *flags) string {
	if remote := strings.TrimSpace(f.one("remote")); remote != "" {
		return remote
	}
	return "origin"
}

// positiveOrZero reads an optional index. Zero is the server's "choose the default",
// which is what an omitted flag means.
func positiveOrZero(raw, flag string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, usagef("%s must be a number", flag)
	}
	return n, nil
}

// formatRunSummary renders one listing row in the caller's layout. It is the same
// one-substitution-per-field rule `vole issue list --format` uses.
func formatRunSummary(layout string, r client.RunSummary) string {
	logged := "no"
	if r.HasLog {
		logged = "yes"
	}
	return strings.NewReplacer(
		"%(id)", r.ID,
		"%(shortid)", format.ID(r.ID),
		"%(status)", r.Status,
		"%(workflow)", r.Workflow,
		"%(job)", r.Job,
		"%(branch)", r.Branch,
		"%(sha)", r.SHA,
		"%(trigger)", r.Trigger,
		"%(trigger_title)", r.TriggerTitle,
		"%(exit)", strconv.Itoa(r.ExitCode),
		"%(attempts)", strconv.Itoa(r.Attempts),
		"%(log)", logged,
		"%(created)", r.Created.Format("2006-01-02T15:04:05Z07:00"),
	).Replace(layout)
}

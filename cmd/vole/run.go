package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"rodent.software/vole/client"
	"rodent.software/vole/internal/format"
)

var runGroup = &group{
	Name:    "run",
	Summary: "list runs, read logs or artifacts, cancel one, or queue it again",
	Flags: []flagSpec{
		{long: "remote", arg: "<name|url>", desc: "the remote naming the instance (default origin)"},
		{long: "state", arg: "<state>", desc: "queued, running, success, failed, canceled, error, or all"},
		{long: "branch", arg: "<branch>", desc: "only runs on this branch"},
		{long: "commit", arg: "<sha>", desc: "only runs for this commit id or prefix"},
		{long: "limit", arg: "<n>", desc: "how many runs to show (default 20)"},
		{long: "format", arg: "<fmt>", desc: "a template such as '%(id) %(status)'"},
		{long: "attempt", arg: "<n>", desc: "which attempt's log; default is the current or newest one"},
		{long: "step", arg: "<n>", desc: "only this step's range of the log"},
		{long: "output", short: "o", arg: "<dir>", desc: "write downloaded artifact files here"},
	},
	Subs: []subcommand{
		{Name: "list", Synopsis: "run list [--state <state>] [--branch <branch>] [--commit <sha>] [--limit <n>] [--format <fmt>] [--remote <name|url>]", Flags: []string{"remote", "state", "branch", "commit", "limit", "format"}, Notes: []string{"`--format` understands `%(id)`, `%(shortid)`, `%(status)`, `%(workflow)`, `%(job)`, `%(branch)`, `%(sha)`, `%(trigger)`, `%(trigger_title)`, `%(exit)`, `%(attempts)`, `%(log)` and `%(created)`."}},
		{Name: "show", Synopsis: "run show <id> [--remote <name|url>]", Flags: []string{"remote"}, Notes: []string{"Prints the status, commit, trigger, steps with their exit codes and durations, each attempt's log size, the published artifacts, the coverage summary, and whether the result counts as a check."}},
		{Name: "logs", Synopsis: "run logs <id> [--attempt <n>] [--step <n>] [--remote <name|url>]", Flags: []string{"remote", "attempt", "step"}, Notes: []string{"Writes the bytes the runner wrote, with nothing added, so it can be redirected or piped. It opens the attempt the run is on, or the newest logged attempt once the run has finished."}},
		{Name: "artifacts", Synopsis: "run artifacts <id> [--format json] [--remote <name|url>]", Flags: []string{"format", "remote"}, Notes: []string{"Lists the named artifact sets and unnamed outputs a run published. `--format json` writes the metadata as a JSON array with each artifact's id, name, size and files."}},
		{Name: "artifact", Synopsis: "run artifact <id> <artifact> --output <dir> [--remote <name|url>]", Flags: []string{"output", "remote"}, Notes: []string{"Downloads one artifact by id or name and extracts its regular files into <dir>. Existing regular files are replaced; symlinks, special files, and paths outside <dir> are refused."}},
		{Name: "cancel", Synopsis: "run cancel <id> [--remote <name|url>]", Flags: []string{"remote"}, Notes: []string{"A queued run is canceled outright; a running one is asked to stop, and its runner stops at the next heartbeat. Only a maintainer or instance admin may cancel, and `data/audit.log` records the account, the repository and the run."}},
		{Name: "rerun", Synopsis: "run rerun <id> [--remote <name|url>]", Flags: []string{"remote"}, Notes: []string{"Queues a finished run again with the same pinned job. Only a maintainer or instance admin may rerun, and the audit log records it."}},
	},
	Notes: []string{
		"The id is the 26-character one in the run page URL. `run list` narrows by\n" +
			"status, branch, or a commit id or prefix. The queue lives on the instance, so\n" +
			"every subcommand reads it over the key you push with, and any account that may\n" +
			"read the repository may use them.",
		"`vole change show` lists the head's runs, and the combined result's runs when\n" +
			"there is one, so a reviewer can copy a failing id without opening the browser.",
	},
	See: []seeAlso{{"Workflows", "workflows.md"}, {"Runners", "runner.md"}},
}

// cmdRun is the CLI half of the run page. The queue and its logs live on the
// instance, so every subcommand goes over the same key-authenticated channel as a
// push; the server checks the repository capability and records the audit line for
// the two that change the queue.
func cmdRun(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(runGroup))
		return usageErr{msg: "no run subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(os.Stdout, renderHelpText(runGroup))
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], runGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(runGroup))
		return nil
	}
	switch sub {
	case "list":
		return runList(f)
	case "show":
		return runShow(f)
	case "logs":
		return runLogs(f)
	case "artifacts":
		return runArtifacts(f)
	case "artifact":
		return runArtifact(f)
	case "cancel", "rerun":
		return runAction(sub, f)
	default:
		fmt.Fprint(os.Stderr, renderHelpText(runGroup))
		return usagef("unknown run subcommand %q", sub)
	}
}

func runList(f *flags) error {
	if err := f.checkAllowed("vole run list"); err != nil {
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
	if err := f.checkAllowed("vole run show"); err != nil {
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
	if err := f.checkAllowed("vole run logs"); err != nil {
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

func runArtifacts(f *flags) error {
	if err := f.checkAllowed("vole run artifacts"); err != nil {
		return err
	}
	if len(f.rest) != 1 {
		return usagef("usage: vole run artifacts <id> [--format json] [--remote <name|url>]")
	}
	format := strings.TrimSpace(f.one("format"))
	if format != "" && format != "json" {
		return usagef("--format for run artifacts must be json")
	}
	raw, err := client.RunArtifactsJSON("", runRemote(f), f.rest[0])
	if err != nil {
		return err
	}
	if format == "json" {
		if _, err := os.Stdout.Write(raw); err != nil {
			return err
		}
		if len(raw) == 0 || raw[len(raw)-1] != '\n' {
			fmt.Println()
		}
		return nil
	}
	list, err := client.ParseRunArtifacts(raw)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(os.Stderr, "no artifacts")
		return nil
	}
	for _, art := range list {
		fmt.Printf("%s\t%s\t%d bytes\t%d files\n", art.ID, art.Name, art.Size, len(art.Files))
	}
	return nil
}

func runArtifact(f *flags) error {
	if err := f.checkAllowed("vole run artifact"); err != nil {
		return err
	}
	if len(f.rest) != 2 {
		return usagef("usage: vole run artifact <id> <artifact> --output <dir> [--remote <name|url>]")
	}
	out := strings.TrimSpace(f.one("output"))
	if out == "" {
		return usagef("--output <dir> is required")
	}
	return client.DownloadRunArtifact("", runRemote(f), f.rest[0], f.rest[1], out)
}

func runAction(sub string, f *flags) error {
	if err := f.checkAllowed("vole run " + sub); err != nil {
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

package main

import (
	"fmt"
	"os"

	"github.com/rodent-software/vole/client"
)

func runUsage() string {
	return `usage: vole run <command>

  cancel <id> [--remote <name|url>]
                        cancel a queued run, or ask a running one to stop
  rerun  <id> [--remote <name|url>]
                        queue a finished run again with the same pinned job

The id is the 26-character one in the run page URL. A queued run is canceled
outright; a running one is asked to stop, and its runner stops at the next
heartbeat. Only a finished run can be rerun, and only a maintainer or instance
admin may do either.`
}

// cmdRun is the CLI half of the run actions the browser offers. Both are writes to
// the instance's queue, so they go over the same key-authenticated channel as a
// push; the server checks the capability and records the audit line.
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
	if sub != "cancel" && sub != "rerun" {
		fmt.Fprint(os.Stderr, runUsage()+"\n")
		return usagef("unknown run subcommand %q", sub)
	}
	f, err := parseFlags(args[1:], flagSpec{long: "remote"})
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, runUsage())
		return nil
	}
	if len(f.rest) != 1 {
		return usagef("usage: vole run %s <id> [--remote <name|url>]", sub)
	}
	action := client.CancelRun
	if sub == "rerun" {
		action = client.RerunRun
	}
	out, err := action("", f.one("remote"), f.rest[0])
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

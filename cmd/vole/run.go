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

The id is the 26-character one in the run page URL. A queued run is canceled
outright; a running one is asked to stop, and its runner stops at the next
heartbeat. Only a maintainer or instance admin may cancel a run.`
}

// cmdRun is the CLI half of the run actions the browser offers. Canceling is a
// write to the instance's queue, so it goes over the same key-authenticated
// channel as a push; the server checks the capability and records the audit line.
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
	if sub != "cancel" {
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
		return usagef("usage: vole run cancel <id> [--remote <name|url>]")
	}
	out, err := client.CancelRun("", f.one("remote"), f.rest[0])
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

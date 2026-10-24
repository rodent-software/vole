package main

import (
	"context"
	"fmt"
	"os"

	"github.com/rodent-software/vole/ci/agent"
)

func runnerUsage() string {
	return `usage: vole runner --remote ssh://git@host[:port] [--once] [--dir path]
                     [--repos name]... [--label name]...

Leases CI jobs from a Vole instance and runs them. Authentication is the SSH key
you would push with, so there is no token to configure. A runner may only run jobs
for repositories whose runner allowlist its account is on (admins are implicit):
running a job executes that repository's code, which is a bigger power than
writing to it.

Every finished attempt commits a record to the repository's metadata branch,
together with the artifacts the build published, in one push: the runner is the
party that did the work, so the runner is the party that states the result. The
push authenticates with the same key, and pre-receive checks the allowlist.

  --once   run one job, then exit (useful for a container that is scheduled per job)
  --dir    where to keep checkouts (default: os.UserCacheDir()/vole-runner)
  --repos  only take jobs for these repositories (repeatable). It narrows what the
           account's runner allowlist grants; it can never add to it. Without it a
           runner takes any repository it is allowed to run.
  --label  what this machine is, e.g. linux or arm64 (repeatable). A workflow asks
           for a machine with runs-on, and a job is only given to a runner carrying
           every label it asks for. Without labels a runner only takes jobs that ask
           for nothing, which is what every job did before runs-on existed.`
}

func cmdRunner(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "remote", short: "r"}, flagSpec{long: "dir"},
		flagSpec{long: "repos"}, flagSpec{long: "label"},
		flagSpec{long: "once", boolean: true})
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, runnerUsage())
		return nil
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
	return agent.Run(context.Background(), agent.Options{
		Remote: f.one("remote"),
		Dir:    f.one("dir"),
		Repos:  f.all("repos"),
		Labels: f.all("label"),
		Once:   f.has("once"),
	})
}

package main

import (
	"context"
	"fmt"
	"os"
	"strconv"

	"github.com/rodent-software/vole/ci/agent"
)

func runnerUsage() string {
	return `usage: vole runner --remote ssh://git@host[:port] [--once] [--dir path]
                     [--repos name]... [--label name]...
                     [--image ref [--container-runtime docker|podman|nerdctl]
                      [--container-network none|bridge] [--container-pull missing|always|never]
                      [--container-user uid:gid] [--container-userns mode] [--container-memory size]
                      [--container-cpus n] [--container-pids n]]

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
           for nothing, which is what every job did before runs-on existed.

Container execution (optional):
  --image  run each job's steps in a container from this image. The image is the
           machine's environment: it belongs here, not in the workflow. Without it,
           jobs run directly on the host. One container is created per job and
           removed afterward; the runner's key and trusted checkout stay outside it.
           The image must have /bin/sh and a POSIX sleep, because Vole runs shell
           steps and keeps the container alive between them.
  --container-runtime  docker (default), podman, or nerdctl.
  --container-network  none (default) or bridge. A build that needs the network
           must ask for bridge; the image is expected to contain its dependencies.
  --container-pull     missing (default), always, or never.
  --container-user     uid:gid the steps run as (default: this user).
  --container-userns   user namespace mode passed to the runtime. Defaults to
           keep-id for rootless Podman so the job tree is writable by this user.
  --container-memory, --container-cpus, --container-pids
           optional resource limits passed to the runtime.`
}

func cmdRunner(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "remote", short: "r"}, flagSpec{long: "dir"},
		flagSpec{long: "repos"}, flagSpec{long: "label"},
		flagSpec{long: "image"}, flagSpec{long: "container-runtime"},
		flagSpec{long: "container-network"}, flagSpec{long: "container-pull"},
		flagSpec{long: "container-user"}, flagSpec{long: "container-userns"},
		flagSpec{long: "container-memory"},
		flagSpec{long: "container-cpus"}, flagSpec{long: "container-pids"},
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
	pids := 0
	if raw := f.one("container-pids"); raw != "" {
		pids, err = strconv.Atoi(raw)
		if err != nil || pids < 0 {
			return usagef("--container-pids %q is not a non-negative number", raw)
		}
	}
	return agent.Run(context.Background(), agent.Options{
		Remote:           f.one("remote"),
		Dir:              f.one("dir"),
		Repos:            f.all("repos"),
		Labels:           f.all("label"),
		Once:             f.has("once"),
		Image:            f.one("image"),
		ContainerRuntime: f.one("container-runtime"),
		ContainerNetwork: f.one("container-network"),
		ContainerPull:    f.one("container-pull"),
		ContainerUser:    f.one("container-user"),
		ContainerUserns:  f.one("container-userns"),
		ContainerMemory:  f.one("container-memory"),
		ContainerCPUs:    f.one("container-cpus"),
		ContainerPIDs:    pids,
	})
}

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"rodent.software/vole/ci/agent"
	jobcache "rodent.software/vole/ci/cache"
	"rodent.software/vole/client"
)

func runnerUsage() string {
	return `usage: vole runner --remote ssh://git@host[:port] [--once] [--jobs n] [--dir path]
                     [--repos name]... [--label name]...
                     [--container-runtime docker|podman|nerdctl]
                     [--container-network none|bridge] [--container-pull missing|always|never]
                     [--container-user uid:gid] [--container-userns mode]
                     [--container-memory size] [--container-cpus n] [--container-pids n]
                     [--cache-size size] [--git-cache-size size] [--no-cache]
                     [--known-hosts path | --insecure-host-key]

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
  --jobs   how many jobs to run at once (default 1). Each job gets a session of its
           own, and the container limits below apply to each one, so a machine
           running n jobs needs room for n of them. With --once, every job started
           this way is finished before the runner exits.
  --dir    where to keep checkouts (default: os.UserCacheDir()/vole-runner)
  --repos  only take jobs for these repositories (repeatable). It narrows what the
           account's runner allowlist grants; it can never add to it. Without it a
           runner takes any repository it is allowed to run.
  --label  what this machine is, e.g. linux or arm64 (repeatable). A workflow asks
           for a machine with runs-on, and a job is only given to a runner carrying
           every label it asks for. Without labels a runner only takes jobs that ask
           for nothing, which is what every job did before runs-on existed.

Host key:
  A runner executes repository code, so the instance it trusts is a security
  boundary. The SSH host key is verified against your known_hosts, and an unknown
  or changed host is refused. Populate the file with:
      ssh-keyscan -p <port> <host> >> ~/.ssh/known_hosts

  --known-hosts       a known_hosts file to check against instead of the default
  --insecure-host-key turn verification off. For tests and throwaway instances
                      only: it accepts any host that answers.

Container execution:
  A runner always needs an OCI runtime. Each job names its image in the workflow,
  and the runner starts one container per job and removes it afterward. The runner's
  key and trusted checkout stay outside the container. The image must have /bin/sh
  and a POSIX sleep, because Vole runs shell steps and keeps the container alive
  between them. A workflow image-file definition is built locally before the job
  starts and cached by definition digest; the image build uses the runtime's own
  network, not --container-network.

  --container-runtime  docker (default), podman, or nerdctl.
  The runtime is checked at startup rather than on the first job: the runner runs
  "<runtime> info" once and refuses to serve when that fails, because a binary on
  PATH is not a runtime that can create a container. The error is the runtime's own
  last line, so an unwritable run root or a missing OCI runtime reads as what it is
  instead of as a repository whose build failed. vole workflow run checks the same
  way before a local run.
  --container-network  none (default) or bridge: what this machine can give a job.
           A job's own network: decides what it gets, so a bridge runner can still
           run a job that asks for none, and a job that asks for bridge waits for a
           runner that can provide one. The image is expected to contain its
           dependencies.
  --container-pull     missing (default), always, or never.
  --container-user     uid:gid the steps run as (default: this user).
  --container-userns   user namespace mode passed to the runtime. Defaults to
           keep-id for rootless Podman so the job tree is writable by this user.
  --container-memory, --container-cpus, --container-pids
           resource limits passed to the runtime. --container-pids defaults to 2048
           and cannot be removed: a job that can fork without a bound is a fork bomb
           away from taking the machine.
  --container-tmpfs  size of the job's /tmp (default 1G). It is a tmpfs, so it is
           memory: an unsized one lets a build fill the machine's RAM without writing
           to the workspace. Raise it for a build that writes large temporary files.

Job cache:
  Each job gets a writable directory at /cache, kept under --dir/cache and reused
  by later jobs of the same repository and image. The runner mounts it and sets no
  variables: a job opts in by pointing its own at /cache, in the image's env: (for
  example GOCACHE=/cache/go-build) or in the step. Namespaces are per repository,
  and contributor branches get their own, so one branch cannot seed another's
  cache.

  --cache-size  cap for the cache (default 5G). Whole namespaces are evicted,
           least recently written first, so a cache is never left half-deleted.
  --no-cache    mount the same directory but empty it after every job.

Saved checkouts:
  The first job for a repository clones it once into --dir and keeps that clone, so
  a later job clones from disk and only commits it does not have cross the network.
  The clone is never mounted into a job: the workflow's checkout is a copy with its
  own .git, so a hook or a changed config dies with the job.

  --git-cache-size  cap for the saved checkouts (default 10G). A checkout that is
           most of the cap is repacked first, which drops history no branch or tag
           can reach any more and costs nothing to re-download; when the cap is
           still reached, the least recently used repository's checkout is deleted
           and its next job downloads it again. 0 keeps every saved checkout.
  --disk-reserve  free space to keep under --dir (default 2G, 0 disables). A job
           that takes the filesystem below it is stopped while it runs. A job tree is
           a host directory the runtime cannot quota, and a build that fills the disk
           takes the runner out of service for every repository it serves.`
}

func cmdRunner(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "remote", short: "r"}, flagSpec{long: "dir"},
		flagSpec{long: "repos"}, flagSpec{long: "label"},
		flagSpec{long: "container-runtime"},
		flagSpec{long: "container-network"}, flagSpec{long: "container-pull"},
		flagSpec{long: "container-user"}, flagSpec{long: "container-userns"},
		flagSpec{long: "container-memory"},
		flagSpec{long: "container-cpus"}, flagSpec{long: "container-pids"},
		flagSpec{long: "container-tmpfs"}, flagSpec{long: "disk-reserve"},
		flagSpec{long: "cache-size"}, flagSpec{long: "git-cache-size"},
		flagSpec{long: "no-cache", boolean: true},
		flagSpec{long: "once", boolean: true},
		flagSpec{long: "jobs"},
		flagSpec{long: "known-hosts"}, flagSpec{long: "insecure-host-key", boolean: true})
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
	// One slot is the default, and a slot is a job at a time: --jobs 0 would mean a
	// runner that never works, which is never what somebody meant to type.
	jobs := 1
	if raw := f.one("jobs"); raw != "" {
		jobs, err = strconv.Atoi(raw)
		if err != nil || jobs < 1 {
			return usagef("--jobs %q is not a number of jobs (1 or more)", raw)
		}
	}
	cacheMax := int64(0)
	if raw := f.one("cache-size"); raw != "" {
		cacheMax, err = jobcache.ParseSize(raw)
		if err != nil {
			return usagef("--cache-size %v", err)
		}
	}
	// A saved checkout is worth more than a job cache and costs less to make: it is
	// kept by default, and only a size the operator names takes it away. -1 means the
	// agent's default, 0 means keep every checkout.
	gitCacheMax := int64(-1)
	if raw := f.one("git-cache-size"); raw != "" {
		if strings.TrimSpace(raw) == "0" {
			gitCacheMax = 0
		} else if gitCacheMax, err = jobcache.ParseSize(raw); err != nil {
			return usagef("--git-cache-size %v", err)
		}
	}
	// The disk reserve is on by default: a runner that fills its own filesystem is out
	// of service for every repository it serves, so the bound is the runner's problem
	// rather than the operator's memory. 0 turns it off for a --dir on its own sized
	// filesystem.
	diskReserve := int64(2 << 30)
	if raw := f.one("disk-reserve"); raw != "" {
		if strings.TrimSpace(raw) == "0" {
			diskReserve = 0
		} else if diskReserve, err = jobcache.ParseSize(raw); err != nil {
			return usagef("--disk-reserve %v", err)
		}
	}
	// Host-key policy for this runner and every git child it starts. The explicit
	// flag replaces what the environment asked for, so a test can be explicit and an
	// operator can point at a file.
	keys := client.HostKeysFromEnv()
	if p := strings.TrimSpace(f.one("known-hosts")); p != "" {
		keys.KnownHosts = p
		keys.Insecure = false
	}
	if f.has("insecure-host-key") {
		keys.Insecure = true
		fmt.Fprintln(os.Stderr, "vole runner: WARNING: --insecure-host-key accepts any SSH host key; use it only for tests")
	}
	client.SetHostKeys(keys)
	os.Setenv("GIT_SSH_COMMAND", client.GitSSHCommand())

	// A terminated runner stops leasing and lets the jobs it already has finish and
	// report: killing a build that is nearly done wastes the work and leaves the run
	// unclaimed until its lease expires. A second signal ends the process at once,
	// which is what signal.Stop restores — somebody watching a drain that is not
	// ending should not have to escalate to SIGKILL.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan struct{})
	go func() {
		select {
		case <-sig:
			fmt.Fprintln(os.Stderr, "vole runner: stopping after the job(s) in flight; signal again to stop now")
			cancel()
			signal.Stop(sig)
		case <-finished:
		}
	}()

	err = agent.Run(ctx, agent.Options{
		Remote:           f.one("remote"),
		Dir:              f.one("dir"),
		Repos:            f.all("repos"),
		Labels:           f.all("label"),
		Once:             f.has("once"),
		Jobs:             jobs,
		ContainerRuntime: f.one("container-runtime"),
		ContainerNetwork: f.one("container-network"),
		ContainerPull:    f.one("container-pull"),
		ContainerUser:    f.one("container-user"),
		ContainerUserns:  f.one("container-userns"),
		ContainerMemory:  f.one("container-memory"),
		ContainerCPUs:    f.one("container-cpus"),
		ContainerPIDs:    pids,
		ContainerTmpfs:   f.one("container-tmpfs"),
		DiskReserve:      diskReserve,
		NoCache:          f.has("no-cache"),
		CacheMaxBytes:    cacheMax,
		GitCacheMaxBytes: gitCacheMax,
	})
	close(finished)
	return err
}

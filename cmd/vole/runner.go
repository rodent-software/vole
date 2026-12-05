package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"rodent.software/vole/ci/agent"
	jobcache "rodent.software/vole/ci/cache"
	"rodent.software/vole/client"
	"rodent.software/vole/internal/secure"
)

var runnerGroup = &group{
	Name:    "runner",
	Summary: "lease jobs from an instance and run them in containers",
	Flags: []flagSpec{
		{long: "remote", short: "r", arg: "<url>", desc: "the instance to lease jobs from, as ssh://git@host:port"},
		{long: "dir", arg: "<path>", desc: "where checkouts and the cache live (default: the user cache directory, under vole-runner)"},
		{long: "repos", arg: "<name>", desc: "only take jobs for this repository; repeatable, and it cannot grant access"},
		{long: "label", arg: "<name>", desc: "a label this machine carries, such as linux or arm64; repeatable"},
		{long: "once", boolean: true, desc: "run one job, then exit"},
		{long: "jobs", arg: "<n>", desc: "how many jobs to run at once (default 1)"},
		{long: "executor", arg: "<name>", desc: "job backend: container (default) or paca for prepared macOS guests"},
		{long: "container-runtime", arg: "<name>", desc: "docker (default), podman, or nerdctl"},
		{long: "container-network", arg: "<mode>", desc: "none (default) or bridge: the most this machine offers a job"},
		{long: "container-pull", arg: "<mode>", desc: "missing (default), always, or never"},
		{long: "container-user", arg: "<uid:gid>", desc: "the user the steps run as (default: this user)"},
		{long: "container-userns", arg: "<mode>", desc: "user namespace mode; defaults to keep-id for rootless Podman"},
		{long: "container-memory", arg: "<size>", desc: "memory limit per job (the runtime's default is the whole machine)"},
		{long: "container-cpus", arg: "<n>", desc: "CPU limit per job"},
		{long: "container-pids", arg: "<n>", desc: "process limit per job (default 2048, and it cannot be removed)"},
		{long: "container-tmpfs", arg: "<size>", desc: "size of the job's /tmp, which is a tmpfs and therefore memory (default 1G)"},
		{long: "disk-reserve", arg: "<size>", desc: "free space kept under --dir (default 2G; 0 disables the check)"},
		{long: "cache-size", arg: "<size>", desc: "cap for the job cache (default 5G)"},
		{long: "git-cache-size", arg: "<size>", desc: "cap for the saved checkouts (default 10G; 0 keeps every one)"},
		{long: "image-max-age", arg: "<duration>", desc: "prune unused images older than this age (default 168h; 0 keeps every image)"},
		{long: "no-cache", boolean: true, desc: "mount the cache but empty it after every job"},
		{long: "known-hosts", arg: "<path>", desc: "a known_hosts file to verify the instance against"},
		{long: "insecure-host-key", boolean: true, desc: "accept any host key; for tests and throwaway instances only"},
	},
	Subs: []subcommand{{
		Synopsis: "runner --remote ssh://git@host[:port] [--once] [--jobs <n>] [--dir <path>] [--repos <name>]... [--label <name>]... [--executor <name>] [--container-runtime <name>] [--container-network <mode>] [--container-pull <mode>] [--container-user <uid:gid>] [--container-userns <mode>] [--container-memory <size>] [--container-cpus <n>] [--container-pids <n>] [--cache-size <size>] [--git-cache-size <size>] [--image-max-age <duration>] [--no-cache] [--known-hosts <path> | --insecure-host-key]",
		Flags:    []string{"remote", "dir", "repos", "label", "once", "jobs", "executor", "container-runtime", "container-network", "container-pull", "container-user", "container-userns", "container-memory", "container-cpus", "container-pids", "container-tmpfs", "disk-reserve", "cache-size", "git-cache-size", "image-max-age", "no-cache", "known-hosts", "insecure-host-key"},
	}},
	Notes: []string{
		"Leases CI jobs from a Vole instance and runs them. Authentication is the SSH\n" +
			"key you would push with, so there is no token to configure. A runner may only\n" +
			"run jobs for repositories where its account holds the runner role (maintainers\n" +
			"and admins are implicit): running a job executes that repository's code, which\n" +
			"is a bigger power than writing to it.",
		"Every finished attempt commits a record to the repository's metadata branch,\n" +
			"together with the artifacts the build published, in one push: the runner is the\n" +
			"party that did the work, so the runner is the party that states the result. The\n" +
			"push authenticates with the same key, and pre-receive checks the role.",
		"Host key. A runner executes repository code, so the instance it trusts is a\n" +
			"security boundary. The SSH host key is verified against your known_hosts, and an\n" +
			"unknown or changed host is refused. Populate the file with\n" +
			"`ssh-keyscan -p <port> <host> >> ~/.ssh/known_hosts`.",
		"Container execution. A container runner needs an OCI runtime. Each job names\n" +
			"its image in the workflow, and the runner starts one container per job and removes\n" +
			"it afterward; the runner's key and trusted checkout stay outside the container.\n" +
			"The image must have /bin/sh and a POSIX sleep, because Vole runs shell steps and\n" +
			"keeps the container alive between them. A workflow image-file definition is\n" +
			"built locally before the job starts and cached by definition digest; the build\n" +
			"uses the runtime's own network, not --container-network. The runtime is checked\n" +
			"at startup with `<runtime> info`, and the runner refuses to serve when that\n" +
			"fails.",
		"macOS execution. --executor paca runs steps in a prepared macOS guest through\n" +
			"Paca. It needs no container runtime; the workflow image is a Paca OCI image\n" +
			"(pulled and prepared on first use) or a local prepared image, and the job's\n" +
			"runs-on label must match the runner. Image-file definitions build a macOS\n" +
			"guest snapshot from their from/env/run recipe. Network none omits the VM\n" +
			"network device; network bridge uses the VM's NAT.\n" +
			"Memory and CPU limits from --container-memory/--container-cpus become VM\n" +
			"settings. Services are not available. The guest paths are /workspace,\n" +
			"/cache and /run/vole.\n" +
			"\n" +
			"Job cache. Each job gets a writable directory at /cache, kept under --dir/cache\n" +
			"and reused by later jobs of the same repository and image. The runner mounts it\n" +
			"and sets no variables: a job opts in by pointing its own at /cache, in the\n" +
			"image's env: (for example GOCACHE=/cache/go-build) or in the step. Namespaces\n" +
			"are per repository, and contributor branches get their own, so one branch\n" +
			"cannot seed another's cache.",
		"Saved checkouts. The first job for a repository clones it once into --dir and\n" +
			"keeps that clone, so a later job clones from disk and only commits it does not\n" +
			"have cross the network. The clone is never mounted into a job: the workflow's\n" +
			"checkout is a copy with its own .git, so a hook or a changed config dies with\n" +
			"the job.",
	},
	See: []seeAlso{{"CI runners", "deploy/linux.md#set-up-a-runner-on-linux"}, {"Runners", "runner.md"}},
}

func cmdRunner(args []string) error {
	f, err := parseFlags(args, runnerGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(runnerGroup))
		return nil
	}
	if err := f.checkAllowed("vole runner"); err != nil {
		return err
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
	// Checkouts, the job cache, and the spool are written by this process and by
	// the containers it starts; a restrictive umask keeps them out of the reach of
	// other accounts on a shared machine.
	secure.Restrict()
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
	// Image storage is owned by the runtime, so it is bounded by age rather than by
	// bytes: layers are shared and Vole cannot count what removing one tag would
	// free. The default bounds a runner nobody configured; 0 keeps every image, for a
	// machine whose images are managed elsewhere. A --container-pull never runner
	// keeps tagged images regardless, because it has no network to re-fetch one.
	imageMaxAge := 168 * time.Hour
	if raw := f.one("image-max-age"); raw != "" {
		if imageMaxAge, err = time.ParseDuration(strings.TrimSpace(raw)); err != nil || imageMaxAge < 0 {
			return usagef("--image-max-age %q is not a duration (use a positive duration, or 0 to keep every image)", raw)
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
		Executor:         f.one("executor"),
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
		ImageMaxAge:      imageMaxAge,
	})
	close(finished)
	return err
}

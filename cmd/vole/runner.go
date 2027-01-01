package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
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
	Summary: "lease jobs from an instance and run them in Paca VMs",
	Flags: []flagSpec{
		{long: "remote", short: "r", arg: "<url>", desc: "the instance to lease jobs from, as ssh://git@host:port"},
		{long: "dir", arg: "<path>", desc: "where checkouts and the cache live (default: the user cache directory, under vole-runner)"},
		{long: "log-file", arg: "<path>", desc: "append the log to this file instead of stderr, which a service needs"},
		{long: "repos", arg: "<name>", desc: "only take jobs for this repository; repeatable, and it cannot grant access"},
		{long: "label", arg: "<name>", desc: "a machine or pool label this runner carries, such as gpu; repeatable"},
		{long: "guest", arg: "<platform>/<arch>", desc: "a guest this runner can boot, such as linux/arm64; repeatable, and the default comes from the executor"},
		{long: "once", boolean: true, desc: "run one job, then exit"},
		{long: "jobs", arg: "<n>", desc: "how many jobs to run at once (default 1)"},
		{long: "executor", arg: "<name>", desc: "accepted for compatibility; the only backend is paca"},
		{long: "network", arg: "<mode>", desc: "none (default) or bridge: the most this machine offers a job"},
		{long: "policy", arg: "<preset|file>", desc: "egress policy layer for networked jobs (closed, open, or a policy file); repeatable"},
		{long: "network-policy", arg: "<preset|file>", desc: "alias for --policy"},
		{long: "memory", arg: "<size>", desc: "memory limit per job (for example 4G); empty uses the image's default"},
		{long: "cpus", arg: "<n>", desc: "CPU limit per job; empty uses the image's default"},
		{long: "container-network", arg: "<mode>", desc: "deprecated alias for --network"},
		{long: "container-memory", arg: "<size>", desc: "deprecated alias for --memory"},
		{long: "container-cpus", arg: "<n>", desc: "deprecated alias for --cpus"},
		{long: "disk-reserve", arg: "<size>", desc: "free space kept under --dir (default 2G; 0 disables the check)"},
		{long: "cache-size", arg: "<size>", desc: "cap for the job cache (default 20G)"},
		{long: "git-cache-size", arg: "<size>", desc: "cap for the saved checkouts (default 10G; 0 keeps every one)"},
		{long: "image-max-age", arg: "<duration>", desc: "prune unused images older than this age (default 168h; 0 keeps every image)"},
		{long: "no-cache", boolean: true, desc: "mount the cache but empty it after every job"},
		{long: "known-hosts", arg: "<path>", desc: "a known_hosts file to verify the instance against"},
		{long: "insecure-host-key", boolean: true, desc: "accept any host key; for tests and throwaway instances only"},
	},
	Subs: []subcommand{{
		Synopsis: "runner --remote ssh://git@host[:port] [--once] [--jobs <n>] [--dir <path>] [--log-file <path>] [--repos <name>]... [--label <name>]... [--guest <platform>/<arch>]... [--network <mode>] [--policy <preset|file>]... [--memory <size>] [--cpus <n>] [--cache-size <size>] [--git-cache-size <size>] [--image-max-age <duration>] [--no-cache] [--known-hosts <path> | --insecure-host-key]",
		Flags:    []string{"remote", "dir", "log-file", "repos", "label", "guest", "once", "jobs", "executor", "network", "policy", "network-policy", "memory", "cpus", "container-network", "container-memory", "container-cpus", "disk-reserve", "cache-size", "git-cache-size", "image-max-age", "no-cache", "known-hosts", "insecure-host-key"},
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
		"Paca execution. Every job runs in a Paca VM: a Linux microVM on a Linux host,\n" +
			"a Linux or Windows HCS guest on a Windows host, or a macOS guest on Apple\n" +
			"silicon.\n" +
			"A workflow's image-file: names a PacaFile under .vole/images; the runner\n" +
			"builds it on this host with Paca and caches the local image by definition\n" +
			"digest. Vole stores no images. Network none withholds the VM\n" +
			"network device; network bridge uses the VM's NAT. A job's network policy is\n" +
			"a host-enforced L3/L4 IP/CIDR filter; --policy adds operator layers that a\n" +
			"repository policy cannot widen. Memory and CPU limits become\n" +
			"VM settings. Service containers are not available, so a job that declares one\n" +
			"is refused before it starts. POSIX guest paths are /workspace, /cache and\n" +
			"/run/vole; Windows guest paths are C:\\workspace, C:\\cache and\n" +
			"C:\\run\\vole. Linux guests need Paca's guest kernel and initramfs; amd64 and\n" +
			"arm64 use the built-in direct KVM VMM, while other architectures also need\n" +
			"Cloud Hypervisor. A Linux job fails with a sentence when they are missing.\n" +
			"\n" +
			"Job cache. Each job gets a writable directory at /cache (C:\\cache on\n" +
			"Windows), kept under --dir/cache and reused by later jobs of the same\n" +
			"repository and image. The runner mounts it and sets no variables: a job opts\n" +
			"in by pointing its own at /cache, in the image's env: (for example\n" +
			"GOCACHE=/cache/go-build) or in the step. Namespaces\n" +
			"are per repository, and contributor branches get their own, so one branch\n" +
			"cannot seed another's cache.",
		"Saved checkouts. The first job for a repository clones it once into --dir and\n" +
			"keeps that clone, so a later job clones from disk and only commits it does not\n" +
			"have cross the network. The clone is never mounted into a job: the workflow's\n" +
			"checkout is a copy with its own .git, so a hook or a changed config dies with\n" +
			"the job.",
		"On Windows, `vole service install --role runner ...` registers a VoleRunner\n" +
			"service that runs this command at boot and drains jobs on stop; --log-file\n" +
			"is what a service uses instead of a console. See `vole service -h`.",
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
	// Redirect before building options so the host-key warning also reaches the
	// log file, and leave the file open for main's final error line on exit.
	if path := strings.TrimSpace(f.one("log-file")); path != "" {
		if err := redirectRunnerLog(path); err != nil {
			return err
		}
	}
	opts, err := runnerOptionsFromFlags(f)
	if err != nil {
		return err
	}
	run := func(ctx context.Context) error { return agent.Run(ctx, opts) }
	if handled, err := runnerAsWindowsService(run); handled {
		return err
	}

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

	err = run(ctx)
	close(finished)
	return err
}

// redirectRunnerLog appends runner diagnostics to path, which is what a Windows
// service has instead of a console. The file is created through the secret store
// like every other file the runner owns.
func redirectRunnerLog(path string) error {
	if dir := filepath.Dir(path); dir != "." && dir != string(filepath.Separator) {
		if err := secure.Mkdir(dir); err != nil {
			return err
		}
	}
	w, err := secure.OpenAppend(path)
	if err != nil {
		return err
	}
	os.Stderr = w
	return nil
}

// runnerOptionsFromFlags turns the command line into the agent's options once, so
// a console run and a service run validate and configure the same runner.
func runnerOptionsFromFlags(f *flags) (agent.Options, error) {
	// Checkouts, the job cache, and the spool are written by this process and by
	// the VMs it starts; a restrictive umask keeps them out of the reach of other
	// accounts on a shared machine.
	secure.Restrict()
	var err error
	// One slot is the default, and a slot is a job at a time: --jobs 0 would mean a
	// runner that never works, which is never what somebody meant to type.
	jobs := 1
	if raw := f.one("jobs"); raw != "" {
		jobs, err = strconv.Atoi(raw)
		if err != nil || jobs < 1 {
			return agent.Options{}, usagef("--jobs %q is not a number of jobs (1 or more)", raw)
		}
	}
	cacheMax := int64(0)
	if raw := f.one("cache-size"); raw != "" {
		cacheMax, err = jobcache.ParseSize(raw)
		if err != nil {
			return agent.Options{}, usagef("--cache-size %v", err)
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
			return agent.Options{}, usagef("--git-cache-size %v", err)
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
			return agent.Options{}, usagef("--disk-reserve %v", err)
		}
	}
	// Image storage is owned by Paca, so it is bounded by age rather than by
	// bytes. The default bounds a runner nobody configured; 0 keeps every image,
	// for a machine whose images are managed elsewhere.
	imageMaxAge := 168 * time.Hour
	if raw := f.one("image-max-age"); raw != "" {
		if imageMaxAge, err = time.ParseDuration(strings.TrimSpace(raw)); err != nil || imageMaxAge < 0 {
			return agent.Options{}, usagef("--image-max-age %q is not a duration (use a positive duration, or 0 to keep every image)", raw)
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
	if err := os.Setenv("GIT_SSH_COMMAND", client.GitSSHCommand()); err != nil {
		return agent.Options{}, err
	}

	network := f.one("network")
	if network == "" {
		network = f.one("container-network")
	}
	if network == "" {
		network = "none"
	}
	memory := f.one("memory")
	if memory == "" {
		memory = f.one("container-memory")
	}
	cpus := f.one("cpus")
	if cpus == "" {
		cpus = f.one("container-cpus")
	}
	return agent.Options{
		Remote:           f.one("remote"),
		Dir:              f.one("dir"),
		Repos:            f.all("repos"),
		Labels:           f.all("label"),
		Guests:           f.all("guest"),
		Once:             f.has("once"),
		Jobs:             jobs,
		Executor:         f.one("executor"),
		Network:          network,
		Policies:         append(f.all("policy"), f.all("network-policy")...),
		Version:          buildVersion(),
		Memory:           memory,
		CPUs:             cpus,
		DiskReserve:      diskReserve,
		NoCache:          f.has("no-cache"),
		CacheMaxBytes:    cacheMax,
		GitCacheMaxBytes: gitCacheMax,
		ImageMaxAge:      imageMaxAge,
	}, nil
}

package main

// vole admin gc: sweep the LFS store. It is an operator command, not a timer: running
// it while people push is safe (young objects are spared), but there is no reason
// to schedule one, because the store only grows when somebody pushes objects.

import (
	"fmt"
	"os"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/format"
)

var gcGroup = &group{
	Name:    "gc",
	Parent:  "admin",
	Summary: "drop stored files nothing reaches, and repair the store's links",
	Flags: []flagSpec{
		configFlag(),
		{long: "dry-run", short: "n", boolean: true, desc: "report what would be removed, and remove nothing"},
		{long: "grace", short: "g", arg: "<duration>", desc: "keep objects younger than this (default 1h)"},
	},
	Subs: []subcommand{{
		Synopsis: "admin gc [--dry-run] [--grace <duration>]",
		Flags:    []string{"config", "dry-run", "grace"},
		Notes: []string{
			"Marks LFS objects reachable from any ref in any repository, and from archived\n" +
				"CI logs and published artifacts in the run queue, then removes the rest.\n" +
				"Objects younger than --grace (default 1h) are kept: an upload that has not\n" +
				"been pushed yet is not garbage.",
			"An object is served through a per-repository namespace, so a sweep also\n" +
				"reconciles those links: it links what a repository reaches and unlinks what\n" +
				"it no longer does. That is the repair path for a store whose links are\n" +
				"missing — vole admin gc restores them, and the server does the same once on\n" +
				"first boot after an upgrade.",
			"Local-only: it is not available over --remote.",
		},
	}},
	See: []seeAlso{{"LFS and file locking", "lfs.md#clean-up-unused-objects"}},
}

func cmdGC(args []string) error {
	f, err := parseFlags(args, gcGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(renderHelpText(gcGroup))
		return nil
	}
	if len(f.rest) != 0 {
		return usagef("gc takes no arguments")
	}
	grace := time.Hour
	if v := f.one("grace"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 {
			return usagef("--grace: %q is not a duration", v)
		}
		grace = d
	}
	dryRun := f.has("dry-run")

	cfg, err := config.Load(config.ResolvePath(f.cfgPath))
	if err != nil {
		return err
	}
	// A sweep only needs the directories and the refs; it never reads access rules.
	repos, err := repo.New(cfg.ReposDir(), "", nil).List()
	if err != nil {
		return err
	}
	scan := make([]forge.GCRepo, 0, len(repos))
	for _, m := range repos {
		scan = append(scan, forge.GCRepo{Name: m.Name, Dir: m.Dir})
	}

	// Run artifacts are roots too. The queue is opened only if it exists, so gc
	// works on an instance whose CI has never run. Run objects are attributed to
	// their repository: an object is served through the repository that owns it, so
	// a flat list would keep the bytes and lose the link.
	runOIDs := map[string][]string{}
	if _, err := os.Stat(cfg.InstanceDB()); err == nil {
		rs, err := runs.Open(cfg.InstanceDB())
		if err != nil {
			return fmt.Errorf("open run queue: %w", err)
		}
		defer rs.Close()
		arts, err := rs.ArtifactOIDs()
		if err != nil {
			return fmt.Errorf("list run artifacts: %w", err)
		}
		for repo, oids := range arts {
			runOIDs[repo] = append(runOIDs[repo], oids...)
		}
		covs, err := rs.CoverageOIDs()
		if err != nil {
			return fmt.Errorf("list coverage reports: %w", err)
		}
		for repo, oids := range covs {
			runOIDs[repo] = append(runOIDs[repo], oids...)
		}
	}

	res, err := forge.GC(forge.GCOptions{
		Repos:   scan,
		Store:   lfs.New(cfg.LFSDir(), 0), // no cap: gc reads, it does not accept
		RunOIDs: runOIDs,
		Grace:   grace,
		DryRun:  dryRun,
	})
	if err != nil {
		return err
	}

	verb := "removed"
	if dryRun {
		verb = "would remove"
	}
	fmt.Printf("scanned %d object(s); %d reachable root(s)\n", res.Scanned, res.Marked)
	// Links are the repair signal: a non-zero count means this repository-scoped store was
	// missing them, which is what an instance upgrading from the shared pool looks like.
	if res.Linked > 0 || res.Unlinked > 0 {
		fmt.Printf("linked %d object(s) into their repositories, unlinked %d\n", res.Linked, res.Unlinked)
	}
	fmt.Printf("%s %d object(s), %s\n", verb, res.Swept, format.Bytes(res.SweptB))
	if res.Within > 0 {
		fmt.Printf("kept %d unreferenced object(s) younger than %s\n", res.Within, grace)
	}
	for _, p := range res.Problems {
		fmt.Printf("problem: %s\n", p)
	}
	if len(res.Problems) > 0 {
		return fmt.Errorf("gc finished with %d problem(s)", len(res.Problems))
	}
	return nil
}

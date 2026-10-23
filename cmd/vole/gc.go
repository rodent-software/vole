package main

// vole gc: sweep the LFS store. It is an operator command, not a timer: running
// it while people push is safe (young objects are spared), but there is no reason
// to schedule one, because the store only grows when somebody pushes objects.

import (
	"fmt"
	"os"
	"time"

	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/gc"
	"github.com/rodent-software/vole/internal/lfs"
	"github.com/rodent-software/vole/internal/repo"
	"github.com/rodent-software/vole/internal/runs"
)

const gcUsage = `usage: vole gc [--dry-run] [--grace duration]

Marks LFS objects reachable from any ref in any repository, and from archived CI
logs and published artifacts in the run queue, then removes the rest. Objects younger than --grace
(default 1h) are kept: an upload that has not been pushed yet is not garbage.
`

func cmdGC(args []string) error {
	f, err := parseFlags(args, configFlag(),
		flagSpec{long: "dry-run", short: "n", boolean: true},
		flagSpec{long: "grace", short: "g"},
	)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(gcUsage)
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

	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		return err
	}
	// A sweep only needs the directories and the refs; it never reads access rules.
	repos, err := repo.New(cfg.ReposDir(), "", nil).List()
	if err != nil {
		return err
	}
	dirs := make([]string, 0, len(repos))
	for _, m := range repos {
		dirs = append(dirs, m.Dir)
	}

	// Archived logs are roots too. The queue is opened only if it exists, so gc
	// works on an instance whose CI has never run.
	var runOIDs []string
	if _, err := os.Stat(cfg.RunsDB()); err == nil {
		rs, err := runs.Open(cfg.RunsDB())
		if err != nil {
			return fmt.Errorf("open run queue: %w", err)
		}
		defer rs.Close()
		logs, err := rs.LogOIDs()
		if err != nil {
			return fmt.Errorf("list archived logs: %w", err)
		}
		arts, err := rs.ArtifactOIDs()
		if err != nil {
			return fmt.Errorf("list run artifacts: %w", err)
		}
		runOIDs = append(logs, arts...)
	}

	res, err := gc.Run(gc.Options{
		Repos:   dirs,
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
	fmt.Printf("%s %d object(s), %s\n", verb, res.Swept, humanBytes(res.SweptB))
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

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// Package gc sweeps the LFS store.
//
// The rule the sweep must never break: an object reachable from a live ref is
// kept. That is why nothing here trusts a counter — counters drift after a crash,
// a failed upload or an interrupted push, and a counter that is one too low
// deletes a release artifact. Instead the sweep marks what it can prove is
// reachable, and deletes only what remains.
//
// Two kinds of root:
//
//   - Pointer files in any tree reachable from any ref, in any repository. A
//     pointer names one object by sha256; that is the whole reference.
//   - Objects named by the run queue: archived CI logs and published run
//     artifacts. No git ref reaches them, so a sweep that only marked git would
//     delete every finished log and every build output a run published.
//
// Anything unmarked and younger than the grace period is kept: an upload that
// lands while the sweep is marking is not reachable yet, but is not garbage
// either.
package gc

import (
	"fmt"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/lfs"
)

type Options struct {
	// Repos are bare repository directories.
	Repos []string
	Store *lfs.Store
	// RunOIDs are objects named by the run queue: archived logs and published run
	// artifacts. Neither is reachable from a git ref, so a sweep that only marked
	// git would delete every finished log and every build output a run published.
	RunOIDs []string
	// Grace protects recent objects that a concurrent upload has not made
	// reachable yet.
	Grace  time.Duration
	DryRun bool
	Now    time.Time
}

type Result struct {
	Marked   int
	Swept    int
	SweptB   int64
	Within   int // unmarked but inside the grace period
	Scanned  int
	Left     int64
	Problems []string
}

// Run marks, then sweeps. A repository that cannot be scanned aborts the sweep:
// an unreadable ref means "I do not know what is reachable", and guessing costs
// somebody's data.
func Run(opts Options) (Result, error) {
	var res Result
	if opts.Store == nil {
		return res, fmt.Errorf("gc: no store")
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	marked := map[string]bool{}
	for _, oid := range opts.RunOIDs {
		marked[oid] = true
	}

	for _, dir := range opts.Repos {
		g := gitx.Open(dir)
		blobs, err := g.AllBlobs()
		if err != nil {
			return res, fmt.Errorf("gc: scan %s: %w", dir, err)
		}
		for sha, size := range blobs {
			if size > lfs.MaxPointerBytes {
				continue // too big to be a pointer
			}
			head, err := g.BlobPrefix(sha, int(lfs.MaxPointerBytes))
			if err != nil {
				return res, fmt.Errorf("gc: read %s in %s: %w", sha, dir, err)
			}
			p, ok := lfs.ParsePointer(head)
			if !ok {
				continue
			}
			marked[p.OID] = true
		}
	}
	res.Marked = len(marked)

	err := opts.Store.Walk(func(oid string, size int64) error {
		res.Scanned++
		res.Left += size
		if marked[oid] {
			return nil
		}
		age, err := opts.Store.StoredAt(oid)
		if err != nil {
			res.Problems = append(res.Problems, fmt.Sprintf("%s: %v", oid, err))
			return nil
		}
		if opts.Now.Sub(age) < opts.Grace {
			res.Within++
			return nil
		}
		if opts.DryRun {
			res.Swept++
			res.SweptB += size
			return nil
		}
		if err := opts.Store.Remove(oid); err != nil {
			res.Problems = append(res.Problems, fmt.Sprintf("%s: %v", oid, err))
			return nil
		}
		res.Swept++
		res.SweptB += size
		return nil
	})
	if err != nil {
		return res, fmt.Errorf("gc: sweep: %w", err)
	}
	return res, nil
}

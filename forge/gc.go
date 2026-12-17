// GC sweeps the LFS store.
//
// The rule the sweep must never break: an object reachable from a live ref is kept. That
// is why nothing here trusts a counter — counters drift after a crash, a failed upload or
// an interrupted push, and a counter that is one too low deletes a release artifact.
// Instead the sweep marks what it can prove is reachable, and deletes only what remains.
//
// Two kinds of root:
//
//   - Pointer files in any tree reachable from any ref, in any repository. A pointer
//     names one object by sha256; that is the whole reference.
//   - Objects named by the run queue: archived CI logs and published run artifacts. No
//     git ref reaches them, so a sweep that only marked git would delete every finished
//     log and every build output a run published.
//
// Reachability is per repository, because an object is served through the repository that
// owns it: the same bytes may be linked into two namespaces, and one repository dropping
// its pointer must not remove the other's link. So the sweep does three things in order —
// link what is reachable into the repository that reaches it, unlink what that repository
// no longer reaches, and finally drop pool objects that no namespace refers to any more.
// The middle step is what makes this pass the repair for a store that predates scoping,
// or one whose namespace was deleted: nothing else creates the links.
//
// Anything unmarked and younger than the grace period is kept: an upload that lands while
// the sweep is marking is not reachable yet, but is not garbage either.
package forge

import (
	"fmt"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
)

// Repo is one repository to scan: the name its objects are served under, and the bare
// directory to read refs from.
type GCRepo struct {
	Name string
	Dir  string
}

type GCOptions struct {
	Repos []GCRepo
	Store *lfs.Store
	// RunOIDs are objects named by the run queue, per repository: published run
	// artifacts and raw coverage reports. They are not reachable from a git ref, so a
	// sweep that only marked git would delete every build output and report a run
	// published. Logs are files under the instance's log directory and are not part
	// of this pool.
	RunOIDs map[string][]string
	// Grace protects recent objects that a concurrent upload has not made reachable yet.
	Grace  time.Duration
	DryRun bool
	// LinkOnly creates the missing links and deletes nothing. It is what an instance
	// upgrading onto repository-scoped storage runs once, and it is the safe half of
	// this package: it can only make more objects reachable.
	LinkOnly bool
	Now      time.Time
}

type GCResult struct {
	Marked   int
	Linked   int // links created, which is repair work when it is not zero
	Unlinked int
	Swept    int
	SweptB   int64
	Within   int // unmarked but inside the grace period
	Scanned  int
	Left     int64
	Problems []string
}

// Run marks, links, unlinks, then sweeps. A repository that cannot be scanned aborts the
// sweep: an unreadable ref means "I do not know what is reachable", and guessing costs
// somebody's data.
func GC(opts GCOptions) (GCResult, error) {
	var res GCResult
	if opts.Store == nil {
		return res, fmt.Errorf("gc: no store")
	}
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}

	// Two sets: one per repository, for the links that make an object fetchable, and the
	// union, which is what decides whether the pool may forget the bytes.
	reachable := make(map[string]map[string]bool, len(opts.Repos))
	all := map[string]bool{}
	for _, repo := range opts.Repos {
		g := git.Open(repo.Dir)
		blobs, err := g.AllBlobs()
		if err != nil {
			return res, fmt.Errorf("gc: scan %s: %w", repo.Dir, err)
		}
		set := map[string]bool{}
		for _, oid := range opts.RunOIDs[repo.Name] {
			set[oid] = true
		}
		for sha, size := range blobs {
			if size > lfs.MaxPointerBytes {
				continue // too big to be a pointer
			}
			head, err := g.BlobPrefix(sha, int(lfs.MaxPointerBytes))
			if err != nil {
				return res, fmt.Errorf("gc: read %s in %s: %w", sha, repo.Dir, err)
			}
			p, ok := lfs.ParsePointer(head)
			if !ok {
				continue
			}
			set[p.OID] = true
		}
		reachable[repo.Name] = set
		for oid := range set {
			all[oid] = true
		}
	}
	// A run's objects belong to a repository that may not exist any more; those are
	// still marked, so the sweep does not delete bytes a row still names.
	for _, oids := range opts.RunOIDs {
		for _, oid := range oids {
			all[oid] = true
		}
	}
	res.Marked = len(all)

	// Link what each repository can reach, and (unless this is a repair-only pass)
	// unlink what it cannot. Grace applies to the unlink exactly as it does to the sweep:
	// a link created by an upload whose push has not landed yet is not garbage.
	for _, repo := range opts.Repos {
		set := reachable[repo.Name]
		for oid := range set {
			if opts.Store.Has(repo.Name, oid) {
				continue
			}
			res.Linked++
			if opts.DryRun {
				continue
			}
			if err := opts.Store.Link(repo.Name, oid); err != nil {
				res.Problems = append(res.Problems, fmt.Sprintf("%s: link %s: %v", repo.Name, oid, err))
			}
		}
		if opts.LinkOnly {
			continue
		}
		err := opts.Store.RepoWalk(repo.Name, func(oid string, size int64) error {
			if set[oid] {
				return nil
			}
			age, err := opts.Store.StoredAt(repo.Name, oid)
			if err != nil {
				res.Problems = append(res.Problems, fmt.Sprintf("%s: %s: %v", repo.Name, oid, err))
				return nil
			}
			if opts.Now.Sub(age) < opts.Grace {
				// Counted once, by the pool sweep: an object kept by grace here is kept
				// there too unless another repository still reaches it.
				return nil
			}
			res.Unlinked++
			if opts.DryRun {
				return nil
			}
			if err := opts.Store.Unlink(repo.Name, oid); err != nil {
				res.Problems = append(res.Problems, fmt.Sprintf("%s: unlink %s: %v", repo.Name, oid, err))
			}
			return nil
		})
		if err != nil {
			return res, fmt.Errorf("gc: reconcile links for %s: %w", repo.Name, err)
		}
	}
	if opts.LinkOnly {
		return res, nil
	}

	// Finally the pool: an object no repository reaches, and that nothing refers to any
	// more, is the only thing that may be deleted.
	err := opts.Store.Walk(func(oid string, size int64) error {
		res.Scanned++
		res.Left += size
		if all[oid] {
			return nil
		}
		age, err := opts.Store.PoolStoredAt(oid)
		if err != nil {
			res.Problems = append(res.Problems, fmt.Sprintf("%s: %v", oid, err))
			return nil
		}
		if opts.Now.Sub(age) < opts.Grace {
			res.Within++
			return nil
		}
		if !opts.DryRun {
			if err := opts.Store.Remove(oid); err != nil {
				res.Problems = append(res.Problems, fmt.Sprintf("%s: %v", oid, err))
				return nil
			}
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

// Link is the repair pass: it creates the links a repository is missing and deletes
// nothing. An instance that predates repository-scoped storage runs it once so its
// existing objects become fetchable again; so does a namespace somebody deleted.
func GCLink(opts GCOptions) (GCResult, error) {
	opts.LinkOnly = true
	opts.DryRun = false
	return GC(opts)
}

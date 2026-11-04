package agent

// The runner keeps a trusted clone of every repository it builds at <dir>/<repo>,
// so a later job clones from disk and only the new commits cross the network. This
// file bounds that cache.
//
// Two operations, because they cost different things. Repacking one clone drops
// what no job can reach any more — the temporary refs a killed runner left behind,
// the reflogs that keep force-pushed history alive, and the objects only those
// held — and costs CPU. Deleting a clone costs the next job a full download, so it
// is the last resort, and whole clones are the only unit: half a clone is a job
// that fails in the middle of a fetch.
//
// Both take the repository's lock. A clone is a shared object store: a repack that
// prunes while another process is cloning from it, or a deletion that lands under a
// running job's feet, is data loss rather than a slow build. The lock is per
// repository, so two runners sharing a --dir still work in parallel on different
// repositories, and the only thing that waits is the same repository's next job.

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/rodent-software/vole/internal/format"
)

// DefaultGitCacheBytes caps the saved checkouts when a runner's operator says
// nothing. It is larger than the job cache because a clone only grows by history:
// a runner serving a handful of repositories should never reach it, and the cost
// of being wrong is one download.
const DefaultGitCacheBytes int64 = 10 << 30

const (
	// lastUsedStamp records when a job last built from a clone. The directory's
	// mtime cannot stand in: git writes into .git, and a job that fetched nothing
	// still used the cache.
	lastUsedStamp = ".vole-last-used"
	// repackStamp records when a clone was last repacked, so a repository under
	// pressure is not repacked after every job.
	repackStamp = ".vole-last-repack"
	// repackInterval is the shortest gap between two repacks of the same clone.
	repackInterval = 6 * time.Hour
	// repackShare is the fraction of the cap one repository may hold before
	// repacking it is worth the CPU: below it there is no pressure to relieve.
	repackShare = 4
)

// lockCache takes the repository's exclusive lock and returns the release
// function. A process that dies holding it releases it; the file itself is never
// removed, because removing a lock file races with the next process opening it.
func lockCache(cache, repo string) (func(), error) {
	f, err := openCacheLock(cache, repo)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("lock the saved checkout of %s: %w", repo, err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

// tryLockCache is lockCache for a caller that can leave the work for later: a
// clone another process is using must not be deleted or repacked underneath it,
// and that process's job is more important than this one's tidying.
func tryLockCache(cache, repo string) (func(), bool) {
	f, err := openCacheLock(cache, repo)
	if err != nil {
		return nil, false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, false
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true
}

func openCacheLock(cache, repo string) (*os.File, error) {
	dir := filepath.Join(cache, ".locks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, repo+".lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open the lock for the saved checkout of %s: %w", repo, err)
	}
	return f, nil
}

// trustCache marks a clone that prepareWorktree finished, and records the job that
// used it. The marker is what makes a clone trusted; the stamp is what makes it
// evictable in the right order.
func touchCache(cacheDir string) error {
	if err := os.WriteFile(filepath.Join(cacheDir, cacheMarker), []byte("1\n"), 0o644); err != nil {
		return fmt.Errorf("mark the trusted cache: %w", err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, lastUsedStamp), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return fmt.Errorf("record the use of the trusted cache: %w", err)
	}
	return nil
}

// savedCheckout is one repository's clone under --dir.
type savedCheckout struct {
	repo string
	path string
	size int64
	used time.Time
}

// savedCheckouts lists the clones a runner may reclaim. A directory without the
// marker is not trusted and not this file's business: prepareWorktree rebuilds it
// on the next job.
func savedCheckouts(cache string) []savedCheckout {
	entries, err := os.ReadDir(cache)
	if err != nil {
		return nil
	}
	var out []savedCheckout
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// The job cache, the job trees and the locks live in the same directory and
		// are bounded or removed elsewhere.
		switch e.Name() {
		case "cache", "jobs", ".locks":
			continue
		}
		dir := filepath.Join(cache, e.Name())
		if !exists(filepath.Join(dir, ".git")) || !exists(filepath.Join(dir, cacheMarker)) {
			continue
		}
		out = append(out, savedCheckout{
			repo: e.Name(),
			path: dir,
			size: dirSize(dir),
			used: stampTime(dir, lastUsedStamp),
		})
	}
	return out
}

// maintainTrustedCaches keeps the saved checkouts under cache within maxBytes. The
// active repository is the one the next job will build from, so it is never
// deleted. A maxBytes of zero keeps every clone: the operator asked for disk to be
// spent on downloads saved.
//
// It runs between jobs, and a failure is reported and ignored: a runner that
// cannot tidy its disk is still a runner that can build.
func maintainTrustedCaches(cache string, maxBytes int64, active string) {
	if maxBytes <= 0 {
		return
	}
	all := savedCheckouts(cache)
	if len(all) == 0 {
		return
	}
	var total int64
	for _, c := range all {
		total += c.size
	}
	share := maxBytes / repackShare
	if share < 1 {
		share = 1
	}

	// Repack under pressure first: it is the only way to free space without
	// costing the next job a download. Biggest first, so the clone that is most of
	// the cache is dealt with before smaller ones are deleted to make room for it.
	bySize := append([]savedCheckout(nil), all...)
	sort.Slice(bySize, func(i, j int) bool { return bySize[i].size > bySize[j].size })
	for _, c := range bySize {
		overCap := total > maxBytes
		if !overCap && c.size <= share {
			continue
		}
		// A repository over its share is repacked at most every repackInterval. When
		// the whole cache is over the cap it is worth doing now: the alternative is
		// deleting a clone a repack might have kept.
		if !overCap && !dueForRepack(c.path) {
			continue
		}
		freed, err := repackSavedCheckout(cache, c.repo)
		if err != nil {
			fmt.Fprintf(os.Stderr, "vole runner: could not repack the saved checkout of %s: %v\n", c.repo, err)
			continue
		}
		total -= freed
		if freed > 0 {
			fmt.Fprintf(os.Stderr, "vole runner: repacked the saved checkout of %s, freeing %s\n",
				c.repo, format.Bytes(freed))
		}
	}
	if total <= maxBytes {
		return
	}

	// Still over the cap. Delete the clones nobody has built from in the longest
	// time, oldest first, and pass over one another process is using: its job is
	// the one that would suffer.
	sort.Slice(all, func(i, j int) bool { return all[i].used.Before(all[j].used) })
	for _, c := range all {
		if total <= maxBytes {
			return
		}
		if c.repo == active {
			continue
		}
		freed, ok := deleteSavedCheckout(cache, c.repo)
		if !ok {
			continue
		}
		total -= freed
		fmt.Fprintf(os.Stderr, "vole runner: deleted the saved checkout of %s to stay within the cap, freeing %s\n",
			c.repo, format.Bytes(freed))
	}
}

// repackSavedCheckout drops everything in one clone that no branch or tag can
// reach. Branch tips and tags stay, because they are what turns the next job into
// a delta fetch.
func repackSavedCheckout(cache, repo string) (int64, error) {
	unlock, ok := tryLockCache(cache, repo)
	if !ok {
		// Another process is using the clone right now. The space can wait for the
		// next job rather than stalling this one.
		return 0, nil
	}
	defer unlock()

	dir := filepath.Join(cache, repo)
	before := dirSize(dir)
	if err := clearJobRefs(dir); err != nil {
		return 0, err
	}
	// The cache is not a safety net: nobody recovers work from it, and a reflog for
	// refs/remotes/origin/* is exactly what keeps a force-pushed-away history
	// alive. Expire both kinds at once and let gc prune what that leaves.
	for _, c := range [][2]string{
		{"gc.reflogExpire", "now"},
		{"gc.reflogExpireUnreachable", "now"},
		{"gc.pruneExpire", "now"},
	} {
		if out, err := gitCache(dir, "config", c[0], c[1]); err != nil {
			return 0, fmt.Errorf("git config %s: %v: %s", c[0], err, strings.TrimSpace(out))
		}
	}
	if out, err := gitCache(dir, "gc", "--quiet", "--prune=now"); err != nil {
		return 0, fmt.Errorf("git gc: %v: %s", err, strings.TrimSpace(out))
	}
	if err := os.WriteFile(filepath.Join(dir, repackStamp), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		return 0, fmt.Errorf("record the repack: %w", err)
	}
	// A repack packs what is left, and on a small clone the new pack is bigger than
	// the loose objects it removed. Report only what was actually freed, so the
	// caller does not subtract a saving that did not happen.
	after := dirSize(dir)
	if after > before {
		return 0, nil
	}
	return before - after, nil
}

// clearJobRefs removes the temporary refs prepareWorktree adds for a commit that is
// not on a branch. A killed runner leaves them, and they pin that commit forever.
// The lock is what makes this safe: a live job's ref is added under the same lock,
// so a running job's commit is never the one deleted here.
func clearJobRefs(dir string) error {
	out, err := gitCache(dir, "for-each-ref", "--format=%(refname)", "refs/vole/jobs")
	if err != nil {
		return fmt.Errorf("git for-each-ref: %v: %s", err, strings.TrimSpace(out))
	}
	for _, ref := range strings.Fields(out) {
		if out, err := gitCache(dir, "update-ref", "-d", ref); err != nil {
			return fmt.Errorf("git update-ref -d %s: %v: %s", ref, err, strings.TrimSpace(out))
		}
	}
	return nil
}

// deleteSavedCheckout removes one clone and reports what it freed. It declines when
// another process holds the lock, because that process is building from it.
func deleteSavedCheckout(cache, repo string) (int64, bool) {
	unlock, ok := tryLockCache(cache, repo)
	if !ok {
		return 0, false
	}
	defer unlock()
	dir := filepath.Join(cache, repo)
	freed := dirSize(dir)
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: could not delete the saved checkout of %s: %v\n", repo, err)
		return 0, false
	}
	return freed, true
}

func dueForRepack(dir string) bool {
	return time.Since(stampTime(dir, repackStamp)) >= repackInterval
}

func stampTime(dir, name string) time.Time {
	info, err := os.Stat(filepath.Join(dir, name))
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func gitCache(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

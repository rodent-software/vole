package agent

// A job gets a disposable checkout, and the runner keeps a trusted clone beside it.
//
// The workflow may edit anything in the job tree, including its .git directory, so
// the host must never run Git from that tree after the steps finish. The record and
// site pushes use the trusted cache, which is never mounted into the container. The
// job tree is a clone of that cache with its own .git, so builds that use Git history
// still work, and a poisoned hook dies with the job.
//
// The cache is what saves the network: it is fetched once and then kept, so a later
// job for the same revision is a local copy and nothing more. Bounding it, and
// reclaiming what no job can reach, is gitcache.go.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/client"
)

// cacheMarker says the cache was created by a runner that never gave the job
// access to it. A cache without the marker predates disposable job trees and may
// have hooks or config written by a workflow, so it is rebuilt instead of trusted.
const cacheMarker = ".vole-trusted-cache"

type checkout struct {
	// Work is the disposable tree the steps run in and the container mounts. It is
	// removed when the job ends.
	Work string
	// GitDir is the trusted cache's git directory. It is used only by the runner
	// process, never mounted into the job, and survives between jobs.
	GitDir string
	// Cache and Repo name the trusted cache the job may write to after its steps:
	// the site and the release pointers are pushed from it, so those writes take
	// its lock. See lockCache.
	Cache string
	Repo  string
}

func (c checkout) cleanup() {
	_ = os.RemoveAll(c.Work)
}

// lock takes the trusted cache's lock for the writes a job makes after its steps.
// The cache is shared with every other runner process using the same --dir, and
// those writes add objects and move refs; a repack or a deletion in another process
// must not run underneath them.
func (c checkout) lock() (func(), error) {
	return lockCache(c.Cache, c.Repo)
}

// cleanupJobTrees removes job trees left by a crashed runner. It is age-based so a
// second runner sharing the same --dir cannot delete work another process is using.
func cleanupJobTrees(cache string) {
	root := filepath.Join(cache, "jobs")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err == nil && info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}

// prepareWorktree fetches the exact commit into the trusted cache, then makes a
// disposable clone for the job. The cache is updated but never checked out for the
// job; its .git is what a release push uses.
//
// The whole preparation holds the repository's lock. It fetches into the clone and
// then copies out of it, so a repack or a deletion in another runner process — which
// take the same lock — cannot pull the object store out from under the copy. The
// lock is per repository, so jobs for different repositories never wait for each
// other.
func prepareWorktree(remote, cache, repo, sha, runID string, attempt int) (checkout, error) {
	cloneURL, err := client.RepoURL(remote, repo)
	if err != nil {
		return checkout{}, err
	}
	cacheDir := filepath.Join(cache, repo)

	unlock, err := lockCache(cache, repo)
	if err != nil {
		return checkout{}, err
	}
	defer unlock()

	_, gitErr := os.Stat(filepath.Join(cacheDir, ".git"))
	_, markerErr := os.Stat(filepath.Join(cacheDir, cacheMarker))
	if gitErr != nil || markerErr != nil {
		if err := os.RemoveAll(cacheDir); err != nil {
			return checkout{}, err
		}
		if err := os.MkdirAll(filepath.Dir(cacheDir), 0o755); err != nil {
			return checkout{}, err
		}
		// Nothing reads the cache's working tree: the record and the site are
		// written with plumbing, and the job gets a clone of its own. Checking it out
		// would only spend the disk, twice.
		cmd := exec.Command("git", "clone", "--quiet", "--no-checkout", cloneURL, cacheDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			return checkout{}, fmt.Errorf("git clone: %w: %s", err, out)
		}
	} else {
		// The cache outlives the runner's arguments. When --remote changes — a new
		// port, a new host, or the sshd front door replacing Vole's own listener —
		// this checkout still has the old origin, and every fetch fails against an
		// address that is not there any more. Point it at what this runner was told
		// to use, every time, so the cache follows the argument rather than the day
		// it was created.
		if out, err := exec.Command("git", "-C", cacheDir, "remote", "set-url", "origin", cloneURL).CombinedOutput(); err != nil {
			return checkout{}, fmt.Errorf("git remote set-url: %w: %s", err, out)
		}
		// The branch fetch is the delta and nothing else: the history the cache holds
		// is already here. It is not skipped when the revision is cached, because a
		// job's checkout carries these refs as origin/*, and a step that compares
		// against origin/main must see the branch as it is now, not as it was the last
		// time this cache fetched.
		cmd := exec.Command("git", "-C", cacheDir, "fetch", "--quiet", "--prune", "--tags",
			"origin", "+refs/heads/*:refs/remotes/origin/*")
		if out, err := cmd.CombinedOutput(); err != nil {
			return checkout{}, fmt.Errorf("git fetch: %w: %s", err, out)
		}
	}
	if err := touchCache(cacheDir); err != nil {
		return checkout{}, err
	}

	if !hasCommit(cacheDir, sha) {
		cmd := exec.Command("git", "-C", cacheDir, "fetch", "--quiet", "origin", sha)
		if out, err := cmd.CombinedOutput(); err != nil {
			return checkout{}, fmt.Errorf("git fetch %s: %w: %s", sha, err, out)
		}
	}
	if !hasCommit(cacheDir, sha) {
		return checkout{}, fmt.Errorf("the cache does not have commit %s after fetching it", sha)
	}
	// A commit fetched by id may not be on a branch, and a local clone only copies
	// reachable objects. A temporary ref makes it reachable for the job clone; the
	// ref lives in the trusted cache and is removed before the job runs.
	jobRef := "refs/vole/jobs/" + runID + "-" + strconv.Itoa(attempt)
	if out, err := exec.Command("git", "-C", cacheDir, "update-ref", jobRef, sha).CombinedOutput(); err != nil {
		return checkout{}, fmt.Errorf("git update-ref %s: %w: %s", jobRef, err, out)
	}
	defer func() {
		_ = exec.Command("git", "-C", cacheDir, "update-ref", "-d", jobRef).Run()
	}()

	gitDir, err := client.GitDirOf(cacheDir)
	if err != nil {
		return checkout{}, err
	}

	jobDir := filepath.Join(cache, "jobs", repo, runID+"-"+strconv.Itoa(attempt))
	if err := os.MkdirAll(filepath.Dir(jobDir), 0o755); err != nil {
		return checkout{}, err
	}
	if err := os.RemoveAll(jobDir); err != nil {
		return checkout{}, err
	}
	cmd := exec.Command("git", "clone", "--quiet", "--no-hardlinks", cacheDir, jobDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		return checkout{}, fmt.Errorf("git clone the job tree: %w: %s", err, out)
	}
	// The local clone may not carry a commit that is not on a branch. Fetch the
	// temporary ref from the cache before pointing origin at the server, which the
	// job cannot reach without the runner's key.
	if !hasCommit(jobDir, sha) {
		cmd := exec.Command("git", "-C", jobDir, "fetch", "--quiet", "origin", jobRef)
		if out, err := cmd.CombinedOutput(); err != nil {
			_ = os.RemoveAll(jobDir)
			return checkout{}, fmt.Errorf("git fetch the job tree: %w: %s", err, out)
		}
	}
	_ = exec.Command("git", "-C", jobDir, "remote", "set-url", "origin", cloneURL).Run()

	for _, args := range [][]string{
		{"checkout", "--quiet", "--force", "--detach", sha},
		{"clean", "-qffdx"},
	} {
		cmd := exec.Command("git", append([]string{"-C", jobDir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			_ = os.RemoveAll(jobDir)
			return checkout{}, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, out)
		}
	}
	return checkout{Work: jobDir, GitDir: gitDir, Cache: cache, Repo: repo}, nil
}

func hasCommit(dir, sha string) bool {
	return exec.Command("git", "-C", dir, "cat-file", "-e", sha+"^{commit}").Run() == nil
}

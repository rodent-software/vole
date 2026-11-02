package git

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Writers of one ref are serialized inside one repository.
//
// CommitFiles reads the branch, decides, and moves the ref with a compare-and-swap.
// That is correct on its own, but under load every writer reads a tree it is about
// to lose and pays for the read again: measured on a 2,000-file branch, a write
// needed one attempt alone and 21 with 32 writers, and the retries were then most
// of the work. Holding this lock across the read-modify-write turns that race into
// a queue, so the compare-and-swap is left for writers that went around the lock —
// an admin push, a hand-run `git update-ref`, or a second host.
//
// The lock is a file in the git directory held with flock(2), so it covers the
// server, the post-receive hook (which is its own process), and a CLI on the same
// host. The kernel releases it when the process exits, so a writer that is killed
// mid-commit does not leave the branch waiting behind a lock nobody holds. It is
// advisory and per-ref: nothing else in the repository reads it, and a writer that
// takes the lock still competes correctly with one that does not.
func (r *Repo) lockWrites(ref string) (func(), error) {
	path := filepath.Join(r.gitDir(), "vole-write-"+lockName(ref)+".lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", ref, err)
	}
	release, err := lockFile(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", ref, err)
	}
	return func() {
		release()
		_ = f.Close()
	}, nil
}

// lockName turns a ref into one file name: refs/heads/vole becomes
// refs-heads-vole. Anything that is not plainly a name becomes a dash, so a ref can
// never be read as a path.
func lockName(ref string) string {
	var b strings.Builder
	for _, c := range ref {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteRune(c)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// gitDir is the directory git keeps this repository's own files in: the directory
// itself for a bare repository, .git for a clone with a worktree. RefCommit takes
// the same view of Dir, and the lock file belongs beside the refs it guards.
//
// It answers from the filesystem because a write already starts several git
// processes and the lock has to be taken before the first of them. The process is
// a fallback for the layouts a directory check cannot recognise.
func (r *Repo) gitDir() string {
	if isGitDir(r.Dir) {
		return r.Dir
	}
	dot := filepath.Join(r.Dir, ".git")
	if isGitDir(dot) {
		return dot
	}
	// A linked worktree or a submodule keeps a .git file that names the real
	// directory instead of being one.
	if data, err := os.ReadFile(dot); err == nil {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir:"); ok {
			dir := strings.TrimSpace(rest)
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(r.Dir, dir)
			}
			if isGitDir(dir) {
				return dir
			}
		}
	}
	if out, _, err := r.run(nil, "rev-parse", "--absolute-git-dir"); err == nil {
		if dir := strings.TrimSpace(string(out)); dir != "" {
			return dir
		}
	}
	return r.Dir
}

func isGitDir(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, "objects"))
	return err == nil
}

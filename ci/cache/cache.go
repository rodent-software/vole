// Package cache keeps the directories a job reuses between runs: downloaded
// dependencies and compiled output that are expensive to recreate.
//
// The runner owns the directory, namespaces it, and caps it. It does not decide
// what a cache is: it mounts one directory at Mount and sets no variable that
// points at it. Which tool uses it — and therefore whether a job shares state with
// the job before it — is the repository's decision, expressed in the image's
// `env:` or in the step itself. A runner that guessed would be making a claim
// about a toolchain it does not test, and a job that wants no shared state would
// have to defend against a default it never asked for.
//
// Each job sees exactly one directory. Namespaces are whole directories so
// eviction never leaves half a module cache behind: a namespace is either there or
// it is not. A job holds its namespace while it runs and eviction takes the same
// lock, so a build is never reading a tree the runner is deleting: the trimmer
// passes over what is in use and takes it on a later pass.
package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Mount is where the runner mounts a job's namespace inside the container. It is
// fixed rather than configurable because the variables below name subdirectories
// of it, and those are what the tools actually read.
const Mount = "/cache"

// DefaultBytes is the cap a runner uses when none is configured. Twenty
// gigabytes keeps Go build and module caches across image changes for a project
// this size, instead of evicting them and making the next job cold.
const DefaultBytes int64 = 20 << 30

// Namespace is the directory one job's cache lives in. The parts are ordered so
// that the two things worth separating are separated first: a repository never
// sees another repository's cache, and an untrusted contributor branch never sees
// the cache a protected branch builds into.
func Namespace(root, repo, trust, image string) string {
	return filepath.Join(root, segment(repo), segment(trust), segment(image))
}

// ImageKey names the environment a cache was built for. A definition is keyed by
// its digest, so changing it starts a new cache; an image reference is keyed by
// the reference plus a short hash, so two references cannot collide after
// sanitising.
func ImageKey(imageSHA, imageRef string) string {
	if imageSHA != "" {
		sha := imageSHA
		if len(sha) > 16 {
			sha = sha[:16]
		}
		return "file-" + segment(sha)
	}
	sum := sha256.Sum256([]byte(imageRef))
	name := imageRef
	if len(name) > 48 {
		name = name[:48]
	}
	return "ref-" + segment(name) + "-" + hex.EncodeToString(sum[:4])
}

// The namespace locks. A job holds its namespace for as long as a container may be
// inside it, and eviction takes the same lock, so either a tree is not in use or it
// is one eviction cannot have.
//
// The lock files live under <root>/.locks, mirroring the namespace, rather than
// beside or inside it. Inside would mean removing a namespace removes the lock its
// holder is using; a sibling directory would sit in the cache tree, where a sweep
// walking it could mistake bookkeeping for a cache and where a `--no-cache` run
// would look like it had left something behind. A lock file is never deleted for
// the same reason gitcache's are not: removing it races with the next holder
// opening it, and a dead process releases the kernel lock when its descriptors
// close.
func lockPath(root, ns string) (string, error) {
	rel, err := filepath.Rel(root, ns)
	if err != nil {
		return "", fmt.Errorf("lock %s: it is not under %s: %w", ns, root, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("lock %s: it is not under %s", ns, root)
	}
	return filepath.Join(root, ".locks", rel+".lock"), nil
}

// Lock shares the namespace with any other job that has it. Two jobs of the same
// repository, trust and image may run at once — their tool caches are built for
// that — and what they cannot survive is the tree being deleted underneath them.
func Lock(root, ns string) (func(), error) {
	release, _, err := holdNamespace(root, ns, false, true)
	return release, err
}

// LockExclusive owns the namespace, waiting for any job already inside it. A runner
// that does not reuse its cache takes this because it empties the namespace when
// the job ends, and that must not land on somebody else's build.
func LockExclusive(root, ns string) (func(), error) {
	release, _, err := holdNamespace(root, ns, true, true)
	return release, err
}

// TryLockExclusive takes the namespace exclusively or reports false when a job has
// it. Eviction uses this: a namespace in use is left for a later pass rather than
// waited on, and a lock file that cannot be opened is treated the same way, because
// skipping a deletion is always the safe answer.
func TryLockExclusive(root, ns string) (func(), bool) {
	release, held, err := holdNamespace(root, ns, true, false)
	if err != nil || !held {
		return nil, false
	}
	return release, true
}

func holdNamespace(root, ns string, exclusive, wait bool) (func(), bool, error) {
	path, err := lockPath(root, ns)
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, fmt.Errorf("prepare the lock for %s: %w", ns, err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, false, fmt.Errorf("open the lock for %s: %w", ns, err)
	}
	unlock, held, err := lockFile(f, exclusive, wait)
	if err != nil || !held {
		_ = f.Close()
		return nil, false, err
	}
	var once sync.Once
	return func() { once.Do(func() { unlock(); _ = f.Close() }) }, true, nil
}

// Trim deletes whole namespaces, least recently written first, until root holds at
// most maxBytes. It returns how many bytes it removed. A namespace that cannot be
// removed, or that a job has mounted, is skipped rather than leaving the cache in an
// unknown state; a skipped namespace still counts against the cap, so the next pass
// finds it again.
//
// "Written" is a file: see measure. Namespaces that were written at the same
// instant are ordered by path, so two caches of the same age always go in the same
// order rather than whichever one a sort happened to move first.
//
// Whole namespaces rather than files: a Go module cache with one file missing is
// worse than no Go module cache, because the failure is a checksum error deep in a
// build rather than a download.
func Trim(root string, maxBytes int64) (int64, error) {
	if maxBytes <= 0 {
		return 0, nil
	}
	type namespace struct {
		path   string
		size   int64
		newest time.Time
	}
	var all []namespace
	var total int64
	for _, repo := range dirs(root) {
		for _, trust := range dirs(repo) {
			for _, image := range dirs(trust) {
				size, newest := measure(image)
				all = append(all, namespace{image, size, newest})
				total += size
			}
		}
	}
	if total <= maxBytes {
		return 0, nil
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].newest.Equal(all[j].newest) {
			return all[i].path < all[j].path
		}
		return all[i].newest.Before(all[j].newest)
	})

	var removed int64
	for _, ns := range all {
		if total-removed <= maxBytes {
			break
		}
		release, held := TryLockExclusive(root, ns.path)
		if !held {
			continue // a job has it mounted; the next pass can have it
		}
		err := forceRemoveAll(ns.path)
		release()
		if err != nil {
			continue
		}
		removed += ns.size
	}
	return removed, nil
}

// Clear removes every namespace under root. It is for a runner that does not reuse
// the cache: the directory still has to be mounted, because an image may point at
// it, but nothing from a previous job should be there. A namespace a job has
// mounted is skipped, so a second runner process sharing this --dir is not emptied
// under its own build.
func Clear(root string) error {
	var first error
	for _, repo := range dirs(root) {
		for _, trust := range dirs(repo) {
			for _, image := range dirs(trust) {
				release, held := TryLockExclusive(root, image)
				if !held {
					continue // a job has it mounted, or the lock cannot be opened
				}
				err := forceRemoveAll(image)
				release()
				if err != nil && first == nil {
					first = err
				}
			}
		}
	}
	return first
}

// ParseSize reads a size such as "512M", "5GiB", or a plain byte count. Suffixes
// are binary, which is what people mean when they type 5G for a cache.
func ParseSize(s string) (int64, error) {
	text := strings.ToUpper(strings.TrimSpace(s))
	if text == "" {
		return 0, fmt.Errorf("a size is required")
	}
	mult := int64(1)
	for _, suffix := range []struct {
		text string
		mult int64
	}{
		{"KIB", 1 << 10}, {"MIB", 1 << 20}, {"GIB", 1 << 30}, {"TIB", 1 << 40},
		{"KB", 1 << 10}, {"MB", 1 << 20}, {"GB", 1 << 30}, {"TB", 1 << 40},
		{"K", 1 << 10}, {"M", 1 << 20}, {"G", 1 << 30}, {"T", 1 << 40},
		{"B", 1},
	} {
		if strings.HasSuffix(text, suffix.text) {
			mult = suffix.mult
			text = strings.TrimSpace(strings.TrimSuffix(text, suffix.text))
			break
		}
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%q is not a positive size", s)
	}
	if n > (1<<62)/mult {
		return 0, fmt.Errorf("%q is too large", s)
	}
	return n * mult, nil
}

// dirs lists the subdirectories of p, ignoring anything that cannot be read. A
// cache is best-effort: a permission problem there must not fail a job. Hidden
// directories are skipped because the runner keeps its lock files under .locks, and
// bookkeeping must never be measured or evicted as if it were a cache. Namespace
// parts never start with a dot: segment strips them.
func dirs(p string) []string {
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join(p, e.Name()))
		}
	}
	return out
}

// measure returns a namespace's size and when it was last written. Only files
// count as writes: a directory's mtime moves when a tree is unpacked, so counting
// it would age a namespace by the act of extracting it rather than by the work it
// holds — and two namespaces created in the same breath would tie, after which the
// eviction order was whatever the sort did with equal keys. An empty namespace has
// no file to date it, so it falls back to its own mtime and can still be aged
// against the others.
func measure(dir string) (size int64, newest time.Time) {
	var created time.Time
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == dir {
				created = info.ModTime()
			}
			return nil
		}
		size += info.Size()
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return nil
	})
	if newest.IsZero() {
		newest = created
	}
	return size, newest
}

// forceRemoveAll removes a tree that compilers have made read-only: the Go module
// cache, for one, chmods its directories to 0555 after extracting them.
func forceRemoveAll(dir string) error {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(dir)
}

// segment makes one path component out of a name that came from a repository, a
// ref, or an image reference.
func segment(s string) string {
	clean := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			return r
		case r == '.', r == '_', r == '-':
			return r
		default:
			return '_'
		}
	}, s)
	clean = strings.Trim(clean, ".")
	if clean == "" {
		clean = "unknown"
	}
	if len(clean) > 64 {
		clean = clean[:64]
	}
	return clean
}

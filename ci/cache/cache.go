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
// it is not.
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
	"time"
)

// Mount is where the runner mounts a job's namespace inside the container. It is
// fixed rather than configurable because the variables below name subdirectories
// of it, and those are what the tools actually read.
const Mount = "/cache"

// DefaultBytes is the cap a runner uses when none is configured: five gigabytes
// holds a race-enabled Go cache for a project this size several times over.
const DefaultBytes int64 = 5 << 30

// Namespace is the directory one job's cache lives in. The parts are ordered so
// that the two things worth separating are separated first: a repository never
// sees another repository's cache, and an untrusted contributor branch never sees
// the cache a protected branch builds into.
func Namespace(root, repo, trust, image string) string {
	return filepath.Join(root, segment(repo), segment(trust), segment(image))
}

// ImageKey names the environment a cache was built for. A definition is keyed by
// its digest, so changing it starts a new cache; a registry reference is keyed by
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

// Trim deletes whole namespaces, least recently written first, until root holds at
// most maxBytes. It returns how many bytes it removed. A namespace that cannot be
// removed is skipped rather than leaving the cache in an unknown state.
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
	sort.Slice(all, func(i, j int) bool { return all[i].newest.Before(all[j].newest) })

	var removed int64
	for _, ns := range all {
		if total-removed <= maxBytes {
			break
		}
		if err := forceRemoveAll(ns.path); err != nil {
			continue
		}
		removed += ns.size
	}
	return removed, nil
}

// Clear removes every namespace under root. It is for a runner that does not reuse
// the cache: the directory still has to be mounted, because an image may point at
// it, but nothing from a previous job should be there.
func Clear(root string) error {
	var first error
	for _, repo := range dirs(root) {
		for _, trust := range dirs(repo) {
			for _, image := range dirs(trust) {
				if err := forceRemoveAll(image); err != nil && first == nil {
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
// cache is best-effort: a permission problem there must not fail a job.
func dirs(p string) []string {
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, filepath.Join(p, e.Name()))
		}
	}
	return out
}

func measure(dir string) (size int64, newest time.Time) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		if !d.IsDir() {
			size += info.Size()
		}
		return nil
	})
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

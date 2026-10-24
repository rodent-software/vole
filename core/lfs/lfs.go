// Package lfs stores large files outside the git object database.
//
// A repository commits a small pointer file (the format git-lfs writes) in place
// of the bytes; the bytes live here, keyed by their sha256. The store is shared
// by every repository on the instance, so pushing the same release artifact in
// two repositories costs one copy.
//
// The store is derived, not authoritative: git is. An object that no live ref
// points at is garbage, which is why `vole admin gc` marks from the refs rather than
// trusting a counter that a crash could have left wrong.
package lfs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// PointerVersion is the first line of every git-lfs pointer.
	PointerVersion = "https://git-lfs.github.com/spec/v1"
	// MaxPointerBytes bounds what could be a pointer. Anything larger is a real
	// blob, so scanning a tree never reads a whole asset to find that out.
	MaxPointerBytes = 1024
	// MediaType is the git-lfs JSON content type.
	MediaType = "application/vnd.git-lfs+json"
)

var (
	ErrBadOID   = errors.New("lfs: malformed object id")
	ErrMismatch = errors.New("lfs: content does not match its object id")
	ErrTooLarge = errors.New("lfs: object is over the size limit")
	ErrNotFound = errors.New("lfs: object not found")
)

var oidRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidOID reports whether s is a sha256 object id in the form the store uses.
func ValidOID(s string) bool { return oidRE.MatchString(s) }

// Pointer is the committed stub: what the file says, not the bytes it stands for.
type Pointer struct {
	OID  string
	Size int64
}

// Encode renders the canonical three-line pointer. The first line is
// `version <url>`, not the bare url: git-lfs's own output has the key there, and
// a pointer without it is not a pointer to any client.
func (p Pointer) Encode() []byte {
	return []byte(fmt.Sprintf("version %s\noid sha256:%s\nsize %d\n", PointerVersion, p.OID, p.Size))
}

// ParsePointer reads a git-lfs pointer. It accepts unknown keys (git-lfs writes
// `ext-` lines) but requires the version, oid and size, and refuses anything that
// does not look like an object id: a pointer that cannot name its object is not
// a pointer, it is a corrupt file.
func ParsePointer(b []byte) (Pointer, bool) {
	if len(b) == 0 || len(b) > MaxPointerBytes {
		return Pointer{}, false
	}
	var (
		p      Pointer
		oidOK  bool
		sizeOK bool
	)
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	// The first line carries the format version as a key/value pair. A pointer
	// that does not say which version it is written in is not readable, and the
	// URL alone is what .gitattributes uses for a filter, not what an object file
	// starts with.
	if len(lines) == 0 {
		return Pointer{}, false
	}
	if key, value, ok := strings.Cut(lines[0], " "); !ok || key != "version" || value != PointerVersion {
		return Pointer{}, false
	}
	for _, line := range lines[1:] {
		key, value, ok := strings.Cut(line, " ")
		if !ok {
			return Pointer{}, false
		}
		switch key {
		case "oid":
			algo, hexPart, ok := strings.Cut(value, ":")
			if !ok || algo != "sha256" || !ValidOID(hexPart) {
				return Pointer{}, false
			}
			p.OID = hexPart
			oidOK = true
		case "size":
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < 0 {
				return Pointer{}, false
			}
			p.Size = n
			sizeOK = true
		}
	}
	return p, oidOK && sizeOK
}

// Store is the instance's content-addressed object store.
type Store struct {
	// Root holds objects/ and tmp/.
	Root string
	// MaxBytes caps a single object. Zero means no cap, which is only useful in
	// tests: an unbounded object directory is a denial of service waiting.
	MaxBytes int64
}

func New(root string, maxBytes int64) *Store { return &Store{Root: root, MaxBytes: maxBytes} }

// ObjectPath is the on-disk location of an object in the shared pool. Two levels of
// sharding keeps any one directory readable at a million objects; the file keeps the
// whole id so a store can be read by eye and a sweep never has to reassemble a name.
func (s *Store) ObjectPath(oid string) string {
	return filepath.Join(s.Root, "objects", oid[:2], oid[2:4], oid)
}

// RepoPath is the same object as one repository sees it: a hard link into that
// repository's namespace.
//
// Why a link at all: the pool is content-addressed, so a plain lookup by id would let
// anyone who knows an id read an object through any repository whose read rule they pass.
// A repository's namespace is the set of objects it may serve, and a fetch reads only
// that, so "which repository owns these bytes" stops being a database question that can
// be stale and becomes a fact about the filesystem. The link costs no bytes: the same
// artifact uploaded to two repositories is still stored once, and removing one
// repository's link leaves the other's data alone.
func (s *Store) RepoPath(repo, oid string) string {
	return filepath.Join(s.Root, "repos", repo, oid[:2], oid[2:4], oid)
}

// Link gives repo its view of an object already in the pool. It is idempotent, and a
// no-op when the object is not stored: the caller decides whether that is an error.
func (s *Store) Link(repo, oid string) error {
	if !ValidOID(oid) {
		return ErrBadOID
	}
	if err := validRepo(repo); err != nil {
		return err
	}
	dst := s.RepoPath(repo, oid)
	if _, err := os.Lstat(dst); err == nil {
		return nil
	}
	src := s.ObjectPath(oid)
	if _, err := os.Stat(src); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrNotFound
		}
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Link(src, dst); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		return err
	}
	return nil
}

// Unlink removes repo's view. The bytes survive while any other name refers to them,
// which is what lets two repositories share one artifact.
func (s *Store) Unlink(repo, oid string) error {
	if !ValidOID(oid) {
		return ErrBadOID
	}
	if err := validRepo(repo); err != nil {
		return err
	}
	err := os.Remove(s.RepoPath(repo, oid))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// validRepo refuses a repository name that could escape the namespace. Repository names
// are already restricted to [a-z0-9._-], so this is a belt for callers that are not the
// repository store.
func validRepo(repo string) error {
	switch {
	case repo == "":
		return fmt.Errorf("lfs: a repository name is required")
	case repo == "." || repo == ".." || strings.ContainsAny(repo, "/\\\x00"):
		return fmt.Errorf("lfs: %q is not a repository name", repo)
	}
	return nil
}

// Stat returns the stored size as repo sees it, or ErrNotFound.
func (s *Store) Stat(repo, oid string) (int64, error) {
	if !ValidOID(oid) {
		return 0, ErrBadOID
	}
	st, err := os.Stat(s.RepoPath(repo, oid))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return st.Size(), nil
}

// Has reports whether repo may serve the object.
func (s *Store) Has(repo, oid string) bool {
	_, err := s.Stat(repo, oid)
	return err == nil
}

// StoredAt is when an object was written, used by the sweep's grace period. A link shares
// the pool object's inode, so this reads the same time either way.
func (s *Store) StoredAt(repo, oid string) (time.Time, error) {
	if !ValidOID(oid) {
		return time.Time{}, ErrBadOID
	}
	st, err := os.Stat(s.RepoPath(repo, oid))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return time.Time{}, ErrNotFound
		}
		return time.Time{}, err
	}
	return st.ModTime(), nil
}

// Open returns the object for reading with its size, as repo sees it. The caller closes it.
func (s *Store) Open(repo, oid string) (*os.File, int64, error) {
	if !ValidOID(oid) {
		return nil, 0, ErrBadOID
	}
	f, err := os.Open(s.RepoPath(repo, oid))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, ErrNotFound
		}
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

// Put streams r into the store as oid on behalf of repo. It verifies the sha256 and the
// size before the object becomes visible: a store whose key does not match its content is
// worse than an empty one, because every reader trusts it.
//
// It returns the number of bytes written and whether this is new to *this repository* —
// which is the answer that matters, since a second repository referring to an object that
// is already stored costs a link and no transfer.
func (s *Store) Put(repo, oid string, size int64, r io.Reader) (int64, bool, error) {
	if !ValidOID(oid) {
		return 0, false, ErrBadOID
	}
	if err := validRepo(repo); err != nil {
		return 0, false, err
	}
	tmpDir := filepath.Join(s.Root, "tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return 0, false, err
	}
	if size > 0 && s.MaxBytes > 0 && size > s.MaxBytes {
		return 0, false, fmt.Errorf("%w: %d bytes, limit %d", ErrTooLarge, size, s.MaxBytes)
	}
	f, err := os.CreateTemp(tmpDir, "put-*")
	if err != nil {
		return 0, false, err
	}
	tmp := f.Name()
	defer func() {
		f.Close()
		os.Remove(tmp) // no-op once renamed
	}()

	limit := int64(-1)
	if s.MaxBytes > 0 {
		limit = s.MaxBytes + 1
	}
	h := sha256.New()
	var src io.Reader = r
	if limit >= 0 {
		src = io.LimitReader(r, limit)
	}
	n, err := io.Copy(io.MultiWriter(f, h), src)
	if err != nil {
		return 0, false, err
	}
	if limit >= 0 && n > s.MaxBytes {
		return 0, false, fmt.Errorf("%w: over %d bytes", ErrTooLarge, s.MaxBytes)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != oid {
		return 0, false, fmt.Errorf("%w: got %s, want %s", ErrMismatch, got, oid)
	}
	if size > 0 && n != size {
		return 0, false, fmt.Errorf("%w: received %d bytes, expected %d", ErrMismatch, n, size)
	}
	if err := f.Sync(); err != nil {
		return 0, false, err
	}
	if err := f.Close(); err != nil {
		return 0, false, err
	}

	dst := s.ObjectPath(oid)
	createdPool := false
	if st, err := os.Stat(dst); err == nil && st.Size() == n {
		// Already stored: the bytes are deduplicated and only the link is new.
	} else {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return 0, false, err
		}
		if err := os.Rename(tmp, dst); err != nil {
			return 0, false, err
		}
		createdPool = true
	}
	// The repository's view is what a reader will look up, so an object that is stored
	// but not linked is an object nobody can fetch. A failure here fails the upload: a
	// successful put that leaves the object unreachable is the worse outcome.
	hadLink := s.Has(repo, oid)
	if err := s.Link(repo, oid); err != nil {
		return 0, false, err
	}
	return n, !hadLink && (createdPool || !hadLink), nil
}

// PutBytes is Put for an in-memory payload (CI logs, small artifacts).
func (s *Store) PutBytes(repo string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	oid := hex.EncodeToString(sum[:])
	_, _, err := s.Put(repo, oid, int64(len(data)), strings.NewReader(string(data)))
	return oid, err
}

// Remove deletes an object everywhere: the pool's bytes and every repository's link to
// them. Missing is not an error, because two sweeps can overlap.
//
// A sweep has usually unlinked each repository's name already — it must, to tell "still
// reachable in that repository" from "not" — so in practice this drops the pool name and
// finds nothing else. It is written the slow, complete way anyway, because `Remove` means
// the object is gone: a function that left a link behind would leave something fetchable
// that the caller believes it deleted.
func (s *Store) Remove(oid string) error {
	if !ValidOID(oid) {
		return ErrBadOID
	}
	var firstErr error
	names, err := os.ReadDir(filepath.Join(s.Root, "repos"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range names {
		if !e.IsDir() {
			continue
		}
		if err := os.Remove(s.RepoPath(e.Name(), oid)); err != nil &&
			!errors.Is(err, fs.ErrNotExist) && firstErr == nil {
			firstErr = err
		}
	}
	if err := os.Remove(s.ObjectPath(oid)); err != nil && !errors.Is(err, fs.ErrNotExist) && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// PoolStoredAt is when the pool object was written, whatever any repository thinks. The
// sweep's grace period is about the bytes, not about who has a link to them.
func (s *Store) PoolStoredAt(oid string) (time.Time, error) {
	if !ValidOID(oid) {
		return time.Time{}, ErrBadOID
	}
	st, err := os.Stat(s.ObjectPath(oid))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return time.Time{}, ErrNotFound
		}
		return time.Time{}, err
	}
	return st.ModTime(), nil
}

// RepoWalk visits every object one repository may serve.
func (s *Store) RepoWalk(repo string, fn func(oid string, size int64) error) error {
	if err := validRepo(repo); err != nil {
		return err
	}
	root := filepath.Join(s.Root, "repos", repo)
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !ValidOID(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return fn(d.Name(), info.Size())
	})
}

// NamespaceExists reports whether this store has ever been scoped by repository. It is
// how a server knows to run the repair pass once on an instance that predates it.
func (s *Store) NamespaceExists() bool {
	_, err := os.Stat(filepath.Join(s.Root, "repos"))
	return err == nil
}

// RenameRepo moves a repository's namespace, so a rename does not strand every object it
// can serve. Missing is not an error: a repository with no objects has no namespace.
func (s *Store) RenameRepo(oldName, newName string) error {
	if err := validRepo(oldName); err != nil {
		return err
	}
	if err := validRepo(newName); err != nil {
		return err
	}
	from := filepath.Join(s.Root, "repos", oldName)
	to := filepath.Join(s.Root, "repos", newName)
	if _, err := os.Stat(from); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return os.Rename(from, to)
}

// Walk visits every stored object.
func (s *Store) Walk(fn func(oid string, size int64) error) error {
	root := filepath.Join(s.Root, "objects")
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !ValidOID(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return fn(d.Name(), info.Size())
	})
}

// Usage totals what the store holds, for `vole admin gc` and the repository page.
func (s *Store) Usage() (objects int, bytes int64, err error) {
	err = s.Walk(func(_ string, size int64) error {
		objects++
		bytes += size
		return nil
	})
	return objects, bytes, err
}

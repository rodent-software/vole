// Package lfs stores large files outside the git object database.
//
// A repository commits a small pointer file (the format git-lfs writes) in place
// of the bytes; the bytes live here, keyed by their sha256. The store is shared
// by every repository on the instance, so pushing the same release artifact in
// two repositories costs one copy.
//
// The store is derived, not authoritative: git is. An object that no live ref
// points at is garbage, which is why `vole gc` marks from the refs rather than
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

// ObjectPath is the on-disk location of an object. Two levels of sharding keeps
// any one directory readable at a million objects; the file keeps the whole id so
// a store can be read by eye and a sweep never has to reassemble a name.
func (s *Store) ObjectPath(oid string) string {
	return filepath.Join(s.Root, "objects", oid[:2], oid[2:4], oid)
}

// Stat returns the stored size, or ErrNotFound.
func (s *Store) Stat(oid string) (int64, error) {
	if !ValidOID(oid) {
		return 0, ErrBadOID
	}
	st, err := os.Stat(s.ObjectPath(oid))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return st.Size(), nil
}

// Has reports whether the object is present.
func (s *Store) Has(oid string) bool {
	_, err := s.Stat(oid)
	return err == nil
}

// StoredAt is when an object was written, used by the sweep's grace period.
func (s *Store) StoredAt(oid string) (time.Time, error) {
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

// Open returns the object for reading with its size. The caller closes it.
func (s *Store) Open(oid string) (*os.File, int64, error) {
	if !ValidOID(oid) {
		return nil, 0, ErrBadOID
	}
	f, err := os.Open(s.ObjectPath(oid))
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

// Put streams r into the store as oid. It verifies the sha256 and the size
// before the object becomes visible: a store whose key does not match its
// content is worse than an empty one, because every reader trusts it.
// It returns the number of bytes written and whether the object was new.
func (s *Store) Put(oid string, size int64, r io.Reader) (int64, bool, error) {
	if !ValidOID(oid) {
		return 0, false, ErrBadOID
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
	if st, err := os.Stat(dst); err == nil && st.Size() == n {
		return n, false, nil // deduplicated
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, false, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return 0, false, err
	}
	return n, true, nil
}

// PutBytes is Put for an in-memory payload (CI logs, small artifacts).
func (s *Store) PutBytes(data []byte) (string, error) {
	sum := sha256.Sum256(data)
	oid := hex.EncodeToString(sum[:])
	_, _, err := s.Put(oid, int64(len(data)), strings.NewReader(string(data)))
	return oid, err
}

// Remove deletes an object. Missing is not an error: a sweep races with nothing
// that recreates an object, but two sweeps can overlap.
func (s *Store) Remove(oid string) error {
	if !ValidOID(oid) {
		return ErrBadOID
	}
	err := os.Remove(s.ObjectPath(oid))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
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

// Usage totals what the store holds, for `vole gc` and the repository page.
func (s *Store) Usage() (objects int, bytes int64, err error) {
	err = s.Walk(func(_ string, size int64) error {
		objects++
		bytes += size
		return nil
	})
	return objects, bytes, err
}

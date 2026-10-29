// Package logs stores one CI attempt's log as a file on the instance.
//
// A log is not content-addressed and is not shared: it belongs to one repository,
// one run and one attempt, and the run page is its only reader. Keeping it in its
// own directory makes a partial log readable while the job is still running, which
// is the point of streaming it over the runner's connection.
package logs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/forge/repo"
)

const (
	// MaxBytes bounds one attempt's log. The runner caps its local spool at the same
	// number; the extra room here is for the truncation note the spool appends after
	// it hits the cap.
	MaxBytes int64 = 32 << 20
	// reserve is room for the truncation note.
	reserve int64 = 4 << 10
)

var (
	// ErrTooLarge is a log past MaxBytes.
	ErrTooLarge = errors.New("logs: attempt log is too large")
	// ErrOffset is a chunk that does not start where the file ends.
	ErrOffset = errors.New("logs: chunk does not continue the log")
)

// Store keeps logs under one root. The layout mirrors the queue:
//
//	<root>/<repo>/<run id>/<attempt>.log
type Store struct {
	root string
	max  int64
}

func New(root string) *Store { return &Store{root: root, max: MaxBytes + reserve} }

// Path is where one attempt's log lives.
func (s *Store) Path(repoName, runID string, attempt int) (string, error) {
	if err := repo.ValidateName(repoName); err != nil {
		return "", err
	}
	if !id.Valid(runID) {
		return "", fmt.Errorf("logs: %q is not a run id", runID)
	}
	if attempt < 1 {
		return "", fmt.Errorf("logs: attempt %d is not a number", attempt)
	}
	return filepath.Join(s.root, repoName, runID, strconv.Itoa(attempt)+".log"), nil
}

// Append writes a chunk at offset, creating the file on the first chunk. The chunk
// must continue the file: a gap would make the step ranges lie about where their
// bytes are.
func (s *Store) Append(repoName, runID string, attempt int, offset int64, data []byte) (int64, error) {
	if offset < 0 {
		return 0, ErrOffset
	}
	if offset+int64(len(data)) > s.max {
		return 0, ErrTooLarge
	}
	path, err := s.Path(repoName, runID, attempt)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if st.Size() != offset {
		return 0, fmt.Errorf("%w: %s is %d bytes, chunk starts at %d", ErrOffset, path, st.Size(), offset)
	}
	if _, err := f.WriteAt(data, offset); err != nil {
		return 0, err
	}
	return offset + int64(len(data)), nil
}

// Size is the bytes stored for one attempt. A missing log is zero: a run that
// produced no output has no file, not an empty one.
func (s *Store) Size(repoName, runID string, attempt int) (int64, error) {
	path, err := s.Path(repoName, runID, attempt)
	if err != nil {
		return 0, err
	}
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

// Open returns the log for one attempt, positioned at the start.
func (s *Store) Open(repoName, runID string, attempt int) (*os.File, os.FileInfo, error) {
	path, err := s.Path(repoName, runID, attempt)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, st, nil
}

// Sync flushes the file before the result that points at it is stored.
func (s *Store) Sync(repoName, runID string, attempt int) error {
	f, _, err := s.Open(repoName, runID, attempt)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// Remove drops one attempt's log and the run directory when it becomes empty. It
// is idempotent, so a finish that reports no log can clean up a partial stream.
func (s *Store) Remove(repoName, runID string, attempt int) error {
	path, err := s.Path(repoName, runID, attempt)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(filepath.Dir(path)) // only succeeds when empty
	return nil
}

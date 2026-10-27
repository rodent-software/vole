package agent

// The attempt log.
//
// It used to be a strings.Builder: the whole attempt in memory, then written to a
// temp file, then read twice by the LFS transfer (once to hash, once to send). A
// job that prints for an hour cost its runner an hour of RAM. The log is now a
// bounded file on disk from the first byte: the step's output goes straight in,
// the file is what gets uploaded, and the cap is where it is written rather than
// where it is remembered.
//
// The log is still uploaded once, at the end, as an ordinary LFS object. Nothing
// is streamed to the server: the content-addressed id cannot be known until the
// last byte, so the only thing streaming would buy is a second protocol.

import (
	"fmt"
	"os"
	"sync"
)

const (
	// MaxLogBytes bounds one attempt's log. A log is evidence, not an archive: an
	// hour of verbose build output is a few megabytes, and a job that prints more
	// than this is either looping or trying to fill the runner's disk. The cap is
	// large enough to hold the useful part of a very noisy build.
	MaxLogBytes int64 = 32 << 20
	// truncationNote is appended to a capped log so a reader is told why it ends
	// without the tool's summary line.
	truncationNote = "\n[log truncated: the attempt produced more than %s of output]\n"
)

// What one run may publish. The workflow caps declarations (ci.MaxArtifacts);
// these cap what those declarations expand to, because a pattern can match a
// directory tree and the runner is the party that finds out.
const (
	// MaxRunArtifactFiles is how many files one run may upload. A build's outputs
	// are a handful of binaries, archives and reports, not a whole tree.
	MaxRunArtifactFiles = 256
	// MaxRunArtifactBytes is how large those files may be together. The instance's
	// object store has its own per-object cap; this bounds the total a single job
	// can ask it to keep.
	MaxRunArtifactBytes int64 = 4 << 30
)

// spool is one attempt's log file. os/exec copies stdout and stderr from separate
// goroutines, so writes are serialised here.
type spool struct {
	mu    sync.Mutex
	f     *os.File
	n     int64
	limit int64
	cut   bool
}

// newSpool opens a log file in the runner's temporary directory. A runner that
// cannot create one cannot run a job: the log is part of the record, and a record
// without it would claim step ranges it does not have.
func newSpool(limit int64) (*spool, error) {
	f, err := os.CreateTemp("", "vole-log-*")
	if err != nil {
		return nil, fmt.Errorf("cannot create the attempt log: %w", err)
	}
	return &spool{f: f, limit: limit}, nil
}

// Write keeps at most limit bytes and reports the whole write as taken, so a
// chatty process is not killed by a short write; the excess is dropped and noted.
func (s *spool) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return len(p), nil
	}
	room := s.limit - s.n
	if room <= 0 {
		s.cut = true
		return len(p), nil
	}
	chunk := p
	if int64(len(chunk)) > room {
		chunk = chunk[:room]
		s.cut = true
	}
	if _, err := s.f.Write(chunk); err != nil {
		return 0, err
	}
	s.n += int64(len(chunk))
	return len(p), nil
}

// Len is how many bytes the log holds, which is what step offsets are computed
// from. It never exceeds the cap, so a truncated log still has ranges inside it.
func (s *spool) Len() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

// Path is the file to upload. seal must have run first.
func (s *spool) Path() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return ""
	}
	return s.f.Name()
}

// seal finishes the log: a truncated log gets the note explaining why it ends,
// and the file is synced so the upload reads what was written.
func (s *spool) seal() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	if s.cut {
		note := fmt.Sprintf(truncationNote, sizeLabel(s.limit))
		if _, err := s.f.WriteString(note); err != nil {
			return err
		}
		s.cut = false // only once
	}
	if err := s.f.Sync(); err != nil {
		return err
	}
	return nil
}

// Close removes the file. The attempt is over; the bytes live in the object store
// or nowhere.
func (s *spool) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	name := s.f.Name()
	err := s.f.Close()
	s.f = nil
	_ = os.Remove(name)
	return err
}

// sizeLabel renders a byte count for the truncation note without importing the
// presentation package into the runner's hot path.
func sizeLabel(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%d GiB", n>>30)
	case n >= 1<<20:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

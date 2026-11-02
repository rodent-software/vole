package agent

// The attempt log.
//
// It used to be a strings.Builder: the whole attempt in memory, then written to a
// temp file, then read twice by the LFS transfer (once to hash, once to send). A
// job that prints for an hour cost its runner an hour of RAM. The log is now a
// bounded file on disk from the first byte: the step's output goes straight in, the
// streamer reads the file as it grows, and the cap is where it is written rather
// than where it is remembered.
import (
	"fmt"
	"os"
	"sync"

	"github.com/rodent-software/vole/ci/logs"
	"github.com/rodent-software/vole/ci/redact"
)

const (
	// MaxLogBytes bounds one attempt's log. A log is evidence, not an archive: an
	// hour of verbose build output is a few megabytes, and a job that prints more
	// than this is either looping or trying to fill the runner's disk. The cap is
	// large enough to hold the useful part of a very noisy build.
	MaxLogBytes = logs.MaxBytes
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
	// mask removes the job's secret values as the log is written, so the file the
	// streamer sends and the instance stores never holds one. It is set before the
	// first step and before anything a step could print.
	mask *redact.Mask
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

// SetMask makes the log redact the job's secret values from everything written
// after this call. It is called before the first step, so a step cannot print one.
func (s *spool) SetMask(mask *redact.Mask) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mask = mask
}

// Write keeps at most limit bytes and reports the whole write as taken, so a
// chatty process is not killed by a short write; the excess is dropped and noted.
// A value is masked before the cap is counted, so the limit bounds what a reader
// sees rather than what the step printed.
func (s *spool) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return len(p), nil
	}
	chunk := p
	if s.mask != nil {
		chunk = s.mask.Write(p)
	}
	if len(chunk) == 0 {
		return len(p), nil
	}
	room := s.limit - s.n
	if room <= 0 {
		s.cut = true
		return len(p), nil
	}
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

// Path is the file the streamer reads and Close removes. It is valid from the
// moment newSpool created it.
func (s *spool) Path() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return ""
	}
	return s.f.Name()
}

// Flush writes whatever the mask held back. The runner calls it at the end of each
// step, so a step's byte range ends where its own output ended rather than carrying
// a few held-back bytes into the next step's range.
func (s *spool) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mask == nil || s.f == nil {
		return
	}
	tail := s.mask.Flush()
	room := s.limit - s.n
	if room <= 0 || len(tail) == 0 {
		return
	}
	if int64(len(tail)) > room {
		tail = tail[:room]
	}
	// The file's own error surfaces at seal, which is where a caller can act on it;
	// this tail is at most one value's worth of bytes.
	if _, err := s.f.Write(tail); err == nil {
		s.n += int64(len(tail))
	}
}

// seal finishes the log: a truncated log gets the note explaining why it ends,
// and the file is synced so the upload reads what was written.
func (s *spool) seal() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.f == nil {
		return nil
	}
	// The bytes the mask held back are written before the note, so a value split
	// across the last two writes is still masked rather than lost.
	if s.mask != nil {
		if tail := s.mask.Flush(); len(tail) > 0 {
			if _, err := s.f.Write(tail); err != nil {
				return err
			}
			s.n += int64(len(tail))
		}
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

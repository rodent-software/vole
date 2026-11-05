package audit

// Reading the log back. The file is append-only and has no index, so the browser
// pages through it from the newest record backwards: a reader that only ever
// needs the most recent pages should not load an instance's whole history into
// memory. Format and Parse are inverses; a line this package did not write is
// reported rather than guessed at.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Entry is one parsed line: when it was recorded and what it recorded.
type Entry struct {
	Time time.Time
	Record
}

// readChunk is how much of the file is read at a time while walking backwards.
// An audit line is at most five escaped fields plus a timestamp, so one chunk
// normally holds many lines.
const readChunk = 64 << 10

// maxPendingLine bounds the bytes held for a line that is split across chunks.
// The writer caps each field at FieldLimit, so a longer line is a corrupt file
// rather than a record worth displaying.
const maxPendingLine = 1 << 20

// Parse reads one line written by Format. A line with the wrong number of
// columns or an unreadable timestamp is an error: the caller decides whether to
// skip it, and the log itself is never rewritten to hide it.
func Parse(line string) (Entry, error) {
	line = strings.TrimSuffix(line, "\r")
	parts := strings.SplitN(line, "\t", 5)
	if len(parts) != 5 {
		return Entry{}, fmt.Errorf("audit: line has %d columns, want 5", len(parts))
	}
	at, err := time.Parse(time.RFC3339, parts[0])
	if err != nil {
		return Entry{}, fmt.Errorf("audit: bad timestamp %q: %w", parts[0], err)
	}
	return Entry{
		Time: at.UTC(),
		Record: Record{
			Action:  parts[1],
			Actor:   parts[2],
			Subject: parts[3],
			Detail:  parts[4],
		},
	}, nil
}

// Tail returns up to limit entries, newest first, after skipping the newest
// offset entries. more reports whether an older entry exists beyond the page.
//
// A missing file is an empty log, not an error: an instance that has recorded
// nothing yet has nothing to show. A line that Parse rejects is skipped rather
// than failing the page, so one damaged record does not hide the rest of the
// history around it.
func Tail(path string, offset, limit int) ([]Entry, bool, error) {
	if limit < 1 {
		return nil, false, errors.New("audit: page size must be positive")
	}
	if offset < 0 {
		offset = 0
	}
	if path == "" {
		return nil, false, ErrNoSink
	}

	f, size, err := openLog(path)
	if err != nil || f == nil {
		return nil, false, err
	}
	defer f.Close()

	// One extra line is enough to know whether an older page exists, without
	// counting the file or reading to its beginning.
	want := offset + limit + 1
	entries := make([]Entry, 0, want)
	var pending []byte
	buf := make([]byte, readChunk)
	for pos := size; pos > 0 && len(entries) < want; {
		n := int64(len(buf))
		if pos < n {
			n = pos
		}
		pos -= n
		if _, err := f.ReadAt(buf[:n], pos); err != nil && err != io.EOF {
			return nil, false, fmt.Errorf("audit: read %s: %w", path, err)
		}

		// The chunk is read from its end forwards. `pending` holds a line whose
		// beginning is in an earlier chunk, so it is appended after this chunk's
		// bytes; parts[0] is then the tail of a line that starts before `pos`.
		combined := make([]byte, 0, int(n)+len(pending))
		combined = append(combined, buf[:n]...)
		combined = append(combined, pending...)
		parts := bytes.Split(combined, []byte{'\n'})
		if pos == 0 {
			pending = nil
		} else {
			pending = parts[0]
			if len(pending) > maxPendingLine {
				return nil, false, fmt.Errorf("audit: %s has a line longer than %d bytes", path, maxPendingLine)
			}
			parts = parts[1:]
		}
		for i := len(parts) - 1; i >= 0 && len(entries) < want; i-- {
			if len(parts[i]) == 0 {
				continue
			}
			e, err := Parse(string(parts[i]))
			if err != nil {
				continue
			}
			entries = append(entries, e)
		}
	}

	if len(entries) > offset {
		entries = entries[offset:]
	} else {
		entries = nil
	}
	more := false
	if len(entries) > limit {
		entries = entries[:limit]
		more = true
	}
	return entries, more, nil
}

// openLog opens the audit file for reading without following a symlink, and
// verifies that what was opened is the regular file that was inspected. The log
// is a secret: startup already refuses a symlink or another owner's file, and a
// read surface must not quietly accept what startup would refuse.
func openLog(path string) (*os.File, int64, error) {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, fmt.Errorf("audit: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, 0, fmt.Errorf("audit: %s is a symlink, expected a file", path)
	}
	if !fi.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("audit: %s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("audit: open %s: %w", path, err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, fmt.Errorf("audit: %w", err)
	}
	if !st.Mode().IsRegular() || !os.SameFile(fi, st) {
		f.Close()
		return nil, 0, fmt.Errorf("audit: %s changed while it was opened", path)
	}
	return f, st.Size(), nil
}

// Package redact keeps a job's secret values out of the text it produces.
//
// The attempt log is written on the runner and streamed to the instance, so the
// runner is the last place a value can be removed before it becomes part of a
// record somebody reads. A local run has the same problem with a terminal and a
// scrollback buffer. This package is the one implementation both use: it replaces
// each delivered value with Placeholder as the bytes go by, and it holds back the
// last few bytes of a write so a value split across two writes is still caught.
//
// It is not a guarantee. A value that has been re-encoded — base64, hex, a URL
// escape, one piece of a connection string — no longer matches the bytes that were
// delivered, and no amount of scanning finds it. A value shorter than MinBytes is
// not masked at all: replacing every occurrence of "1" or "yes" would rewrite the
// output and protect nothing that was worth calling a secret.
package redact

import (
	"bytes"
	"io"
	"sort"
	"sync"
)

const (
	// Placeholder is what a masked value becomes. It is short on purpose: a masked
	// log should still read as a log.
	Placeholder = "***"
	// MinBytes is the shortest value worth masking. A three-byte string has 32
	// possibilities per byte and is a flag, not a credential.
	MinBytes = 4
)

// Mask is a set of values to remove from a stream of bytes.
//
// A Mask is not safe for concurrent use. A stream that is written from more than
// one goroutine uses a Writer, which serialises writes and owns its Mask.
type Mask struct {
	patterns [][]byte
	longest  int
	pending  []byte
}

// New builds a mask from the values a job was given. Short values are dropped, and
// the longest match wins where one value is a prefix of another, so the tail of a
// longer value is not left behind.
func New(values []string) *Mask {
	m := &Mask{}
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if len(value) < MinBytes || seen[value] {
			continue
		}
		seen[value] = true
		m.patterns = append(m.patterns, []byte(value))
	}
	sort.Slice(m.patterns, func(i, j int) bool { return len(m.patterns[i]) > len(m.patterns[j]) })
	for _, pattern := range m.patterns {
		m.longest = max(m.longest, len(pattern))
	}
	return m
}

// Empty reports whether there is nothing to mask, so a caller can skip the work.
func (m *Mask) Empty() bool { return m == nil || len(m.patterns) == 0 }

// Write takes one write's bytes and returns the prefix that can be emitted now,
// already masked. The last longest-1 bytes are held back, because a value may
// continue in the next write; Flush emits them.
func (m *Mask) Write(p []byte) []byte {
	if m.Empty() {
		return p
	}
	m.pending = append(m.pending, p...)
	keep := m.longest - 1
	if len(m.pending) <= keep {
		return nil
	}
	cut := len(m.pending) - keep
	out, taken := m.redactTo(m.pending, cut)
	// A match may have started before the cut and ended after it; it was emitted
	// whole, so it is consumed whole.
	m.pending = append(m.pending[:0], m.pending[taken:]...)
	return out
}

// Flush returns the held-back bytes, masked, and clears them. It is called when a
// step ends and when the log is sealed, so the tail is never lost.
func (m *Mask) Flush() []byte {
	if m.Empty() || len(m.pending) == 0 {
		return nil
	}
	out, _ := m.redactTo(m.pending, len(m.pending))
	m.pending = nil
	return out
}

// String masks one complete message, such as a runner's own error text, without
// touching the carry of the stream. It is for callers that have a whole string and
// not a stream.
func (m *Mask) String(s string) string {
	if m.Empty() || s == "" {
		return s
	}
	buf := []byte(s)
	out, _ := m.redactTo(buf, len(buf))
	return string(out)
}

// redactTo masks occurrences in buf that start before cut and reports how many
// input bytes it consumed, which can run past cut when a match spans it.
func (m *Mask) redactTo(buf []byte, cut int) (out []byte, taken int) {
	out = make([]byte, 0, cut)
	i := 0
	for i < cut {
		if n := m.matchAt(buf, i); n > 0 {
			out = append(out, Placeholder...)
			i += n
			continue
		}
		out = append(out, buf[i])
		i++
	}
	return out, i
}

// matchAt is the length of the longest value that starts at i, or zero.
func (m *Mask) matchAt(buf []byte, i int) int {
	for _, pattern := range m.patterns {
		if len(pattern) <= len(buf)-i && bytes.Equal(buf[i:i+len(pattern)], pattern) {
			return len(pattern)
		}
	}
	return 0
}

// Writer masks a stream and appends it to another writer. A command's stdout and
// stderr are copied by two goroutines, so one Writer may be written from both; the
// mutex makes that a serialised stream, which is what the log is anyway.
type Writer struct {
	mu  sync.Mutex
	m   *Mask
	out io.Writer
}

// NewWriter wraps out and masks these values.
func NewWriter(out io.Writer, values []string) *Writer {
	return &Writer{m: New(values), out: out}
}

// Write masks as much of p as can be emitted and reports the whole write as taken,
// so a masked value never stops a program with a short write.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.m.Empty() {
		if err := w.write(w.m.Write(p)); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	return w.out.Write(p)
}

// Flush writes whatever the mask held back. A caller calls it when the stream ends.
func (w *Writer) Flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.m.Empty() {
		return nil
	}
	return w.write(w.m.Flush())
}

func (w *Writer) write(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	_, err := w.out.Write(b)
	return err
}

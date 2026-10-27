// Package audit writes the instance's audit log: one line per privileged
// action, in one shape, written in one place.
//
// Every writer used to format its own line and open its own file, so the log
// held five different column layouts and a write that failed changed nothing.
// A forge that tells an operator "the audit log records who changed this" has to
// make that true, which means one shape a parser can rely on, one escaping rule
// so a field cannot forge a column or a line, and an error the caller cannot
// mistake for success.
//
// The file itself is a secret and is handled by internal/secure: created and
// kept at 0600, appended with O_APPEND. Long field values are truncated, because
// the fields are attacker-influenced (a key comment, an LFS lock path, an admin
// argument) and a record is meant to identify an action, not to store a payload.
package audit

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rodent-software/vole/internal/secure"
)

// ErrNoSink means the instance has no audit path. It is an error rather than a
// no-op because a privileged change must not proceed unrecorded; only a test
// that is not exercising the log may treat it as one.
var ErrNoSink = errors.New("audit: no log path configured")

// FieldLimit is how many bytes of one field are kept. The fields carry names,
// refs and command lines, all of which are far shorter than this; anything
// longer is an attempt to make one action unreadable or to fill the disk.
const FieldLimit = 4096

// empty is what an absent actor or subject renders as, so every line has the
// same number of columns whether or not a value was supplied.
const empty = "-"

// Record is one audit entry. Action names the operation in lower-case dotted
// form ("acl.update", "push.force", "session.create"); Actor is the account that
// performed it; Subject is what it was performed on (a repository, a ref, an
// account); Detail is what changed.
type Record struct {
	Action  string
	Actor   string
	Subject string
	Detail  string
}

// Append writes one record and reports whether it was written. Callers that
// enforce policy must treat an error as a failure of the action, not as a
// warning: the whole point of this package is that a privileged change never
// succeeds without leaving a trace.
func Append(path string, r Record) error {
	if path == "" {
		return ErrNoSink
	}
	if r.Action == "" {
		return errors.New("audit: record with no action")
	}
	line := Format(r, time.Now().UTC())
	f, err := secure.OpenAppend(path)
	if err != nil {
		return fmt.Errorf("audit: open %s: %w", path, err)
	}
	// One write for the whole line: O_APPEND makes a single write atomic against
	// another process doing the same, and the hook, the SSH server and the web
	// all append to this file.
	_, err = f.Write([]byte(line))
	if err != nil {
		f.Close()
		return fmt.Errorf("audit: write %s: %w", path, err)
	}
	// A full filesystem can accept the write into the page cache and fail at
	// close, so the close error is part of the result too.
	if err := f.Close(); err != nil {
		return fmt.Errorf("audit: write %s: %w", path, err)
	}
	return nil
}

// Format renders one line, without the trailing newline. Fields are escaped and
// truncated; an absent actor or subject becomes "-" so the column count is
// constant and a reader can split on tabs.
func Format(r Record, at time.Time) string {
	var b strings.Builder
	b.WriteString(at.UTC().Format(time.RFC3339))
	b.WriteByte('\t')
	b.WriteString(field(r.Action))
	b.WriteByte('\t')
	b.WriteString(orEmpty(field(r.Actor)))
	b.WriteByte('\t')
	b.WriteString(orEmpty(field(r.Subject)))
	b.WriteByte('\t')
	b.WriteString(field(r.Detail))
	b.WriteByte('\n')
	return b.String()
}

// Sanitize makes one value safe to place in a column: a tab or a newline in a
// key comment, a lock path or a command line would otherwise invent a column or
// a whole record. Control characters are replaced with a space and long values
// are truncated at a rune boundary; everything else, including the original
// bytes of an invalid sequence, is preserved.
func Sanitize(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			// Not valid UTF-8; keep the byte rather than rewriting the record.
			b.WriteByte(s[i])
		case r == '\u2028' || r == '\u2029':
			b.WriteByte(' ')
		case unicode.IsControl(r):
			b.WriteByte(' ')
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	out := b.String()
	if len(out) > FieldLimit {
		out = truncate(out, FieldLimit) + " (truncated)"
	}
	return out
}

// field is the escaping every column goes through. It is a named function so a
// new column cannot be added without deciding to use it.
func field(s string) string { return Sanitize(s) }

func orEmpty(s string) string {
	if s == "" {
		return empty
	}
	return s
}

// truncate cuts s to at most n bytes without splitting a rune.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// Check reports whether the audit log can be written, so an instance that cannot
// keep its promise refuses to start instead of discovering it during an incident.
// It creates the file if it is missing, tightens it to 0600, and refuses a
// symlink or a file owned by another account: either would let someone outside
// the service decide whether privileged actions are recorded.
//
// It cannot prove the disk has space; that failure is caught by Append, which
// callers treat as a failed action.
func Check(path string) error {
	if path == "" {
		return ErrNoSink
	}
	if fi, err := os.Lstat(path); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("audit: %s is a symlink, expected a file", path)
	} else if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("audit: %w", err)
	}
	f, err := secure.OpenAppend(path)
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("audit: %s is not a regular file", path)
	}
	if perm := st.Mode().Perm(); perm != secure.FileMode {
		return fmt.Errorf("audit: %s is %04o, expected %04o", path, perm, secure.FileMode)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Geteuid() {
		return fmt.Errorf("audit: %s is owned by uid %d, expected %d", path, sys.Uid, os.Geteuid())
	}
	return nil
}

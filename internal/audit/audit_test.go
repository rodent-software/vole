//go:build unix

package audit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"rodent.software/vole/internal/secure"
)

func TestFormatHasFiveColumns(t *testing.T) {
	at := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	line := Format(Record{Action: "acl.update", Actor: "keenan", Subject: "vole", Detail: "role=admin"}, at)
	if got, want := line, "2026-10-27T12:00:00Z\tacl.update\tkeenan\tvole\trole=admin\n"; got != want {
		t.Fatalf("Format() = %q, want %q", got, want)
	}
}

func TestFormatRendersEmptyActorAndSubject(t *testing.T) {
	line := Format(Record{Action: "session.revoke-all", Detail: "2 session(s)"}, time.Now())
	fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
	if len(fields) != 5 {
		t.Fatalf("got %d columns in %q, want 5", len(fields), line)
	}
	if fields[2] != "-" || fields[3] != "-" {
		t.Fatalf("empty actor/subject = %q/%q, want %q", fields[2], fields[3], "-")
	}
}

// A key comment, an LFS lock path, an admin argument and a repository name are
// all user content. None of them may add a column or a second record.
func TestFormatEscapesFieldInjection(t *testing.T) {
	injected := "evil\tadmin\troot\n2020-01-01T00:00:00Z\tauth.grant\troot\tall\r-carriage"
	line := Format(Record{Action: "identity.add-key", Actor: injected, Subject: injected, Detail: injected}, time.Now())
	if n := strings.Count(line, "\n"); n != 1 {
		t.Fatalf("record has %d newlines, want 1:\n%q", n, line)
	}
	if strings.HasSuffix(line, "\n") == false {
		t.Fatalf("record does not end with a newline: %q", line)
	}
	fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
	if len(fields) != 5 {
		t.Fatalf("got %d columns, want 5:\n%q", len(fields), line)
	}
	for _, f := range fields[1:] {
		if strings.ContainsAny(f, "\t\r\n") {
			t.Fatalf("field %q still contains a separator", f)
		}
	}
}

func TestFormatEscapesControlCharacters(t *testing.T) {
	line := Format(Record{Action: "x", Detail: "a\x00b\x1bc\x7fd\u009be\u2028f"}, time.Now())
	for _, bad := range []string{"\x00", "\x1b", "\x7f", "\u009b", "\u2028"} {
		if strings.Contains(line, bad) {
			t.Fatalf("control character %q survived: %q", bad, line)
		}
	}
	if !strings.Contains(line, "a b c d e f") {
		t.Fatalf("control characters were not replaced with spaces: %q", line)
	}
}

func TestFormatTruncatesLongFields(t *testing.T) {
	detail := strings.Repeat("é", FieldLimit)
	got := Sanitize(detail)
	if !utf8.ValidString(got) {
		t.Fatalf("truncation split a rune: %q", got)
	}
	if !strings.HasSuffix(got, " (truncated)") {
		t.Fatalf("truncated field does not say so: %q", got)
	}
	if len(got) > FieldLimit+len(" (truncated)") {
		t.Fatalf("truncated field is %d bytes, want at most %d", len(got), FieldLimit+len(" (truncated)"))
	}
}

func TestAppendCreatesFileAtFileMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := Append(path, Record{Action: "acl.update", Actor: "keenan", Subject: "vole"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if st.Mode().Perm() != secure.FileMode {
		t.Fatalf("mode = %04o, want %04o", st.Mode().Perm(), secure.FileMode)
	}
}

// An instance upgraded from a version that created the log 0644 must stop being
// world-readable the next time it is written, not only when it is recreated.
func TestAppendTightensExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := os.WriteFile(path, []byte("old line\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	if err := Append(path, Record{Action: "acl.update"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if st.Mode().Perm() != secure.FileMode {
		t.Fatalf("mode = %04o after append, want %04o", st.Mode().Perm(), secure.FileMode)
	}
}

func TestAppendRefusesMissingSinkAndAction(t *testing.T) {
	if err := Append("", Record{Action: "acl.update"}); !errors.Is(err, ErrNoSink) {
		t.Fatalf("Append with no path = %v, want ErrNoSink", err)
	}
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := Append(path, Record{}); err == nil {
		t.Fatal("Append with no action succeeded, want an error")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused record created %s", path)
	}
}

func TestAppendReportsWriteFailure(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if err := Append(filepath.Join(blocker, "audit.log"), Record{Action: "acl.update"}); err == nil {
		t.Fatal("Append under a non-directory succeeded, want an error")
	}
}

// The web, the SSH server and every hook process append to one file. O_APPEND
// plus one write per line is what keeps their lines from interleaving.
func TestAppendKeepsConcurrentLinesWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	const writers, lines = 8, 25
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < lines; i++ {
				err := Append(path, Record{
					Action:  "push.force",
					Actor:   fmt.Sprintf("acct-%d", w),
					Subject: fmt.Sprintf("refs/heads/branch-%d", w),
					Detail:  fmt.Sprintf("line %d", i),
				})
				if err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Append: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	rows := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(rows) != writers*lines {
		t.Fatalf("got %d lines, want %d", len(rows), writers*lines)
	}
	for _, row := range rows {
		cols := strings.Split(row, "\t")
		if len(cols) != 5 {
			t.Fatalf("interleaved line %q has %d columns", row, len(cols))
		}
		if _, err := time.Parse(time.RFC3339, cols[0]); err != nil {
			t.Fatalf("line %q has no timestamp: %v", row, err)
		}
	}
}

func TestCheckCreatesAndTightens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := Check(path); err != nil {
		t.Fatalf("Check on a missing log: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Check did not create the log: %v", err)
	}
	if st.Mode().Perm() != secure.FileMode {
		t.Fatalf("mode = %04o, want %04o", st.Mode().Perm(), secure.FileMode)
	}
	if err := Check(""); !errors.Is(err, ErrNoSink) {
		t.Fatalf("Check with no path = %v, want ErrNoSink", err)
	}
}

// A symlink lets whoever can write the data directory point the audit log at
// /dev/null and keep every privileged change.
func TestCheckRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.log")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	link := filepath.Join(dir, "audit.log")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := Check(link); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("Check on a symlink = %v, want a symlink error", err)
	}
}

func TestCheckRefusesDirectory(t *testing.T) {
	if err := Check(t.TempDir()); err == nil {
		t.Fatal("Check on a directory succeeded, want an error")
	}
}

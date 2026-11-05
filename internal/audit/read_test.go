package audit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeLog(t *testing.T, path string, records []Record) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, r := range records {
		line := Format(r, at.Add(time.Duration(i)*time.Second))
		if _, err := f.WriteString(line); err != nil {
			t.Fatal(err)
		}
	}
}

func records(n int) []Record {
	out := make([]Record, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, Record{
			Action:  fmt.Sprintf("action.%d", i),
			Actor:   fmt.Sprintf("actor-%d", i),
			Subject: "demo",
			Detail:  fmt.Sprintf("detail %d", i),
		})
	}
	return out
}

func TestParseRoundTripsFormat(t *testing.T) {
	at := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	line := Format(Record{Action: "acl.update", Actor: "keenan", Subject: "vole", Detail: "role=admin"}, at)
	e, err := Parse(strings.TrimSuffix(line, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !e.Time.Equal(at) || e.Action != "acl.update" || e.Actor != "keenan" ||
		e.Subject != "vole" || e.Detail != "role=admin" {
		t.Fatalf("Parse() = %+v", e)
	}
}

func TestParseRejectsBrokenLines(t *testing.T) {
	for _, line := range []string{
		"",
		"2026-01-01T00:00:00Z\tonly.three\tcolumns",
		"not-a-time\taction\t-\t-\tdetail",
	} {
		if _, err := Parse(line); err == nil {
			t.Errorf("Parse(%q) succeeded, want an error", line)
		}
	}
}

func TestTailPagesNewestFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	writeLog(t, path, records(5))

	cases := []struct {
		offset, limit int
		wantActions   []string
		wantMore      bool
	}{
		{0, 2, []string{"action.4", "action.3"}, true},
		{2, 2, []string{"action.2", "action.1"}, true},
		{4, 2, []string{"action.0"}, false},
		{5, 2, nil, false},
		{0, 10, []string{"action.4", "action.3", "action.2", "action.1", "action.0"}, false},
	}
	for _, c := range cases {
		got, more, err := Tail(path, c.offset, c.limit)
		if err != nil {
			t.Fatalf("Tail(%d, %d): %v", c.offset, c.limit, err)
		}
		if more != c.wantMore {
			t.Errorf("Tail(%d, %d) more = %v, want %v", c.offset, c.limit, more, c.wantMore)
		}
		var actions []string
		for _, e := range got {
			actions = append(actions, e.Action)
		}
		if strings.Join(actions, ",") != strings.Join(c.wantActions, ",") {
			t.Errorf("Tail(%d, %d) = %v, want %v", c.offset, c.limit, actions, c.wantActions)
		}
	}
}

// A line the reader cannot parse must not hide the records around it.
func TestTailSkipsMalformedLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	writeLog(t, path, records(3))
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("garbage without columns\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	got, _, err := Tail(path, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Action != "action.2" || got[2].Action != "action.0" {
		t.Fatalf("Tail() = %+v", got)
	}
}

// The writer always terminates a line, but a hand-edited or legacy file may not.
func TestTailReadsAnUnterminatedLastLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	line := strings.TrimSuffix(Format(Record{Action: "push.force", Actor: "keenan", Subject: "demo"}, at), "\n")
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	got, more, err := Tail(path, 0, 10)
	if err != nil || more {
		t.Fatalf("Tail() = %v, %v", more, err)
	}
	if len(got) != 1 || got[0].Action != "push.force" {
		t.Fatalf("Tail() = %+v", got)
	}
}

func TestTailMissingFileIsEmpty(t *testing.T) {
	got, more, err := Tail(filepath.Join(t.TempDir(), "missing.log"), 0, 10)
	if err != nil || more || len(got) != 0 {
		t.Fatalf("Tail() = %+v, %v, %v", got, more, err)
	}
}

// A record larger than one read chunk exercises the pending-line path, and a
// deep page proves the arithmetic holds across many chunks.
func TestTailPagesAcrossChunks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	const n = 2000
	writeLog(t, path, records(n))

	got, more, err := Tail(path, n-3, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !more {
		t.Fatal("a page before the last record should report an older page")
	}
	if len(got) != 2 || got[0].Action != "action.2" || got[1].Action != "action.1" {
		t.Fatalf("deep page = %+v", got)
	}

	last, more, err := Tail(path, n-1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if more || len(last) != 1 || last[0].Action != "action.0" {
		t.Fatalf("last page = %+v, more=%v, err=%v", last, more, err)
	}
}

func TestTailRefusesASymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.log")
	writeLog(t, target, records(1))
	link := filepath.Join(dir, "audit.log")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, _, err := Tail(link, 0, 10); err == nil {
		t.Fatal("Tail() followed a symlink")
	}
}

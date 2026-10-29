package logs

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/id"
)

func store(t *testing.T) *Store {
	t.Helper()
	return New(filepath.Join(t.TempDir(), "logs"))
}

func runID(t *testing.T) string {
	t.Helper()
	id, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAppendReadAndRemove(t *testing.T) {
	t.Parallel()
	s := store(t)
	run := runID(t)
	if n, err := s.Append("demo", run, 1, 0, []byte("hello")); err != nil || n != 5 {
		t.Fatalf("append = %d, %v", n, err)
	}
	if n, err := s.Append("demo", run, 1, 5, []byte(" world")); err != nil || n != 11 {
		t.Fatalf("append = %d, %v", n, err)
	}
	if n, err := s.Size("demo", run, 1); err != nil || n != 11 {
		t.Fatalf("size = %d, %v", n, err)
	}
	f, info, err := s.Open("demo", run, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if info.Size() != 11 {
		t.Fatalf("info size = %d", info.Size())
	}
	data, err := io.ReadAll(f)
	if err != nil || string(data) != "hello world" {
		t.Fatalf("read = %q, %v", data, err)
	}
	if err := s.Sync("demo", run, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove("demo", run, 1); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Size("demo", run, 1); err != nil || n != 0 {
		t.Fatalf("size after remove = %d, %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(s.root, "demo", run, "1.log")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("log still exists: %v", err)
	}
}

func TestAppendRefusesAGapAndAnOversizedLog(t *testing.T) {
	t.Parallel()
	s := store(t)
	run := runID(t)
	if _, err := s.Append("demo", run, 1, 4, []byte("x")); !errors.Is(err, ErrOffset) {
		t.Fatalf("gap = %v, want ErrOffset", err)
	}
	if _, err := s.Append("demo", run, 1, s.max, []byte("x")); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("past cap = %v, want ErrTooLarge", err)
	}
}

func TestPathRefusesBadComponents(t *testing.T) {
	t.Parallel()
	s := store(t)
	run := runID(t)
	for _, tc := range []struct {
		repo    string
		run     string
		attempt int
	}{
		{"../escape", run, 1},
		{"demo", "../escape", 1},
		{"demo", run, 0},
	} {
		if _, err := s.Append(tc.repo, tc.run, tc.attempt, 0, []byte("x")); err == nil {
			t.Fatalf("accepted repo=%q run=%q attempt=%d", tc.repo, tc.run, tc.attempt)
		}
	}

}

package agent

import (
	"os"
	"strings"
	"testing"

	"github.com/rodent-software/vole/ci/redact"
)

func TestSpoolKeepsWhatFits(t *testing.T) {
	t.Parallel()
	s, err := newSpool(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	if s.Len() != 6 {
		t.Fatalf("Len = %d, want 6", s.Len())
	}
	if err := s.seal(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "hello\n" {
		t.Fatalf("log = %q", raw)
	}
}

// A capped log reports the whole write as taken, because a short write would kill
// the process producing it; the excess is dropped and the file says so.
func TestSpoolTruncatesAndSaysSo(t *testing.T) {
	t.Parallel()
	s, err := newSpool(16)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n, err := s.Write(make([]byte, 100)); err != nil || n != 100 {
		t.Fatalf("Write = %d, %v; want 100, nil", n, err)
	}
	if s.Len() != 16 {
		t.Fatalf("Len = %d, want the cap", s.Len())
	}
	if err := s.seal(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= 16 {
		t.Fatalf("the truncation note was not appended: %d bytes", len(raw))
	}
	if !strings.Contains(string(raw), "log truncated") {
		t.Fatalf("the log does not say it was truncated: %q", raw)
	}
	// Step ranges are computed from Len, which never exceeds the cap, so a range can
	// never name bytes the note overwrote.
	if s.Len() > 16 {
		t.Fatalf("Len = %d after sealing, want at most the cap", s.Len())
	}
}

func TestSpoolCloseRemovesTheFile(t *testing.T) {
	t.Parallel()
	s, err := newSpool(1024)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	name := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatalf("the log file survived Close: %v", err)
	}
}

func TestCheckArtifactLimits(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(work+"/"+name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a", "12345")
	files := []artifactFile{{Path: "a", Name: "a"}}
	if err := checkArtifactLimits(work, files); err != nil {
		t.Fatalf("a small artifact set was refused: %v", err)
	}
	many := make([]artifactFile, MaxRunArtifactFiles+1)
	for i := range many {
		many[i] = artifactFile{Path: "a", Name: "a"}
	}
	if err := checkArtifactLimits(work, many); err == nil {
		t.Fatal("too many artifact files were accepted")
	}
	// A sparse file is a 4 GiB stat result that costs no disk, which is how the byte
	// limit can be tested without writing 4 GiB.
	bigPath := work + "/big"
	if err := os.WriteFile(bigPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(bigPath, MaxRunArtifactBytes+1); err != nil {
		t.Skipf("this filesystem does not support a sparse file: %v", err)
	}
	big := []artifactFile{{Path: "big", Name: "big"}}
	if err := checkArtifactLimits(work, big); err == nil {
		t.Fatal("an oversized artifact set was accepted")
	}
}

// A secret is removed before the bytes reach the file, so the streamer and the
// instance's copy are masked by construction rather than by a later pass.
func TestSpoolMasksSecretValues(t *testing.T) {
	t.Parallel()
	s, err := newSpool(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetMask(redact.New([]string{"s3cret-token"}))

	// Two writes, because a pipe splits wherever it likes.
	if _, err := s.Write([]byte("token=s3cret-")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("token\n")); err != nil {
		t.Fatal(err)
	}
	if err := s.seal(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "token="+redact.Placeholder+"\n" {
		t.Fatalf("log = %q", raw)
	}
	if s.Len() != int64(len(raw)) {
		t.Fatalf("Len = %d, file = %d bytes; step offsets must match the file", s.Len(), len(raw))
	}
}

// The held-back tail is flushed when the log is sealed, so a value at the very end
// is masked rather than missing.
func TestSpoolFlushesTheMaskedTail(t *testing.T) {
	t.Parallel()
	s, err := newSpool(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetMask(redact.New([]string{"s3cret-token"}))
	if _, err := s.Write([]byte("done s3cret-token")); err != nil {
		t.Fatal(err)
	}
	if err := s.seal(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(s.Path())
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "done "+redact.Placeholder {
		t.Fatalf("log = %q", raw)
	}
}

// The runner flushes at the end of each step, so a few held-back bytes do not make
// the next step's range start early.
func TestSpoolFlushEndsAStepRange(t *testing.T) {
	t.Parallel()
	s, err := newSpool(1024)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.SetMask(redact.New([]string{"s3cret-token"}))
	start := s.Len()
	if _, err := s.Write([]byte("step one s3cret-token")); err != nil {
		t.Fatal(err)
	}
	s.Flush()
	want := int64(len("step one ") + len(redact.Placeholder))
	if end := s.Len(); end != start+want {
		t.Fatalf("step range = %d bytes, want %d", end-start, want)
	}
}

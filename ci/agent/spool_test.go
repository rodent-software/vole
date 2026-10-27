package agent

import (
	"os"
	"strings"
	"testing"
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

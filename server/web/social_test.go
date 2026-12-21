package web

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSocialDescriptionTruncatesAtAWordBoundary(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("forge ", 60)
	got := socialDescription(long)
	if !utf8.ValidString(got) {
		t.Fatalf("description is not valid UTF-8: %q", got)
	}
	if n := len([]rune(got)); n > socialDescriptionLimit {
		t.Fatalf("description has %d runes, want at most %d: %q", n, socialDescriptionLimit, got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("description was not shortened with an ellipsis: %q", got)
	}
	if strings.HasSuffix(strings.TrimSuffix(got, "…"), "for") {
		t.Fatalf("description cut through a word: %q", got)
	}
	if got := socialDescription("  short\n description  "); got != "short description" {
		t.Fatalf("short description = %q", got)
	}
}

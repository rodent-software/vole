package agent

import (
	"strings"
	"testing"
	"unicode/utf8"

	"rodent.software/vole/ci/runs"
)

// A failure that never reached a step keeps one line for the record: the log already
// holds the whole story, and the record's copy is display text beside a status.
func TestFailureLineIsOneBoundedLine(t *testing.T) {
	t.Parallel()
	if got, want := failureLine("building image-file \"verify\" exited 125\nthe disk is full"),
		`building image-file "verify" exited 125 the disk is full`; got != want {
		t.Fatalf("failureLine = %q, want %q", got, want)
	}
	long := strings.Repeat("x", runs.MaxFailureMessage+50)
	if got := len(failureLine(long)); got != runs.MaxFailureMessage {
		t.Fatalf("a long message is %d bytes, want %d", got, runs.MaxFailureMessage)
	}
	// The cut can land in the middle of a rune, and the record refuses text that is
	// not valid UTF-8; bound it without producing bytes it would refuse.
	multibyte := "a" + strings.Repeat("é", 200)
	cut := failureLine(multibyte)
	if !utf8.ValidString(cut) {
		t.Fatalf("the cut message is not valid UTF-8: %q", cut)
	}
	if len(cut) > runs.MaxFailureMessage {
		t.Fatalf("the cut message is %d bytes", len(cut))
	}
}

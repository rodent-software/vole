package server_test

import (
	"strings"
	"testing"
)

func TestUnsavedFormTrackingAndInlineCancelReset(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, script := f.get("/-/static/app.js")
	if code != 200 {
		t.Fatalf("app.js = %d", code)
	}
	for _, want := range []string{
		"beforeunload", "dirtyForms", "data-no-dirty", "form.method.toLowerCase() !== 'post'",
		"htmx:afterRequest", "event.returnValue = ''", "form.reset();",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("app.js is missing unsaved-change behavior %q", want)
		}
	}
	// Inline editors cancel back to their rendered value instead of keeping a
	// discarded draft marked dirty.
	if got := strings.Count(script, "form.reset();"); got < 3 {
		t.Fatalf("inline cancel handlers call reset %d times, want at least 3", got)
	}
}

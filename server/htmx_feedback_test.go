package server_test

import (
	"strings"
	"testing"
)

func TestHTMXErrorBannerAndFocusHooks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.get("/")
	if code != 200 || !strings.Contains(body, `data-htmx-error`) ||
		!strings.Contains(body, `data-htmx-retry`) ||
		!strings.Contains(body, `data-htmx-dismiss`) ||
		!strings.Contains(body, `data-htmx-status`) ||
		!strings.Contains(body, `aria-live="polite"`) {
		t.Fatalf("shell is missing HTMX error feedback: code=%d\n%s", code, body)
	}
	code, script := f.get("/-/static/app.js")
	if code != 200 {
		t.Fatalf("app.js = %d", code)
	}
	for _, want := range []string{
		"htmx:responseError", "htmx:sendError", "htmx:timeout", "htmx:targetError",
		"htmx:afterSwap", "htmx:beforeRequest", "htmx:afterRequest",
		"data-htmx-retry", "[autofocus], [data-swap-focus]",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("app.js is missing %q", want)
		}
	}
}

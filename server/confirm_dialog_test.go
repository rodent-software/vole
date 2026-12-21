package server_test

import (
	"strings"
	"testing"
)

func TestConfirmationDialogMarkupAndScript(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.get("/")
	if code != 200 || !strings.Contains(body, `data-confirm-dialog`) ||
		!strings.Contains(body, `data-confirm-message`) ||
		!strings.Contains(body, `data-confirm-accept`) ||
		!strings.Contains(body, `data-confirm-cancel`) ||
		!strings.Contains(body, `method="dialog"`) {
		t.Fatalf("shell is missing the confirmation dialog: code=%d\n%s", code, body)
	}
	code, script := f.get("/-/static/app.js")
	if code != 200 || !strings.Contains(script, "data-confirm-dialog") ||
		!strings.Contains(script, "showModal") ||
		!strings.Contains(script, "returnValue === 'confirm'") ||
		!strings.Contains(script, "requestSubmit") {
		t.Fatalf("app.js does not drive the confirmation dialog: code=%d", code)
	}
}

package server_test

import (
	"strings"
	"testing"
)

func TestStatusPageSummarizesTheInstance(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if code, body := f.get("/status"); code != 200 || !strings.Contains(body, "All core services are responding") {
		t.Fatalf("status page = %d:\n%s", code, body)
	}
	_, body := f.get("/status")
	for _, want := range []string{"Accounts", "Repositories", "Queued runs", "Runners", "identity", "queue", "/status"} {
		if !strings.Contains(body, want) {
			t.Fatalf("status page does not show %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, f.repo) {
		t.Fatalf("status page named a repository:\n%s", body)
	}
}

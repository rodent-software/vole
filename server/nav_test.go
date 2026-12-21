package server_test

// The global bar: which destinations it offers, and which one it says you are on.

import (
	"net/http"
	"strings"
	"testing"
)

// TestHomeIsTheGlobalDestination: the tilde brand is the home destination. Its
// accessible name keeps the instance name, and it is current only on the landing
// page: a repository page has its own tabs saying where the reader is, so the
// global bar must not claim they are on Home.
func TestHomeIsTheGlobalDestination(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	code, body := f.get("/")
	if code != http.StatusOK {
		t.Fatalf("/ = %d", code)
	}
	if !strings.Contains(body, `<a class="brand active" href="/" aria-label="Vole home" aria-current="page">`) {
		t.Fatalf("/ does not mark the tilde brand current:\n%s", body)
	}
	if strings.Contains(body, `>Home</a>`) {
		t.Fatalf("/ still has a separate Home nav link:\n%s", body)
	}
	if !strings.Contains(body, `class="icon"`) {
		t.Fatalf("/ renders the global links without icons")
	}

	// A repository page is not the landing page. Its own header tabs carry the
	// context, so the brand must not take that role from them.
	code, body = f.get("/" + f.repo)
	if code != http.StatusOK {
		t.Fatalf("/%s = %d", f.repo, code)
	}
	if strings.Contains(body, `class="brand active"`) {
		t.Fatalf("repository page marks the brand current:\n%s", body)
	}

	// Activity is a different destination, so it takes over, which is what makes
	// the bar say where you are.
	code, body = f.get("/-/activity")
	if code != http.StatusOK {
		t.Fatalf("/-/activity = %d", code)
	}
	if strings.Contains(body, `class="brand active"`) {
		t.Fatalf("/-/activity marks the brand current:\n%s", body)
	}
	if !strings.Contains(body, `class="active" href="/-/activity"`) {
		t.Fatalf("/-/activity does not mark Activity current:\n%s", body)
	}
}

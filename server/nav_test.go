package server_test

// The global bar: which destinations it offers, and which one it says you are on.

import (
	"net/http"
	"strings"
	"testing"
)

// TestProjectsIsTheWayHome: the bar needs a text destination for the landing page.
// The emblem links there too, but a mark is not a label, and "Projects" is what
// the landing page is a list of. It marks itself current wherever the repository
// list is the context: the landing page and a repository page alike.
func TestProjectsIsTheWayHome(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	for _, path := range []string{"/", "/r/" + f.repo} {
		code, body := f.get(path)
		if code != http.StatusOK {
			t.Fatalf("%s = %d", path, code)
		}
		if !strings.Contains(body, ">Projects</a>") {
			t.Fatalf("%s has no Projects link:\n%s", path, body)
		}
		if !strings.Contains(body, `class="active" href="/" aria-current="page"`) {
			t.Fatalf("%s does not mark Projects current:\n%s", path, body)
		}
		if !strings.Contains(body, `class="icon"`) {
			t.Fatalf("%s renders the Projects link without an icon", path)
		}
	}

	// Activity is a different destination, so Projects stops being current — and
	// Activity takes over, which is what makes the bar say where you are.
	code, body := f.get("/activity")
	if code != http.StatusOK {
		t.Fatalf("/activity = %d", code)
	}
	if strings.Contains(body, `class="active" href="/"`) {
		t.Fatalf("/activity marks Projects current:\n%s", body)
	}
	if !strings.Contains(body, `class="active" href="/activity"`) {
		t.Fatalf("/activity does not mark Activity current:\n%s", body)
	}
}

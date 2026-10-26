package server_test

// Dev login is a loopback-only development shortcut: no passkey ceremony, no
// HTTPS, but the same session and CSRF machinery every write uses.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge/config"
)

func TestDevLoginSignsInALoopbackBrowser(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.DevLogin = "keenan" })
	f.publish(f.repo)

	resp, body := f.browserGet(t, "/r/"+f.repo+"/issues", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("issues page = %d\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "New issue") {
		t.Fatalf("dev login did not grant the owner's write controls:\n%s", body)
	}
	if !strings.Contains(body, `title="Development sign-in"`) {
		t.Fatalf("the page does not mark the development session:\n%s", body)
	}
	var dev *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "vole_dev_session" {
			dev = c
		}
	}
	if dev == nil {
		t.Fatal("no development session cookie was set")
	}
	if dev.Secure {
		t.Fatal("the loopback dev cookie is Secure; an HTTP preview cannot return it")
	}
}

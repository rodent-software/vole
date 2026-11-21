package web

// What the browser is told about the transport, where generated links point, and
// what happens when too many pages want git at once.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/config"
)

// The SSH link has to name a host a person can connect to. ssh_addr is a bind
// address, so a configured public_url names the instance and the listener only
// contributes the port.
func TestSSHURLUsesTheConfiguredHost(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		addr       string
		public     string
		user       string
		wantPrefix string
	}{
		{"wildcard bind, configured name", "0.0.0.0:2222", "https://rodent.software", "", "ssh://git@rodent.software:2222/"},
		{"default port is not written", "0.0.0.0:22", "https://forge.example.com", "", "ssh://git@forge.example.com/"},
		{"no public_url falls back to the listener", "127.0.0.1:2222", "", "", "ssh://git@127.0.0.1:2222/"},
		{"ipv6 listener keeps its brackets", "[::1]:2222", "", "", "ssh://git@[::1]:2222/"},
		// A host that already has a `git` account for another forge names its own,
		// and the link has to say so or every clone fails to log in.
		{"a configured account name", "0.0.0.0:22", "https://forge.example.com", "vole-git", "ssh://vole-git@forge.example.com/"},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := &Web{Cfg: &config.Config{SSHAddr: c.addr, PublicURL: c.public, SSHUser: c.user}}
			if got, want := w.sshURL("demo"), c.wantPrefix+"demo.git"; got != want {
				t.Fatalf("sshURL = %q, want %q", got, want)
			}
		})
	}
}

// TestCloneURLPrefersTheConfiguredOrigin: a link the browser hands to a terminal
// must not be a link an attacker chose with a Host header.
func TestCloneURLPrefersTheConfiguredOrigin(t *testing.T) {
	t.Parallel()
	w := &Web{Cfg: &config.Config{PublicURL: "https://forge.example.com"}}
	r := httptest.NewRequest("GET", "http://internal:8080/demo", nil)
	r.Host = "evil.example"
	r.Header.Set("X-Forwarded-Proto", "http")
	r.Header.Set("X-Forwarded-Host", "evil.example")
	if got, want := w.cloneURL(r, "demo"), "https://forge.example.com/demo.git"; got != want {
		t.Fatalf("cloneURL = %q, want %q", got, want)
	}
}

// Without a public_url the origin is all there is. The forwarding header is only
// believed when the instance says a proxy is in front of it.
func TestCloneURLFallsBackToTheRequestOrigin(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/demo", nil)
	r.Host = "127.0.0.1:8080"
	r.Header.Set("X-Forwarded-Proto", "https")

	w := &Web{Cfg: &config.Config{}}
	if got, want := w.cloneURL(r, "demo"), "http://127.0.0.1:8080/demo.git"; got != want {
		t.Fatalf("cloneURL without a proxy = %q, want %q", got, want)
	}
	w = &Web{Cfg: &config.Config{GitHTTPClientIPHeader: "X-Forwarded-For"}}
	if got, want := w.cloneURL(r, "demo"), "https://127.0.0.1:8080/demo.git"; got != want {
		t.Fatalf("cloneURL behind a declared proxy = %q, want %q", got, want)
	}
}

// A site link follows the forge's scheme: an http link from an https page is a
// mixed-content warning, and the site is not actually served over http.
func TestSiteURLFollowsTheForgeScheme(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest("GET", "http://forge.example.com/", nil)
	cases := []struct {
		public string
		want   string
	}{
		{"", "http://demo.forge.example.com"},
		{"https://forge.example.com", "https://demo.forge.example.com"},
	}
	for _, c := range cases {
		w := &Web{Cfg: &config.Config{PublicURL: c.public, PagesDomain: "forge.example.com"}}
		if got := w.siteURL(r, "demo"); got != c.want {
			t.Fatalf("public_url %q: siteURL = %q, want %q", c.public, got, c.want)
		}
	}
	if got := (&Web{Cfg: &config.Config{}}).siteURL(r, "demo"); got != "" {
		t.Fatalf("sites are disabled but siteURL = %q", got)
	}
}

func TestSecurityHeadersCloseTheSurface(t *testing.T) {
	t.Parallel()
	w := &Web{Cfg: &config.Config{PublicURL: "https://forge.example.com"}}
	rw := httptest.NewRecorder()
	w.securityHeaders(rw, httptest.NewRequest("GET", "https://forge.example.com/", nil))

	csp := rw.Header().Get("Content-Security-Policy")
	for _, want := range []string{
		"script-src 'self'", "style-src 'self'", "object-src 'none'", "base-uri 'none'",
		// The model viewer decodes an embedded texture from a blob it created.
		"img-src 'self' data: blob:", "connect-src 'self' blob:",
	} {
		if !strings.Contains(csp, want) {
			t.Fatalf("CSP is missing %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "unsafe-inline") {
		t.Fatalf("CSP still allows inline styles or scripts: %s", csp)
	}
	for header, want := range map[string]string{
		"Permissions-Policy":           "camera=()",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
	} {
		if got := rw.Header().Get(header); !strings.Contains(got, want) {
			t.Fatalf("%s = %q, want it to contain %q", header, got, want)
		}
	}
}

// TestGitSlotRefusesWhenSaturated: the pool is a bound, so a page past it is told
// to come back rather than queued behind an unbounded number of readers.
func TestGitSlotRefusesWhenSaturated(t *testing.T) {
	t.Parallel()
	w := &Web{Cfg: &config.Config{}, gitSem: make(chan struct{}, 1), gitWait: 20 * time.Millisecond}
	release, ok := w.gitSlot(httptest.NewRecorder(), httptest.NewRequest("GET", "/demo/search", nil))
	if !ok {
		t.Fatal("the first page could not take a slot")
	}
	rw := httptest.NewRecorder()
	if _, ok := w.gitSlot(rw, httptest.NewRequest("GET", "/demo/search", nil)); ok {
		t.Fatal("a page past the pool was accepted")
	}
	if rw.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rw.Code)
	}
	if rw.Header().Get("Retry-After") == "" {
		t.Fatal("a busy answer without Retry-After")
	}
	release()
	if _, ok := w.gitSlot(httptest.NewRecorder(), httptest.NewRequest("GET", "/demo/search", nil)); !ok {
		t.Fatal("a released slot was not reusable")
	}
}

// sameOriginRequest is the check beside the CSRF token: a request that names
// another origin is refused even with the right token.
func TestSameOriginRequest(t *testing.T) {
	t.Parallel()
	w := &Web{Cfg: &config.Config{PublicURL: "https://forge.example.com"}}
	r := httptest.NewRequest("POST", "https://forge.example.com/logout", nil)

	if !w.sameOriginRequest(r) {
		t.Fatal("a request with no Origin or Referer was refused")
	}
	r.Header.Set("Origin", "https://forge.example.com")
	if !w.sameOriginRequest(r) {
		t.Fatal("same-origin request was refused")
	}
	r.Header.Set("Origin", "https://evil.example")
	if w.sameOriginRequest(r) {
		t.Fatal("a cross-origin request was accepted")
	}
	r.Header.Del("Origin")
	r.Header.Set("Referer", "https://evil.example/page")
	if w.sameOriginRequest(r) {
		t.Fatal("a cross-origin referrer was accepted")
	}
	r.Header.Set("Origin", "null")
	if w.sameOriginRequest(r) {
		t.Fatal("the opaque origin was accepted")
	}
}

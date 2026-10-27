package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rodent-software/vole/forge/config"
	"github.com/rodent-software/vole/forge/identity"
)

func TestDevLoginRefusesANonLoopbackListener(t *testing.T) {
	w := &Web{}
	err := w.enableDevLogin(&config.Config{HTTPAddr: "0.0.0.0:8080", DevLogin: "keenan"})
	if err == nil {
		t.Fatal("dev_login accepted a listener that is not loopback")
	}
}

// TestDevLoginRefusesAPublicInstance: development login is a credential-free
// session, so it may not be configured on an instance that is reachable by name.
func TestDevLoginRefusesAPublicInstance(t *testing.T) {
	for _, cfg := range []*config.Config{
		{HTTPAddr: "127.0.0.1:8080", DevLogin: "keenan", PublicURL: "https://forge.example.com"},
		{HTTPAddr: "127.0.0.1:8080", DevLogin: "keenan", HTTPSAddr: ":443"},
	} {
		if err := (&Web{}).enableDevLogin(cfg); err == nil {
			t.Fatalf("dev_login accepted an instance with public_url %q / https_addr %q", cfg.PublicURL, cfg.HTTPSAddr)
		}
	}
}

func TestDevLoginRequestOnlyFromTheConfiguredListener(t *testing.T) {
	cfg := &config.Config{HTTPAddr: "127.0.0.1:8080", DevLogin: "keenan", DevOnly: true}
	w := &Web{Cfg: cfg, devAccount: &identity.Account{Name: "keenan", Status: "active"}}

	// The request a development browser makes.
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	if !w.devLoginRequest(r) {
		t.Fatal("dev login did not apply to a request to the configured loopback listener")
	}

	// A loopback proxy forwarding a public name.
	r.Host = "forge.example.com"
	if w.devLoginRequest(r) {
		t.Fatal("dev login applied to a non-loopback Host through a local proxy")
	}

	// A proxy that rewrites Host to a loopback name, which the old check allowed.
	r.Host = "127.0.0.1"
	if w.devLoginRequest(r) {
		t.Fatal("dev login applied to a proxy-rewritten Host without the configured port")
	}
	r.Host = "127.0.0.1:8080"
	if !w.devLoginRequest(r) {
		t.Fatal("dev login stopped applying to the configured listener")
	}

	// And a proxy that keeps Host intact but announces itself.
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	if w.devLoginRequest(r) {
		t.Fatal("dev login applied to a proxied request")
	}
}

// TestDevLoginIgnoresANonLoopbackPeer: a listener bound to 0.0.0.0 accepts remote
// connections, and no Host header makes those local.
func TestDevLoginIgnoresANonLoopbackPeer(t *testing.T) {
	cfg := &config.Config{HTTPAddr: "127.0.0.1:8080", DevLogin: "keenan", DevOnly: true}
	w := &Web{Cfg: cfg, devAccount: &identity.Account{Name: "keenan", Status: "active"}}
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/", nil)
	r.RemoteAddr = "198.51.100.7:5000"
	if w.devLoginRequest(r) {
		t.Fatal("dev login applied to a remote address")
	}
}

func TestDevLoginOptOutCookie(t *testing.T) {
	cfg := &config.Config{HTTPAddr: "127.0.0.1:8080", DevLogin: "keenan", DevOnly: true}
	w := &Web{Cfg: cfg, devAccount: &identity.Account{Name: "keenan", Status: "active"}}
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	r.AddCookie(&http.Cookie{Name: devOffCookieName, Value: "1"})
	if w.devLoginRequest(r) {
		t.Fatal("dev login ignored the opt-out cookie")
	}
}

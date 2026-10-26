package server

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge/config"
	"golang.org/x/crypto/acme"
)

func testACMEConfig(t *testing.T) *config.Config {
	t.Helper()
	return &config.Config{
		DataDir:   t.TempDir(),
		HTTPAddr:  "127.0.0.1:8080",
		HTTPSAddr: "127.0.0.1:8443",
		PublicURL: "https://Forge.Example.com",
	}
}

func TestACMEDerivesTheHostFromPublicURL(t *testing.T) {
	t.Parallel()
	cfg := testACMEConfig(t)
	a, err := newACME(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.hostNames(); len(got) != 1 || got[0] != "forge.example.com" {
		t.Fatalf("hosts = %v, want [forge.example.com]", got)
	}
	if _, err := os.Stat(cfg.ACMECachePath()); err != nil {
		t.Fatalf("cache directory was not created: %v", err)
	}
	found := false
	for _, proto := range a.tlsConfig().NextProtos {
		if proto == acme.ALPNProto {
			found = true
		}
	}
	if !found {
		t.Fatalf("TLS config does not offer %q: %v", acme.ALPNProto, a.tlsConfig().NextProtos)
	}
	if a.tlsConfig().MinVersion != tls.VersionTLS12 {
		t.Fatalf("MinVersion = %x, want TLS 1.2", a.tlsConfig().MinVersion)
	}
}

// A host from acme_domains is enough on its own; public_url is optional and may
// be left for another day.
func TestACMEAcceptsExplicitDomainsWithoutPublicURL(t *testing.T) {
	t.Parallel()
	cfg := testACMEConfig(t)
	cfg.PublicURL = ""
	cfg.ACMEDomains = []string{"git.example.com", "Forge.Example.com."}
	a, err := newACME(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.hostNames(); strings.Join(got, ",") != "forge.example.com,git.example.com" {
		t.Fatalf("hosts = %v", got)
	}
	for _, host := range []string{"forge.example.com", "git.example.com"} {
		if err := a.allows(context.Background(), host); err != nil {
			t.Fatalf("allows(%q) = %v", host, err)
		}
	}
	if err := a.allows(context.Background(), "other.example.com"); err == nil {
		t.Fatal("an unlisted host was allowed")
	}
}

// A request must be able to redirect to the configured HTTPS address, including
// the port when it is not 443. The unknown-host case is 404 rather than a
// redirect that reflects an attacker's Host header.
func TestACMEHTTPRedirectsOnlyKnownHosts(t *testing.T) {
	t.Parallel()
	cfg := testACMEConfig(t)
	a, err := newACME(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := a.httpHandler()

	req := httptest.NewRequest(http.MethodGet, "http://forge.example.com/r/demo?tab=code", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMovedPermanently {
		t.Fatalf("status = %d, want 301", rec.Code)
	}
	if got, want := rec.Header().Get("Location"), "https://forge.example.com:8443/r/demo?tab=code"; got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}

	req = httptest.NewRequest(http.MethodGet, "http://elsewhere.example.com/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown host status = %d, want 404", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Fatalf("unknown host redirected to %q", loc)
	}
}

// The default HTTPS port is omitted from a redirect so the URL is the canonical
// one people expect.
func TestACMEHTTPRedirectOmitsTheDefaultPort(t *testing.T) {
	t.Parallel()
	cfg := testACMEConfig(t)
	cfg.HTTPSAddr = ":443"
	a, err := newACME(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodHead, "http://forge.example.com/status", nil)
	rec := httptest.NewRecorder()
	a.httpHandler().ServeHTTP(rec, req)
	if got, want := rec.Header().Get("Location"), "https://forge.example.com/status"; got != want {
		t.Fatalf("Location = %q, want %q", got, want)
	}
}

// Site hosts are certificates on demand, but only for repositories that are
// publicly readable. Otherwise any Host header could make the certificate
// authority issue a name, which is both a cache of junk and a route to a rate
// limit, and a private repository's name would reach a public certificate log.
func TestACMESiteCertificatesRequireAPublicRepository(t *testing.T) {
	t.Parallel()
	cfg := testACMEConfig(t)
	cfg.PagesDomain = "pages.example.com"
	a, err := newACME(cfg, func(name string) bool { return name == "demo" })
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{
		"demo.pages.example.com":      true,
		"demo.pages.example.com:443":  true, // HostPolicy is called without a port, but normalize anyway
		"missing.pages.example.com":   false,
		"deep.demo.pages.example.com": false,
		"pages.example.com":           false,
		"forge.example.com":           true,
	} {
		err := a.allows(context.Background(), host)
		if (err == nil) != want {
			t.Errorf("allows(%q) = %v, want allowed=%v", host, err, want)
		}
	}
}

func TestACMERejectsInvalidCertificateHosts(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", "forge", "*.example.com", "https://example.com", "example.com:443", "127.0.0.1", "-forge.example.com", "for ge.example.com"} {
		if host, err := certificateHost(raw); err == nil {
			t.Errorf("certificateHost(%q) = %q, want an error", raw, host)
		}
	}
	if host, err := certificateHost("Forge.Example.com."); err != nil || host != "forge.example.com" {
		t.Fatalf("certificateHost = %q, %v", host, err)
	}
}

func TestACMERequiresAnHTTPsPublicURL(t *testing.T) {
	t.Parallel()
	cfg := testACMEConfig(t)
	cfg.PublicURL = "http://forge.example.com"
	if _, err := newACME(cfg, nil); err == nil {
		t.Fatal("an http public_url was accepted with https_addr")
	}

	cfg = testACMEConfig(t)
	cfg.PublicURL = ""
	if _, err := newACME(cfg, nil); err == nil {
		t.Fatal("https_addr without a certificate host was accepted")
	}
}

func TestACMEDefaultsAndOverridesTheCacheDirectory(t *testing.T) {
	t.Parallel()
	cfg := testACMEConfig(t)
	if got, want := cfg.ACMECachePath(), filepath.Join(cfg.DataDir, "acme"); got != want {
		t.Fatalf("default cache = %q, want %q", got, want)
	}
	cfg.ACMECacheDir = filepath.Join(t.TempDir(), "certs")
	if got := cfg.ACMECachePath(); got != cfg.ACMECacheDir {
		t.Fatalf("cache = %q, want %q", got, cfg.ACMECacheDir)
	}
}

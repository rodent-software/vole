package server

// The LFS batch response tells a git-lfs client where to download from. That href
// is followed by the client, so it must not be a host the caller chose.

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge/config"
)

func TestLFSObjectBasePrefersTheConfiguredOrigin(t *testing.T) {
	t.Parallel()
	s := &Server{Cfg: &config.Config{PublicURL: "https://forge.example.com"}}
	r := httptest.NewRequest("POST", "/git/demo.git"+objectShard+"objects/batch", nil)
	r.Host = "evil.example"
	r.Header.Set("X-Forwarded-Proto", "http")

	got := s.lfsObjectBase(r, "demo")
	if !strings.HasPrefix(got, "https://forge.example.com/git/demo.git") {
		t.Fatalf("lfsObjectBase = %q, want the configured origin", got)
	}
	if strings.Contains(got, "evil.example") {
		t.Fatalf("lfsObjectBase followed the request Host: %q", got)
	}
}

func TestLFSObjectBaseHonoursForwardedHeadersOnlyBehindAProxy(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest("POST", "/git/demo.git"+objectShard+"objects/batch", nil)
	r.Host = "127.0.0.1:8080"
	r.Header.Set("X-Forwarded-Proto", "https")

	s := &Server{Cfg: &config.Config{}}
	if got := s.lfsObjectBase(r, "demo"); !strings.HasPrefix(got, "http://127.0.0.1:8080/") {
		t.Fatalf("without a declared proxy lfsObjectBase = %q", got)
	}
	s = &Server{Cfg: &config.Config{GitHTTPClientIPHeader: "X-Forwarded-For"}}
	if got := s.lfsObjectBase(r, "demo"); !strings.HasPrefix(got, "https://127.0.0.1:8080/") {
		t.Fatalf("behind a declared proxy lfsObjectBase = %q", got)
	}
}

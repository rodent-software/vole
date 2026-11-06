package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/forge/config"
)

// TestRateLimitKeysAreBounded: a client-supplied string can be long, but the
// table must not grow by that length. A short key stays readable; a long one is
// hashed to a fixed size.
func TestRateLimitKeysAreBounded(t *testing.T) {
	t.Parallel()
	l := newRateLimiter(1, time.Minute)
	if ok, _ := l.allow("login:" + strings.Repeat("a", 1<<20)); !ok {
		t.Fatal("the first attempt was refused")
	}
	if len(l.m) != 1 {
		t.Fatalf("table has %d keys, want 1", len(l.m))
	}
	for key := range l.m {
		if len(key) > maxRateKeyBytes {
			t.Fatalf("stored key is %d bytes, limit %d", len(key), maxRateKeyBytes)
		}
		if !strings.HasPrefix(key, "sha256:") {
			t.Fatalf("a long key was not hashed: %q", key)
		}
	}
	if got := rateKey("short"); got != "short" {
		t.Fatalf("rateKey(short) = %q, want the key unchanged", got)
	}
}

// TestClientAddressIsBounded: a forwarding header is used as a rate-limit key
// and in a log line, so its length is capped even when the proxy trusts it.
func TestClientAddressIsBounded(t *testing.T) {
	t.Parallel()
	w := &Web{Cfg: &config.Config{GitHTTPClientIPHeader: "X-Forwarded-For"}}
	r := httptest.NewRequest("POST", "/auth/login/begin", nil)
	r.Header.Set("X-Forwarded-For", strings.Repeat("a", 1<<20))
	if got := w.clientAddress(r); len(got) > maxClientAddressBytes {
		t.Fatalf("client address is %d bytes, limit %d", len(got), maxClientAddressBytes)
	}
}

package web

// Hardening of the authentication surface: what the browser is told to cache,
// what HSTS covers, which budget answers a busy client, and what a login for an
// account that does not exist looks like.

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
)

// authWeb is a Web with browser sign-in enabled and a real roster, so the
// ceremony handlers have the stores they call without a whole server.
func authWeb(t *testing.T) *Web {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "instance.db")
	if err := identity.Init(path); err != nil {
		t.Fatal(err)
	}
	ident, err := identity.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ident.Close() })
	ident.AuditPath = filepath.Join(dir, "audit.log")
	cfg := &config.Config{DataDir: dir, PublicURL: "https://forge.example.com"}
	w, err := New(nil, nil, ident, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestHSTSFollowsTheTransportNotPasskeys(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		cfg     *config.Config
		tls     bool
		wantHST bool
	}{
		{"plain http with no public url", &config.Config{}, false, false},
		{"http public url", &config.Config{PublicURL: "http://forge.example.com"}, false, false},
		{"https public url behind a proxy", &config.Config{PublicURL: "https://forge.example.com"}, false, true},
		{"ACME listener answering plain HTTP", &config.Config{HTTPSAddr: ":443"}, false, false},
		{"request over TLS", &config.Config{}, true, true},
	}
	for _, c := range cases {
		w := &Web{Cfg: c.cfg}
		r := httptest.NewRequest("GET", "http://forge.example.com/", nil)
		if c.tls {
			r.TLS = &tls.ConnectionState{}
		}
		rw := httptest.NewRecorder()
		w.securityHeaders(rw, r)
		got := rw.Header().Get("Strict-Transport-Security")
		if (got != "") != c.wantHST {
			t.Fatalf("%s: HSTS = %q, want present=%v", c.name, got, c.wantHST)
		}
	}
}

// TestAuthPagesAreNotCached: an enrollment page, a sign-in form and an account
// page are per-browser state, and a page the browser re-requests from a cache is
// a token re-used from a cache.
func TestAuthPagesAreNotCached(t *testing.T) {
	t.Parallel()
	w := newTestWeb(t)
	for _, path := range []string{"/-/login", "/-/register", "/-/invite", "/-/welcome"} {
		rw := httptest.NewRecorder()
		switch path {
		case "/-/login":
			w.LoginPage(rw, httptest.NewRequest("GET", path, nil))
		case "/-/register":
			w.RegisterPage(rw, httptest.NewRequest("GET", path, nil))
		case "/-/invite":
			w.InvitePage(rw, httptest.NewRequest("GET", path, nil))
		case "/-/welcome":
			w.WelcomePage(rw, httptest.NewRequest("GET", path, nil))
		}
		if got := rw.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("%s: Cache-Control = %q, want no-store", path, got)
		}
		if got := rw.Header().Get("Pragma"); got != "no-cache" {
			t.Fatalf("%s: Pragma = %q, want no-cache", path, got)
		}
		// same-origin, not no-referrer: Firefox submits a form from a
		// no-referrer page with Origin: null, which the origin lock refuses.
		if got := rw.Header().Get("Referrer-Policy"); got != "same-origin" {
			t.Fatalf("%s: Referrer-Policy = %q, want same-origin", path, got)
		}
	}
}

// TestRateLimiterBudgets is the limiter itself: a window's worth of attempts is
// allowed, the next is refused with a wait, and a later window starts over.
func TestRateLimiterBudgets(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := newRateLimiter(2, time.Minute)
	l.now = func() time.Time { return now }

	for i := 0; i < 2; i++ {
		if ok, _ := l.allow("1.2.3.4"); !ok {
			t.Fatalf("attempt %d was refused inside the budget", i+1)
		}
	}
	ok, wait := l.allow("1.2.3.4")
	if ok {
		t.Fatal("the attempt past the budget was allowed")
	}
	if wait <= 0 || wait > time.Minute {
		t.Fatalf("wait = %s, want a positive wait inside the window", wait)
	}
	// Another key has its own budget.
	if ok, _ := l.allow("5.6.7.8"); !ok {
		t.Fatal("a different address shared another address's budget")
	}
	// The window passing resets it.
	now = now.Add(2 * time.Minute)
	if ok, _ := l.allow("1.2.3.4"); !ok {
		t.Fatal("the budget did not reset after the window")
	}
}

// TestAuthBeginIsRateLimited: the begin endpoint answers 429 with Retry-After once
// an address has spent its budget, and the refusal is a JSON error like every
// other failure on that endpoint.
func TestAuthBeginIsRateLimited(t *testing.T) {
	t.Parallel()
	w := authWeb(t)
	w.limits.beginAddress = newRateLimiter(2, time.Minute)

	attempt := func(addr string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/-/auth/login/begin", strings.NewReader(`{"username":"alice"}`))
		r.RemoteAddr = addr
		rw := httptest.NewRecorder()
		w.LoginBegin(rw, r)
		return rw
	}
	for i := 0; i < 2; i++ {
		if rw := attempt("203.0.113.9:1234"); rw.Code == http.StatusTooManyRequests {
			t.Fatalf("attempt %d was limited too early", i+1)
		}
	}
	rw := attempt("203.0.113.9:1234")
	if rw.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rw.Code)
	}
	if rw.Header().Get("Retry-After") == "" {
		t.Fatal("a 429 without Retry-After")
	}
	if !strings.Contains(rw.Body.String(), "too many attempts") {
		t.Fatalf("body = %q", rw.Body.String())
	}
	if rw := attempt("198.51.100.7:1234"); rw.Code == http.StatusTooManyRequests {
		t.Fatal("one address's budget limited another")
	}
}

// TestLoginBeginDoesNotSayWhetherAnAccountExists: an unknown account gets the
// same assertion request a real one does, so the endpoint cannot be asked whether
// somebody has an account here.
func TestLoginBeginDoesNotSayWhetherAnAccountExists(t *testing.T) {
	t.Parallel()
	w := authWeb(t)
	r := httptest.NewRequest("POST", "/-/auth/login/begin", strings.NewReader(`{"username":"nobody"}`))
	r.RemoteAddr = "127.0.0.1:1234"
	rw := httptest.NewRecorder()
	w.LoginBegin(rw, r)
	if rw.Code != http.StatusOK {
		t.Fatalf("unknown account begin = %d %s, want 200 with an assertion request",
			rw.Code, rw.Body.String())
	}
	body := rw.Body.String()
	if !strings.Contains(body, `"publicKey"`) || !strings.Contains(body, `"allowCredentials"`) {
		t.Fatalf("the decoy is not shaped like a real assertion request: %s", body)
	}
	for _, leak := range []string{"no passkey", "no such", "not found"} {
		if strings.Contains(body, leak) {
			t.Fatalf("the response names the account's state: %s", body)
		}
	}
}

// TestCeremonyStoreIsBounded: an anonymous client cannot grow the in-flight
// ceremony map past its cap, and expired ceremonies do not count against it.
func TestCeremonyStoreIsBounded(t *testing.T) {
	t.Parallel()
	s := newCeremonyStore()
	for i := 0; i < maxCeremonies; i++ {
		if _, err := s.put(ceremony{Kind: "login", Name: "account"}); err != nil {
			t.Fatalf("put %d: %v", i, err)
		}
	}
	if _, err := s.put(ceremony{Kind: "login", Name: "account"}); err == nil {
		t.Fatal("the ceremony map grew past its cap")
	}
	// Expiring them makes room again, because a put sweeps first.
	s.mu.Lock()
	for k, c := range s.m {
		c.Expires = time.Now().Add(-time.Second)
		s.m[k] = c
	}
	s.mu.Unlock()
	if _, err := s.put(ceremony{Kind: "login", Name: "account"}); err != nil {
		t.Fatalf("a swept store refused a ceremony: %v", err)
	}
}

// TestJSONEndpointsRequireTheCSRFHeader: the header is the only source for the
// JSON ceremonies. A form field is not accepted there, so a cross-site form post
// cannot carry a token the endpoint would read.
func TestJSONEndpointsRequireTheCSRFHeader(t *testing.T) {
	t.Parallel()
	w := authWeb(t)
	r := httptest.NewRequest("POST", "/-/account/passkeys/begin", strings.NewReader(`{"label":"x"}`))
	r.PostForm = map[string][]string{"csrf": {"from-the-form"}}
	if w.checkCSRF(r) {
		t.Fatal("the JSON CSRF check accepted a form field")
	}
	// The origin check applies to the JSON endpoints too: the same token from a
	// cross-origin page is refused.
	r = httptest.NewRequest("POST", "https://forge.example.com/account/passkeys/begin",
		strings.NewReader(`{"label":"x"}`))
	r.Header.Set("Origin", "https://evil.example")
	r.Header.Set("X-Vole-CSRF", "token")
	if w.checkCSRF(r) {
		t.Fatal("the JSON CSRF check ignored a foreign origin")
	}
}

// TestClientAddressUsesTheTrustedHeader: the address budget keys on the address
// the instance is configured to trust, and on the connection when it is not.
func TestClientAddressUsesTheTrustedHeader(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequest("POST", "/-/auth/login/begin", nil)
	r.RemoteAddr = "10.0.0.1:5000"
	r.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	if got := (&Web{}).clientAddress(r); got != "10.0.0.1" {
		t.Fatalf("clientAddress without a configured header = %q, want the connection", got)
	}
	w := &Web{Cfg: &config.Config{GitHTTPClientIPHeader: "X-Forwarded-For"}}
	if got := w.clientAddress(r); got != "203.0.113.9" {
		t.Fatalf("clientAddress with a trusted header = %q, want the first entry", got)
	}
}

// TestInviteTokensAreRedactedFromLogs: a request path that used to carry an
// enrollment token must not put it in a log line, whatever the log is for.
func TestInviteTokensAreRedactedFromLogs(t *testing.T) {
	t.Parallel()
	if got := loggablePath("/-/invite/" + "secret-token"); got != "/-/invite/[redacted]" {
		t.Fatalf("loggablePath kept the token: %q", got)
	}
	if got := loggablePath("/demo/issues"); got != "/demo/issues" {
		t.Fatalf("loggablePath changed an ordinary path: %q", got)
	}
	var lines []string
	w := newTestWeb(t)
	w.Logger = func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	rw := httptest.NewRecorder()
	w.serverError(rw, httptest.NewRequest("GET", "/-/invite/secret-token", nil), "boom")
	if len(lines) != 1 {
		t.Fatalf("logged %d lines, want 1", len(lines))
	}
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, "secret-token") {
		t.Fatalf("the log line names the token: %q", joined)
	}
	if !strings.Contains(joined, "/-/invite/[redacted]") {
		t.Fatalf("the log line does not show where the request went: %q", joined)
	}
}

// TestContributorWritesAreBudgeted: an untrusted account's browser writes are
// budgeted per hour, and the budget comes from the instance config.
func TestContributorWritesAreBudgeted(t *testing.T) {
	t.Parallel()
	limits := newAuthLimits(2)
	if limits.write.limit != 2 {
		t.Fatalf("write limit = %d, want 2", limits.write.limit)
	}
	if got := newAuthLimits(0).write.limit; got != defaultContributorWritesPerHour {
		t.Fatalf("default write limit = %d, want %d", got, defaultContributorWritesPerHour)
	}
	w := &Web{limits: limits}
	req := httptest.NewRequest("POST", "/demo/issues", nil)
	for i := 0; i < 2; i++ {
		if !w.limitForm(httptest.NewRecorder(), req, w.limits.write, "write:alice") {
			t.Fatalf("write %d was refused inside the budget", i+1)
		}
	}
	rw := httptest.NewRecorder()
	if w.limitForm(rw, req, w.limits.write, "write:alice") {
		t.Fatal("a write past the budget was accepted")
	}
	if rw.Code != http.StatusTooManyRequests || rw.Header().Get("Retry-After") == "" {
		t.Fatalf("refusal = %d, Retry-After %q", rw.Code, rw.Header().Get("Retry-After"))
	}
	// Another account has its own budget.
	if !w.limitForm(httptest.NewRecorder(), req, w.limits.write, "write:bob") {
		t.Fatal("one account's budget limited another")
	}
}

// TestOnlyUntrustedWritesAreBudgeted: maintainers and admins are trusted roles in
// the instance's threat model — they can change rules, push shared branches and run
// the instance — so the contributor budget does not apply to them.
func TestOnlyUntrustedWritesAreBudgeted(t *testing.T) {
	t.Parallel()
	for role, want := range map[access.Role]bool{
		access.None:       true,
		access.Read:       true,
		access.Contribute: true,
		access.Maintain:   false,
		access.Admin:      false,
	} {
		if got := writeBudgeted(role); got != want {
			t.Fatalf("writeBudgeted(%s) = %v, want %v", role, got, want)
		}
	}
}

// TestLoginBeginBoundsTheAccountName: an invalid name gets the same decoy as an
// unknown account, but it does not reach the rate limiter or ceremony store at
// whatever length the client sent.
func TestLoginBeginBoundsTheAccountName(t *testing.T) {
	t.Parallel()
	w := authWeb(t)
	huge := strings.Repeat("a", 1<<19)
	r := httptest.NewRequest("POST", "/-/auth/login/begin",
		strings.NewReader(`{"username":"`+huge+`"}`))
	r.RemoteAddr = "127.0.0.1:1234"
	rw := httptest.NewRecorder()
	w.LoginBegin(rw, r)
	if rw.Code != http.StatusOK {
		t.Fatalf("oversized name = %d %s, want the decoy 200", rw.Code, rw.Body.String())
	}
	if !strings.Contains(rw.Body.String(), `"allowCredentials"`) {
		t.Fatalf("the decoy is not shaped like an assertion request: %s", rw.Body.String())
	}
	w.limits.beginAccount.mu.Lock()
	defer w.limits.beginAccount.mu.Unlock()
	for key := range w.limits.beginAccount.m {
		if len(key) > maxRateKeyBytes {
			t.Fatalf("the limiter stored a %d-byte key, limit %d", len(key), maxRateKeyBytes)
		}
	}
}

// TestDynamicPagesArePrivate: a templated page is rendered for the viewer who
// asked for it, so a shared cache must not keep it.
func TestDynamicPagesArePrivate(t *testing.T) {
	t.Parallel()
	w := newTestWeb(t)
	rw := httptest.NewRecorder()
	w.notFound(rw, httptest.NewRequest("GET", "/example/issues/nope", nil))
	if got := rw.Header().Get("Cache-Control"); !strings.Contains(got, "private") {
		t.Fatalf("Cache-Control = %q, want a private directive", got)
	}
}

// TestLoginBeginSupportsDiscoverableSignIn: an empty account name starts the
// usernameless flow, so conditional UI has a challenge and the authenticator can
// return the account in the assertion.
func TestLoginBeginSupportsDiscoverableSignIn(t *testing.T) {
	t.Parallel()
	w := authWeb(t)
	r := httptest.NewRequest("POST", "/-/auth/login/begin", strings.NewReader(`{}`))
	r.RemoteAddr = "127.0.0.1:1234"
	rw := httptest.NewRecorder()
	w.LoginBegin(rw, r)
	if rw.Code != http.StatusOK {
		t.Fatalf("discoverable begin = %d %s, want 200", rw.Code, rw.Body.String())
	}
	var out struct {
		PublicKey struct {
			AllowCredentials []any  `json:"allowCredentials"`
			UserVerification string `json:"userVerification"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(rw.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode assertion request: %v", err)
	}
	if len(out.PublicKey.AllowCredentials) != 0 {
		t.Fatalf("discoverable begin named %d credentials, want none", len(out.PublicKey.AllowCredentials))
	}
	if out.PublicKey.UserVerification != "required" {
		t.Fatalf("userVerification = %q, want required", out.PublicKey.UserVerification)
	}
}

// TestRegistrationRequiresDiscoverableCredentials: a passkey that autofill cannot
// find is not a passkey for this product, so new registrations ask for a resident
// key and user verification.
func TestRegistrationRequiresDiscoverableCredentials(t *testing.T) {
	t.Parallel()
	w := authWeb(t)
	w.Cfg.OpenRegistration = true
	r := httptest.NewRequest("POST", "/-/auth/register/begin", strings.NewReader(`{"username":"alice"}`))
	r.RemoteAddr = "127.0.0.1:1234"
	rw := httptest.NewRecorder()
	w.RegisterBegin(rw, r)
	if rw.Code != http.StatusOK {
		t.Fatalf("register begin = %d %s, want 200", rw.Code, rw.Body.String())
	}
	var out struct {
		PublicKey struct {
			AuthenticatorSelection struct {
				ResidentKey      string `json:"residentKey"`
				UserVerification string `json:"userVerification"`
			} `json:"authenticatorSelection"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(rw.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode creation options: %v", err)
	}
	if out.PublicKey.AuthenticatorSelection.ResidentKey != "required" {
		t.Fatalf("residentKey = %q, want required", out.PublicKey.AuthenticatorSelection.ResidentKey)
	}
	if out.PublicKey.AuthenticatorSelection.UserVerification != "required" {
		t.Fatalf("userVerification = %q, want required", out.PublicKey.AuthenticatorSelection.UserVerification)
	}
}

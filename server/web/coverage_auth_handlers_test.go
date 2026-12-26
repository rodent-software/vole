package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
)

func authWebFixture(t *testing.T) *webFixture {
	t.Helper()
	f := newWebFixture(t)
	f.web.Cfg.PublicURL = "https://forge.example.com"
	auth, err := newAuth(f.web.Cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.web.Auth = auth
	return f
}

func authJSONRequest(t *testing.T, f *webFixture, who, target, body string, csrf bool, pathValues map[string]string) *http.Request {
	t.Helper()
	r := httptest.NewRequest("POST", target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if who != "" {
		acct := f.account(t, who)
		s := f.session
		if who != "alice" {
			var err error
			s, err = f.sessions.Create(who, nil, "auth-test")
			if err != nil {
				t.Fatal(err)
			}
		}
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, &principal{account: acct, session: s}))
		if csrf {
			r.Header.Set("X-Vole-CSRF", s.CSRF)
		}
	}
	for k, v := range pathValues {
		r.SetPathValue(k, v)
	}
	return r
}

func authServeJSON(t *testing.T, f *webFixture, who, target, body string, csrf bool, handler http.HandlerFunc, pathValues map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := authJSONRequest(t, f, who, target, body, csrf, pathValues)
	rw := httptest.NewRecorder()
	handler(rw, r)
	return rw
}

func responseCookie(rw *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, cookie := range rw.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func ceremonyRequest(t *testing.T, f *webFixture, method, target, body, cookieValue string) *http.Request {
	t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if cookieValue != "" {
		r.AddCookie(&http.Cookie{Name: ceremonyCookieName, Value: cookieValue})
	}
	return r
}

func TestAuthPagesAndLogout(t *testing.T) {
	f := authWebFixture(t)
	rw := httptest.NewRecorder()
	f.web.LoginPage(rw, httptest.NewRequest("GET", "/-/login?next=/demo", nil))
	if rw.Code != http.StatusOK || rw.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("LoginPage = %d %q", rw.Code, rw.Header().Get("Cache-Control"))
	}
	rw = httptest.NewRecorder()
	f.web.InvitePage(rw, httptest.NewRequest("GET", "/-/invite", nil))
	if rw.Code != http.StatusOK {
		t.Fatalf("InvitePage = %d", rw.Code)
	}
	rw = httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/-/invite/secret-token", nil)
	r.SetPathValue("token", "secret token")
	f.web.LegacyInvitePage(rw, r)
	if rw.Code != http.StatusSeeOther || rw.Header().Get("Location") != "/-/invite#secret%20token" {
		t.Fatalf("LegacyInvitePage = %d %q", rw.Code, rw.Header().Get("Location"))
	}

	// Disabled auth is rendered as a reason rather than pretending sign-in works.
	restoreAuth := swap(&f.web.Auth, nil)
	rw = httptest.NewRecorder()
	f.web.LoginPage(rw, httptest.NewRequest("GET", "/-/login", nil))
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "not configured") {
		restoreAuth()
		t.Fatalf("disabled LoginPage = %d", rw.Code)
	}
	rw = httptest.NewRecorder()
	f.web.InvitePage(rw, httptest.NewRequest("GET", "/-/invite", nil))
	if rw.Code != http.StatusOK {
		restoreAuth()
		t.Fatalf("disabled InvitePage = %d", rw.Code)
	}
	restoreAuth()

	// Logout without a session is harmless and redirects.
	rw = httptest.NewRecorder()
	f.web.Logout(rw, httptest.NewRequest("POST", "/logout", nil))
	if rw.Code != http.StatusSeeOther || rw.Header().Get("Location") != "/" {
		t.Fatalf("anonymous Logout = %d %q", rw.Code, rw.Header().Get("Location"))
	}
	// A signed-in logout must carry the CSRF field.
	form := url.Values{"csrf": {"wrong"}}.Encode()
	r = httptest.NewRequest("POST", "/logout", strings.NewReader(form))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r = r.WithContext(context.WithValue(r.Context(), principalKey{}, &principal{account: f.acct, session: f.session}))
	rw = httptest.NewRecorder()
	f.web.Logout(rw, r)
	if rw.Code != http.StatusForbidden {
		t.Fatalf("bad CSRF Logout = %d", rw.Code)
	}
	// A malformed/oversized form is answered directly.
	big := "csrf=" + strings.Repeat("x", maxTinyForm+10)
	r = httptest.NewRequest("POST", "/logout", strings.NewReader(big))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r = r.WithContext(context.WithValue(r.Context(), principalKey{}, &principal{account: f.acct, session: f.session}))
	rw = httptest.NewRecorder()
	f.web.Logout(rw, r)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("oversized Logout = %d", rw.Code)
	}
	// Valid logout revokes the session and clears the cookie; dev login also
	// writes the opt-out cookie.
	f.web.devAccount = f.acct
	form = url.Values{"csrf": {f.session.CSRF}}.Encode()
	r = httptest.NewRequest("POST", "/logout", strings.NewReader(form))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: devSessionCookieName, Value: f.session.Token})
	r = r.WithContext(context.WithValue(r.Context(), principalKey{}, &principal{account: f.acct, session: f.session}))
	rw = httptest.NewRecorder()
	f.web.Logout(rw, r)
	if rw.Code != http.StatusSeeOther || responseCookie(rw, devOffCookieName) == nil {
		t.Fatalf("valid Logout = %d off=%v", rw.Code, responseCookie(rw, devOffCookieName))
	}
	if _, err := f.sessions.Lookup(f.session.Token); err == nil {
		t.Fatal("Logout did not revoke the session")
	}
}

func TestRegisterHandlers(t *testing.T) {
	f := authWebFixture(t)
	f.web.limits.register = newRateLimiter(100, time.Hour)
	// Page disabled and misconfigured role.
	rw := httptest.NewRecorder()
	f.web.RegisterPage(rw, httptest.NewRequest("GET", "/-/register", nil))
	if rw.Code != http.StatusNotFound {
		t.Fatalf("disabled RegisterPage = %d", rw.Code)
	}
	f.web.Cfg.OpenRegistration = true
	f.web.Cfg.OpenRegistrationRole = "runner"
	rw = httptest.NewRecorder()
	f.web.RegisterPage(rw, httptest.NewRequest("GET", "/-/register", nil))
	if rw.Code != http.StatusInternalServerError {
		t.Fatalf("runner RegisterPage = %d", rw.Code)
	}
	f.web.Cfg.OpenRegistrationRole = "contribute"
	rw = httptest.NewRecorder()
	f.web.RegisterPage(rw, httptest.NewRequest("GET", "/-/register", nil))
	if rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "contrib/") {
		t.Fatalf("contribute RegisterPage = %d", rw.Code)
	}
	f.web.Cfg.OpenRegistrationRole = "read"
	rw = httptest.NewRecorder()
	f.web.RegisterPage(rw, httptest.NewRequest("GET", "/-/register", nil))
	if rw.Code != http.StatusOK {
		t.Fatalf("read RegisterPage = %d", rw.Code)
	}
	f.web.Cfg.OpenRegistrationRole = "none"
	if _, err := f.web.registrationRole(); err != nil {
		t.Fatalf("registrationRole none = %v", err)
	}

	// Begin validation paths.
	restoreAuth := swap(&f.web.Auth, nil)
	restoreCfg := swap(&f.web.Cfg, &config.Config{DataDir: f.root, PublicURL: "https://forge.example.com", OpenRegistration: true})
	rw = authServeJSON(t, f, "", "/-/auth/register/begin", `{"username":"carol"}`, false, f.web.RegisterBegin, nil)
	if rw.Code != http.StatusServiceUnavailable {
		restoreAuth()
		restoreCfg()
		t.Fatalf("disabled-auth RegisterBegin = %d", rw.Code)
	}
	restoreAuth()
	restoreCfg()
	f.web.Cfg.OpenRegistration = false
	rw = authServeJSON(t, f, "", "/-/auth/register/begin", `{"username":"carol"}`, false, f.web.RegisterBegin, nil)
	if rw.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled RegisterBegin = %d", rw.Code)
	}
	f.web.Cfg.OpenRegistration = true
	f.web.Cfg.OpenRegistrationRole = "runner"
	rw = authServeJSON(t, f, "", "/-/auth/register/begin", `{"username":"carol"}`, false, f.web.RegisterBegin, nil)
	if rw.Code != http.StatusServiceUnavailable {
		t.Fatalf("runner role RegisterBegin = %d", rw.Code)
	}
	f.web.Cfg.OpenRegistrationRole = "none"
	rw = authServeJSON(t, f, "", "/-/auth/register/begin", `{bad`, false, f.web.RegisterBegin, nil)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON RegisterBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "", "/-/auth/register/begin", `{"username":"bad name"}`, false, f.web.RegisterBegin, nil)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad name RegisterBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "", "/-/auth/register/begin", `{"username":"alice"}`, false, f.web.RegisterBegin, nil)
	if rw.Code != http.StatusConflict {
		t.Fatalf("existing RegisterBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "", "/-/auth/register/begin", `{"username":"carol"}`, false, f.web.RegisterBegin, nil)
	if rw.Code != http.StatusOK {
		t.Fatalf("new RegisterBegin = %d %s", rw.Code, rw.Body)
	}
	cookie := responseCookie(rw, ceremonyCookieName)
	if cookie == nil {
		t.Fatal("RegisterBegin did not set a ceremony cookie")
	}

	// Finish validation paths and invalid WebAuthn body.
	rw = httptest.NewRecorder()
	f.web.RegisterFinish(rw, httptest.NewRequest("POST", "/-/auth/register/finish", strings.NewReader(`{}`)))
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("missing cookie RegisterFinish = %d", rw.Code)
	}
	rw = httptest.NewRecorder()
	f.web.RegisterFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/register/finish", `{}`, cookie.Value))
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("invalid reply RegisterFinish = %d %s", rw.Code, rw.Body)
	}
	// Wrong ceremony kind.
	var wg strings.Builder
	otherCookie := storeCeremonyCookie(t, f, ceremony{Kind: "login", Name: "carol"}, &wg)
	rw = httptest.NewRecorder()
	f.web.RegisterFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/register/finish", `{}`, otherCookie))
	if rw.Code != http.StatusBadRequest || !strings.Contains(rw.Body.String(), "wrong ceremony") {
		t.Fatalf("wrong kind RegisterFinish = %d %s", rw.Code, rw.Body)
	}
	f.web.Cfg.OpenRegistration = false
	rw = httptest.NewRecorder()
	f.web.RegisterFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/register/finish", `{}`, ""))
	if rw.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled RegisterFinish = %d", rw.Code)
	}
	// A role error after registration starts is a 500.
	f.web.Cfg.OpenRegistration = true
	f.web.Cfg.OpenRegistrationRole = "runner"
	roleCookie := storeCeremonyCookie(t, f, ceremony{Kind: "register", Name: "carol"}, &wg)
	rw = httptest.NewRecorder()
	f.web.RegisterFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/register/finish", `{}`, roleCookie))
	if rw.Code != http.StatusInternalServerError {
		t.Fatalf("role error RegisterFinish = %d", rw.Code)
	}
}

func storeCeremonyCookie(t *testing.T, f *webFixture, c ceremony, out *strings.Builder) string {
	t.Helper()
	rw := httptest.NewRecorder()
	if err := f.web.beginCeremony(rw, c, map[string]any{"ok": true}); err != nil {
		t.Fatal(err)
	}
	cookie := responseCookie(rw, ceremonyCookieName)
	if cookie == nil {
		t.Fatal("beginCeremony did not set a cookie")
	}
	return cookie.Value
}

func TestInviteAndLoginHandlers(t *testing.T) {
	f := authWebFixture(t)
	inv, err := f.ident.Invite("alice", "alice", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// Disabled paths.
	restoreAuth := swap(&f.web.Auth, nil)
	for name, call := range map[string]func(http.ResponseWriter, *http.Request){
		"login begin":   f.web.LoginBegin,
		"login finish":  f.web.LoginFinish,
		"invite begin":  f.web.InviteBegin,
		"invite finish": f.web.InviteFinish,
		"add begin":     f.web.AddPasskeyBegin,
		"add finish":    f.web.AddPasskeyFinish,
		"device begin":  f.web.DeviceLinkBegin,
		"device finish": f.web.DeviceLinkFinish,
	} {
		r := authJSONRequest(t, f, "alice", "/-/auth", `{}`, true, nil)
		rw := httptest.NewRecorder()
		// AddPasskey/DeviceLink need auth checks first; with valid csrf and principal
		// they reach the disabled check.
		call(rw, r)
		if rw.Code != http.StatusServiceUnavailable {
			t.Errorf("disabled %s = %d", name, rw.Code)
		}
	}
	restoreAuth()

	// InviteBegin validation and success.
	rw := authServeJSON(t, f, "", "/-/auth/invite/begin", `{bad`, false, f.web.InviteBegin, nil)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON InviteBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "", "/-/auth/invite/begin", `{"token":"`+inv.Token+`","label":"`+strings.Repeat("x", 300)+`"}`, false, f.web.InviteBegin, nil)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad label InviteBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "", "/-/auth/invite/begin", `{"token":"bad"}`, false, f.web.InviteBegin, nil)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad token InviteBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "", "/-/auth/invite/begin", `{"token":"`+inv.Token+`","label":"phone"}`, false, f.web.InviteBegin, nil)
	if rw.Code != http.StatusOK {
		t.Fatalf("valid InviteBegin = %d %s", rw.Code, rw.Body)
	}
	inviteCookie := responseCookie(rw, ceremonyCookieName)
	if inviteCookie == nil {
		t.Fatal("InviteBegin did not set a ceremony cookie")
	}
	// InviteFinish validation paths.
	rw = httptest.NewRecorder()
	f.web.InviteFinish(rw, httptest.NewRequest("POST", "/-/auth/invite/finish", strings.NewReader(`{}`)))
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("missing InviteFinish cookie = %d", rw.Code)
	}
	rw = httptest.NewRecorder()
	f.web.InviteFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/invite/finish", `{}`, inviteCookie.Value))
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("invalid InviteFinish = %d %s", rw.Code, rw.Body)
	}
	// A ceremony whose token no longer resolves, and a kind mismatch.
	var scratch strings.Builder
	badTokenCookie := storeCeremonyCookie(t, f, ceremony{Kind: "invite", Name: "alice", InviteToken: "bad"}, &scratch)
	rw = httptest.NewRecorder()
	f.web.InviteFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/invite/finish", `{}`, badTokenCookie))
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad token InviteFinish = %d", rw.Code)
	}
	wrongKindCookie := storeCeremonyCookie(t, f, ceremony{Kind: "login"}, &scratch)
	rw = httptest.NewRecorder()
	f.web.InviteFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/invite/finish", `{}`, wrongKindCookie))
	if rw.Code != http.StatusBadRequest || !strings.Contains(rw.Body.String(), "wrong ceremony") {
		t.Fatalf("wrong kind InviteFinish = %d %s", rw.Code, rw.Body)
	}

	// LoginFinish validation paths.
	rw = authServeJSON(t, f, "alice", "/-/auth", `{bad`, true, f.web.LoginBegin, nil)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON LoginBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "", "/-/auth/login/begin", `{"username":"alice"}`, false, f.web.LoginBegin, nil)
	if rw.Code != http.StatusOK {
		t.Fatalf("no-credential LoginBegin = %d", rw.Code)
	}
	loginCookie := responseCookie(rw, ceremonyCookieName)
	if loginCookie == nil {
		t.Fatal("LoginBegin did not set a ceremony cookie")
	}
	rw = httptest.NewRecorder()
	f.web.LoginFinish(rw, httptest.NewRequest("POST", "/-/auth/login/finish", strings.NewReader(`{}`)))
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("missing LoginFinish cookie = %d", rw.Code)
	}
	rw = httptest.NewRecorder()
	f.web.LoginFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/login/finish", `{}`, loginCookie.Value))
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("invalid LoginFinish = %d %s", rw.Code, rw.Body)
	}
	wrongKindLogin := storeCeremonyCookie(t, f, ceremony{Kind: "register"}, &scratch)
	rw = httptest.NewRecorder()
	f.web.LoginFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/login/finish", `{}`, wrongKindLogin))
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("wrong kind LoginFinish = %d", rw.Code)
	}
	missingName := storeCeremonyCookie(t, f, ceremony{Kind: "login", Name: "nobody"}, &scratch)
	rw = httptest.NewRecorder()
	f.web.LoginFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/login/finish", `{}`, missingName))
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("missing account LoginFinish = %d", rw.Code)
	}
	discoverable := storeCeremonyCookie(t, f, ceremony{Kind: "login"}, &scratch)
	rw = httptest.NewRecorder()
	f.web.LoginFinish(rw, ceremonyRequest(t, f, "POST", "/-/auth/login/finish", `{}`, discoverable))
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("invalid discoverable LoginFinish = %d", rw.Code)
	}
}

func TestPasskeyAndDeviceLinkHandlers(t *testing.T) {
	f := authWebFixture(t)
	// AddPasskeyBegin requires an API user and CSRF.
	r := httptest.NewRequest("POST", "/-/account/passkeys/begin", strings.NewReader(`{"label":"laptop"}`))
	rw := httptest.NewRecorder()
	f.web.AddPasskeyBegin(rw, r)
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous AddPasskeyBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "alice", "/-/account/passkeys/begin", `{"label":"laptop"}`, false, f.web.AddPasskeyBegin, nil)
	if rw.Code != http.StatusForbidden {
		t.Fatalf("no CSRF AddPasskeyBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "alice", "/-/account/passkeys/begin", `{bad`, true, f.web.AddPasskeyBegin, nil)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad JSON AddPasskeyBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "alice", "/-/account/passkeys/begin", `{"label":"`+strings.Repeat("x", 300)+`"}`, true, f.web.AddPasskeyBegin, nil)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("bad label AddPasskeyBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "alice", "/-/account/passkeys/begin", `{"label":"laptop"}`, true, f.web.AddPasskeyBegin, nil)
	if rw.Code != http.StatusOK {
		t.Fatalf("valid AddPasskeyBegin = %d %s", rw.Code, rw.Body)
	}
	passkeyCookie := responseCookie(rw, ceremonyCookieName)
	if passkeyCookie == nil {
		t.Fatal("AddPasskeyBegin did not set a ceremony cookie")
	}
	// AddPasskeyFinish checks auth/CSRF/cookie/ceremony/response.
	r = httptest.NewRequest("POST", "/-/account/passkeys/finish", strings.NewReader(`{}`))
	rw = httptest.NewRecorder()
	f.web.AddPasskeyFinish(rw, r)
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous AddPasskeyFinish = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "alice", "/-/account/passkeys/finish", `{}`, false, f.web.AddPasskeyFinish, nil)
	if rw.Code != http.StatusForbidden {
		t.Fatalf("no CSRF AddPasskeyFinish = %d", rw.Code)
	}
	rw = httptest.NewRecorder()
	r = authJSONRequest(t, f, "alice", "/-/account/passkeys/finish", `{}`, true, nil)
	f.web.AddPasskeyFinish(rw, r)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("missing cookie AddPasskeyFinish = %d", rw.Code)
	}
	r = authJSONRequest(t, f, "alice", "/-/account/passkeys/finish", `{}`, true, nil)
	r.AddCookie(&http.Cookie{Name: ceremonyCookieName, Value: passkeyCookie.Value})
	rw = httptest.NewRecorder()
	f.web.AddPasskeyFinish(rw, r)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("invalid response AddPasskeyFinish = %d %s", rw.Code, rw.Body)
	}
	var scratch strings.Builder
	wrongPasskey := storeCeremonyCookie(t, f, ceremony{Kind: "login", Name: "alice"}, &scratch)
	r = authJSONRequest(t, f, "alice", "/-/account/passkeys/finish", `{}`, true, nil)
	r.AddCookie(&http.Cookie{Name: ceremonyCookieName, Value: wrongPasskey})
	rw = httptest.NewRecorder()
	f.web.AddPasskeyFinish(rw, r)
	if rw.Code != http.StatusBadRequest || !strings.Contains(rw.Body.String(), "wrong ceremony") {
		t.Fatalf("wrong ceremony AddPasskeyFinish = %d %s", rw.Code, rw.Body)
	}

	// DeviceLinkBegin requires auth, CSRF, and a passkey; alice has no passkey yet.
	r = httptest.NewRequest("POST", "/-/account/device-link/begin", nil)
	rw = httptest.NewRecorder()
	f.web.DeviceLinkBegin(rw, r)
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous DeviceLinkBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "alice", "/-/account/device-link/begin", `{}`, false, f.web.DeviceLinkBegin, nil)
	if rw.Code != http.StatusForbidden {
		t.Fatalf("no CSRF DeviceLinkBegin = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "alice", "/-/account/device-link/begin", `{}`, true, f.web.DeviceLinkBegin, nil)
	if rw.Code != http.StatusConflict {
		t.Fatalf("no-passkey DeviceLinkBegin = %d", rw.Code)
	}
	// With a passkey on file, BeginLogin reaches the verification ceremony.
	cred := identity.Credential{ID: []byte("credential-id"), PublicKey: []byte{1, 2, 3}, Label: "laptop"}
	if err := f.ident.AddCredential("alice", cred, "alice"); err != nil {
		t.Fatal(err)
	}
	rw = authServeJSON(t, f, "alice", "/-/account/device-link/begin", `{}`, true, f.web.DeviceLinkBegin, nil)
	if rw.Code != http.StatusOK && rw.Code != http.StatusBadRequest {
		t.Fatalf("DeviceLinkBegin with passkey = %d %s", rw.Code, rw.Body)
	}

	// DeviceLinkFinish checks auth, CSRF, cookie, ceremony and verification.
	r = httptest.NewRequest("POST", "/-/account/device-link/finish", strings.NewReader(`{}`))
	rw = httptest.NewRecorder()
	f.web.DeviceLinkFinish(rw, r)
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous DeviceLinkFinish = %d", rw.Code)
	}
	rw = authServeJSON(t, f, "alice", "/-/account/device-link/finish", `{}`, false, f.web.DeviceLinkFinish, nil)
	if rw.Code != http.StatusForbidden {
		t.Fatalf("no CSRF DeviceLinkFinish = %d", rw.Code)
	}
	r = authJSONRequest(t, f, "alice", "/-/account/device-link/finish", `{}`, true, nil)
	rw = httptest.NewRecorder()
	f.web.DeviceLinkFinish(rw, r)
	if rw.Code != http.StatusBadRequest {
		t.Fatalf("missing cookie DeviceLinkFinish = %d", rw.Code)
	}
	wrongDevice := storeCeremonyCookie(t, f, ceremony{Kind: "login", Name: "alice"}, &scratch)
	r = authJSONRequest(t, f, "alice", "/-/account/device-link/finish", `{}`, true, nil)
	r.AddCookie(&http.Cookie{Name: ceremonyCookieName, Value: wrongDevice})
	rw = httptest.NewRecorder()
	f.web.DeviceLinkFinish(rw, r)
	if rw.Code != http.StatusBadRequest || !strings.Contains(rw.Body.String(), "wrong ceremony") {
		t.Fatalf("wrong ceremony DeviceLinkFinish = %d %s", rw.Code, rw.Body)
	}
	deviceCookie := storeCeremonyCookie(t, f, ceremony{Kind: "device-link", Name: "alice"}, &scratch)
	r = authJSONRequest(t, f, "alice", "/-/account/device-link/finish", `{}`, true, nil)
	r.AddCookie(&http.Cookie{Name: ceremonyCookieName, Value: deviceCookie})
	rw = httptest.NewRecorder()
	f.web.DeviceLinkFinish(rw, r)
	if rw.Code != http.StatusUnauthorized {
		t.Fatalf("invalid DeviceLinkFinish = %d %s", rw.Code, rw.Body)
	}
}

func TestDevLoginHandler(t *testing.T) {
	f := authWebFixture(t)
	// Not configured is a 404.
	r := httptest.NewRequest("GET", "http://127.0.0.1:8080/dev/login", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	rw := httptest.NewRecorder()
	f.web.DevLogin(rw, r)
	if rw.Code != http.StatusNotFound {
		t.Fatalf("unconfigured DevLogin = %d", rw.Code)
	}
	f.web.Cfg.HTTPAddr = "127.0.0.1:8080"
	f.web.devAccount = f.acct
	// Non-loopback request is refused.
	r = httptest.NewRequest("GET", "http://forge.example.com/dev/login", nil)
	r.Host = "forge.example.com"
	r.RemoteAddr = "203.0.113.1:5000"
	rw = httptest.NewRecorder()
	f.web.DevLogin(rw, r)
	if rw.Code != http.StatusNotFound {
		t.Fatalf("non-loopback DevLogin = %d", rw.Code)
	}
	// Without sessions it reports a server error.
	restoreSessions := swap(&f.web.Sessions, nil)
	r = httptest.NewRequest("GET", "http://127.0.0.1:8080/dev/login", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	rw = httptest.NewRecorder()
	f.web.DevLogin(rw, r)
	if rw.Code != http.StatusInternalServerError {
		restoreSessions()
		t.Fatalf("no-session DevLogin = %d", rw.Code)
	}
	restoreSessions()
	// Loopback login creates a dev session cookie and redirects.
	rw = httptest.NewRecorder()
	f.web.DevLogin(rw, r)
	if rw.Code != http.StatusSeeOther || responseCookie(rw, devSessionCookieName) == nil {
		t.Fatalf("DevLogin = %d cookie=%v", rw.Code, responseCookie(rw, devSessionCookieName))
	}
	if _, err := f.ident.Find("alice"); err != nil {
		t.Fatal(err)
	}
}

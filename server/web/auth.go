package web

// Browser authentication: passkey ceremonies, sessions and CSRF.
//
// The browser is a second credential for an account that already exists; it is
// not a second account. A passkey assertion resolves to the same account name an
// SSH key does, and every write still goes through that name.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/session"
	"rodent.software/vole/internal/compress"
)

const (
	sessionCookieName  = "__Host-vole_session"
	ceremonyCookieName = "__Host-vole_ceremony"
	ceremonyTTL        = 5 * time.Minute

	// Development login uses its own cookie because __Host- requires Secure,
	// and a loopback HTTP preview cannot set a Secure cookie. The name is
	// deliberately not a __Host- name: the browser must be willing to store it.
	devSessionCookieName = "vole_dev_session"
	devOffCookieName     = "vole_dev_login_off"
)

type Auth struct {
	WA       *webauthn.WebAuthn
	RPID     string
	Origin   string
	Disabled string
}

func (a *Auth) Enabled() bool { return a != nil && a.WA != nil }

// newAuth enables passkeys only when the operator has told Vole the canonical
// HTTPS origin. WebAuthn is bound to that origin; guessing it from Host would
// make a misconfigured proxy an authentication bypass.
func newAuth(cfg *config.Config) (*Auth, error) {
	if strings.TrimSpace(cfg.PublicURL) == "" {
		return &Auth{Disabled: "set public_url to an https URL to enable browser sign-in"}, nil
	}
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return &Auth{Disabled: "browser sign-in needs public_url to be an https URL"}, nil
	}
	rpID := strings.ToLower(u.Hostname())
	if rpID == "" {
		return &Auth{Disabled: "public_url has no hostname"}, nil
	}
	origin := u.Scheme + "://" + u.Host
	wa, err := webauthn.New(&webauthn.Config{
		RPID:                  rpID,
		RPDisplayName:         "Vole",
		RPOrigins:             []string{origin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			UserVerification: protocol.VerificationRequired,
			ResidentKey:      protocol.ResidentKeyRequirementRequired,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("webauthn: %w", err)
	}
	return &Auth{WA: wa, RPID: rpID, Origin: origin}, nil
}

type principalKey struct{}

type principal struct {
	account *identity.Account
	session *session.Session
}

func (w *Web) principal(r *http.Request) *principal {
	p, _ := r.Context().Value(principalKey{}).(*principal)
	return p
}

// statusWriter records whether the response has started. A recover can still
// answer with the styled 500 page only while the header is unsent; once bytes
// are on the wire the connection is the only thing left to close.
type statusWriter struct {
	http.ResponseWriter
	wroteHeader bool
	status      int
}

func (s *statusWriter) WriteHeader(code int) {
	if !s.wroteHeader {
		s.status = code
	}
	s.wroteHeader = true
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if !s.wroteHeader {
		s.wroteHeader = true
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Flush keeps streaming handlers (git's side-band progress) working through
// the wrapper.
func (s *statusWriter) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Middleware resolves the session cookie once per request and sets the browser
// security headers every response carries. An invalid or expired cookie is
// cleared rather than left to be retried on every page.
func (w *Web) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.securityHeaders(rw, r)
		r = withMemo(r)
		if w.Sessions != nil {
			sess, cookieName := w.sessionFromCookie(r)
			if sess != nil {
				if acct, err := w.Ident.Find(sess.Name); err == nil && acct.Active() {
					r = w.withPrincipal(r, acct, sess)
				} else {
					w.clearCookieFor(rw, cookieName, cookieName != devSessionCookieName)
				}
			} else if cookieName != "" {
				w.clearCookieFor(rw, cookieName, cookieName != devSessionCookieName)
			}
			// Development login: only when configured, only from loopback, and
			// only after an explicit logout has not opted out for this browser.
			if w.principal(r) == nil && w.devLoginRequest(r) {
				if sess := w.ensureDevSession(); sess != nil {
					if acct, err := w.Ident.Find(sess.Name); err == nil && acct.Active() {
						w.setDevSessionCookie(rw, sess)
						r = w.withPrincipal(r, acct, sess)
					}
				}
			}
		}
		sw := &statusWriter{ResponseWriter: rw}
		// gzip is per request: the status recorder under it is what records the
		// status and the page-view metric, and the compressor only shapes bytes.
		gw := compress.New(sw, r)
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if w.Logger != nil {
				w.Logger("panic %s %s: %v", r.Method, loggablePath(r.URL.Path), v)
			}
			if sw.wroteHeader {
				// The reply is already partial; let net/http close the connection
				// rather than append a page to an archive or a git stream.
				panic(v)
			}
			w.serverError(sw, r, "")
		}()
		next.ServeHTTP(gw, r)
		gw.Close()
		w.recordPageView(r, sw)
	})
}

// recordPageView counts a successfully rendered HTML page. Static files, Git
// traffic, redirects, HTMX fragments and the admin surface itself are excluded, so
// the metric follows reading rather than polling or asset loads. It is
// best-effort: analytics must never turn a page into an error.
func (w *Web) recordPageView(r *http.Request, sw *statusWriter) {
	if w.PageViews == nil || r.Method != http.MethodGet || sw.status != http.StatusOK {
		return
	}
	if r.Header.Get("HX-Request") == "true" || adminPath(r.URL.Path) {
		return
	}
	if !strings.HasPrefix(sw.Header().Get("Content-Type"), "text/html") {
		return
	}
	// A module discovery probe is answered with HTML but is not a page.
	if r.URL.Query().Get("go-get") != "" {
		return
	}
	account := ""
	if pr := w.principal(r); pr != nil {
		account = pr.account.Name
	}
	if err := w.PageViews.Record(account, time.Now().UTC()); err != nil && w.Logger != nil {
		w.Logger("page view: %v", err)
	}
}

// adminPath reports whether a path belongs to the instance-admin surface. Those
// pages are read by the same few people watching the instance, so counting them
// would measure administration rather than readership.
func adminPath(path string) bool {
	return path == "/-/admin" || path == "/-/status" || path == "/-/users" || strings.HasPrefix(path, "/-/users/")
}

// sessionFromCookie returns the first valid session cookie and the name it came
// from. The dev cookie is only considered when dev login is enabled, so a stray
// cookie on a normal instance is never a credential.
func (w *Web) sessionFromCookie(r *http.Request) (*session.Session, string) {
	names := []string{sessionCookieName}
	if w.devLoginRequest(r) {
		names = append(names, devSessionCookieName)
	}
	for _, name := range names {
		c, err := r.Cookie(name)
		if err != nil || c.Value == "" {
			continue
		}
		sess, err := w.Sessions.Lookup(c.Value)
		if err == nil {
			return sess, name
		}
		return nil, name
	}
	return nil, ""
}

func (w *Web) withPrincipal(r *http.Request, acct *identity.Account, sess *session.Session) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), principalKey{}, &principal{account: acct, session: sess}))
}

// enableDevLogin resolves the configured account once. It refuses to start when
// the listener is not loopback: a typo must not turn a shared instance into one
// that signs everybody in as the same person. Config.Validate makes the same
// checks; this one keeps the Web honest when it is built directly.
func (w *Web) enableDevLogin(cfg *config.Config) error {
	name := strings.TrimSpace(cfg.DevLogin)
	if name == "" {
		return nil
	}
	if !loopbackListen(cfg.HTTPAddr) {
		return fmt.Errorf("dev_login requires http_addr on a loopback address, got %q", cfg.HTTPAddr)
	}
	if strings.TrimSpace(cfg.HTTPSAddr) != "" {
		return fmt.Errorf("dev_login cannot be combined with https_addr")
	}
	if public, err := config.ParsePublicURL(cfg.PublicURL); err == nil && public != nil && !loopbackHost(public.Hostname()) {
		return fmt.Errorf("dev_login cannot be combined with a public_url that is not loopback (%q)", cfg.PublicURL)
	}
	acct, err := w.Ident.Find(name)
	if err != nil {
		return fmt.Errorf("dev_login %q: %w", name, err)
	}
	if !acct.Active() {
		return fmt.Errorf("dev_login %q: account is not active", name)
	}
	w.devAccount = acct
	return nil
}

func (w *Web) devLoginRequest(r *http.Request) bool {
	if w.devAccount == nil || !w.loopbackBrowser(r) {
		return false
	}
	if c, err := r.Cookie(devOffCookieName); err == nil && c.Value != "" {
		return false
	}
	return true
}

func (w *Web) ensureDevSession() *session.Session {
	w.devMu.Lock()
	defer w.devMu.Unlock()
	if w.devSess != nil {
		if sess, err := w.Sessions.Lookup(w.devSess.Token); err == nil {
			return sess
		}
	}
	sess, err := w.Sessions.Create(w.devAccount.Name, nil, "dev-login")
	if err != nil {
		w.Logger("dev login: create session: %v", err)
		return nil
	}
	w.devSess = sess
	return sess
}

func loopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	return err == nil && loopbackHost(host)
}

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loopbackBrowser checks both ends. A loopback listener behind a reverse proxy
// sees loopback as RemoteAddr, so the Host check is what stops a public request
// from inheriting a development session.
//
// The Host header alone is not enough: a proxy is free to rewrite it to
// 127.0.0.1, which is exactly the request that must not sign anybody in. So the
// host has to equal the configured listener address, and a request carrying a
// forwarding header is refused outright — a proxy that does not set one is
// unusual, and this check errs toward no session.
func (w *Web) loopbackBrowser(r *http.Request) bool {
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !loopbackHost(remote) {
		return false
	}
	if w.Cfg == nil {
		return false // no configured address to compare against
	}
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP", "X-Real-Ip"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	wantHost, wantPort, err := net.SplitHostPort(strings.TrimSpace(w.Cfg.HTTPAddr))
	if err != nil || wantHost == "" {
		return false
	}
	host, port := splitHostPort(r.Host)
	if port != wantPort {
		return false
	}
	// A development browser may type localhost where the config says 127.0.0.1.
	// A proxy rewriting Host to a loopback name still has to guess the exact port,
	// and it would also have to strip every forwarding header it normally adds.
	return strings.EqualFold(host, wantHost) || (loopbackHost(host) && loopbackHost(wantHost))
}

func splitHostPort(addr string) (host, port string) {
	if h, p, err := net.SplitHostPort(addr); err == nil {
		return h, p
	}
	return addr, ""
}

func (w *Web) securityHeaders(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	rw.Header().Set("X-Frame-Options", "DENY")
	rw.Header().Set("Referrer-Policy", "same-origin")
	// There is no inline style in any template and none is generated, so the
	// stylesheet is the only style source. object-src is closed because nothing here
	// embeds a plugin, and a page that never loads one cannot be made to. The
	// syntax highlighter runs in a worker of its own, hence worker-src. A GLTF or
	// 3MF texture is decoded from a blob the model viewer creates, so image and
	// connection fetches allow blob: as well as this origin and data URIs.
	rw.Header().Set("Content-Security-Policy",
		"default-src 'self'; script-src 'self'; worker-src 'self'; style-src 'self'; img-src 'self' data: blob:; connect-src 'self' blob:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'")
	// Nothing on this page needs a device, a payment API or an interest cohort, and
	// the site runs beside its own pages on a pages subdomain: COOP/CORP keep a
	// document from being opened or read as somebody else's resource.
	rw.Header().Set("Permissions-Policy",
		"accelerometer=(), camera=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), payment=(), usb=(), interest-cohort=()")
	rw.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	rw.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	// HSTS belongs to the transport, not to passkeys: an instance behind a TLS
	// proxy with no browser sign-in is just as much an HTTPS instance, and a
	// browser that learns that here cannot be downgraded later.
	if w.servesHTTPS(r) {
		rw.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
}

// servesHTTPS reports whether browsers reach this instance over TLS: either this
// request arrived over it, or the canonical URL says a proxy terminates it. The
// configured https_addr is deliberately not enough on its own, because the same
// process may be answering ACME challenges on plain HTTP.
func (w *Web) servesHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if w.Cfg == nil {
		return false
	}
	if u, err := config.ParsePublicURL(w.Cfg.PublicURL); err == nil && u != nil {
		return u.Scheme == "https"
	}
	return false
}

// noStore marks a page that must not be kept anywhere: an enrollment link, a
// sign-in form, an account page. The referrer is kept same-origin, because the
// page's URL may itself be a secret a click would carry to somebody else.
//
// It must not be no-referrer: Firefox sends Origin: null for a form post from a
// no-referrer page, and sameOriginRequest refuses an opaque origin. same-origin
// still sends nothing to another site, which is all the URL secrecy needs.
func (w *Web) noStore(rw http.ResponseWriter) {
	rw.Header().Set("Cache-Control", "no-store")
	rw.Header().Set("Pragma", "no-cache")
	rw.Header().Set("Referrer-Policy", "same-origin")
}

func (w *Web) enabled() bool { return w.Auth != nil && w.Auth.Enabled() }

// registrationEnabled is a policy switch on top of passkey availability: an
// instance can have browser sign-in without accepting new accounts.
func (w *Web) registrationEnabled() bool {
	return w.enabled() && w.Cfg != nil && w.Cfg.OpenRegistration
}

func (w *Web) accountName(r *http.Request) string {
	if p := w.principal(r); p != nil {
		return p.account.Name
	}
	return ""
}

func (w *Web) canDiscuss(r *http.Request, acl *access.ACL) bool {
	return canDiscuss(acl, w.accountName(r))
}

func (w *Web) page(r *http.Request, title string) Page {
	p := Page{Title: title, Section: pageSection(r.URL.Path), memo: memoOf(r), InstanceName: w.instanceName()}
	if pr := w.principal(r); pr != nil {
		p.LoggedIn = true
		p.User = pr.account.Name
		p.AccountName = pr.account.Name
		p.CSRF = pr.session.CSRF
	}
	if w.devAccount != nil {
		p.DevLogin = w.devAccount.Name
	}
	if p.LoggedIn && w.Ident != nil {
		p.InstanceAdmin = w.Ident.IsAdmin(p.AccountName)
	}
	if w.InstanceRepo != nil {
		if snap := w.InstanceRepo.Current(); snap != nil {
			v := snap.Commit
			if len(v) > 12 {
				v = v[:12]
			}
			if len(snap.CSS) > 0 {
				p.InstanceCSS = "/-/static/custom/profile/custom.css?v=" + v
			}
			if len(snap.Favicon) > 0 {
				p.InstanceFavicon = "/-/static/custom/profile/favicon.svg?v=" + v
			}
			for _, t := range snap.Themes {
				p.InstanceThemes = append(p.InstanceThemes, instanceThemeView{
					ID:   t.ID,
					Name: t.Name,
					URL:  "/-/static/custom/themes/" + t.ID + ".css?v=" + v,
				})
			}
		}
	}
	if w.Repos != nil {
		// A path outside /-/ names a repository in its first segment. A profile
		// (/-/u/{name}) and the admin account page (/-/users/{name}) share the
		// `{name}` wildcard but are the forge's own pages, not repositories.
		if name := r.PathValue("name"); name != "" && !strings.HasPrefix(r.URL.Path, "/-/") {
			p.RepoName = name
			if m, err := w.repo(p.memo, name); err == nil {
				p.CloneURL = w.cloneURL(r, name)
				p.SSHURL = w.sshURL(name)
				if p.LoggedIn || (w.Cfg != nil && strings.TrimSpace(w.Cfg.PagesDomain) != "") {
					if acl, err := m.ACL(); err == nil {
						if p.LoggedIn {
							// Instance admins get the Settings tab for its access section,
							// even when the repository has no role for them.
							p.CanAdmin = p.InstanceAdmin || acl.Can(p.AccountName, access.Admin)
							// A maintainer sees the tab for the repository's secrets,
							// which are the credentials the jobs they approve will use.
							p.CanMaintain = acl.CanTriage(p.AccountName)
						}
						if w.siteDeployed(m, acl) {
							p.Site = w.siteURL(r, name)
						}
					}
				}
			}
		}
	}
	return p
}

func (w *Web) setSessionCookie(rw http.ResponseWriter, sess *session.Session) {
	http.SetCookie(rw, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sess.Token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		Expires:  sess.Expires,
		MaxAge:   int(time.Until(sess.Expires).Seconds()),
	})
}

func (w *Web) setDevSessionCookie(rw http.ResponseWriter, sess *session.Session) {
	http.SetCookie(rw, &http.Cookie{
		Name:     devSessionCookieName,
		Value:    sess.Token,
		Path:     "/",
		HttpOnly: true,
		// Secure is false on purpose: dev login exists for a loopback HTTP
		// preview. It is never set unless dev_login is configured.
		SameSite: http.SameSiteLaxMode,
		Expires:  sess.Expires,
		MaxAge:   int(time.Until(sess.Expires).Seconds()),
	})
}

func (w *Web) clearCookie(rw http.ResponseWriter, name string) {
	w.clearCookieFor(rw, name, true)
}

func (w *Web) clearCookieFor(rw http.ResponseWriter, name string, secure bool) {
	http.SetCookie(rw, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// checkCSRF is the JSON endpoints' check: the token must arrive in the
// X-Vole-CSRF header. It never parses the body, so a handler that has not bounded
// the request cannot be made to parse one here.
func (w *Web) checkCSRF(r *http.Request) bool {
	if !w.sameOriginRequest(r) {
		return false
	}
	return w.csrfToken(r, r.Header.Get("X-Vole-CSRF"))
}

// csrfOK is the form endpoints' check: the header, or the csrf field of a body
// that readForm has already bounded and parsed.
func (w *Web) csrfOK(r *http.Request) bool {
	return w.csrfProblem(r) == ""
}

// csrfProblem names why a form post was refused, so the person reading the error
// can tell a misconfigured origin from a page left open through another sign-in.
// Both answers are safe to say: neither reveals a token, and an attacker already
// knows where its own request came from. The token is the secret.
func (w *Web) csrfProblem(r *http.Request) string {
	if !w.sameOriginRequest(r) {
		return "this request came from another origin; open the instance at its configured address and try again"
	}
	got := r.Header.Get("X-Vole-CSRF")
	if got == "" {
		got = r.PostFormValue("csrf")
	}
	if !w.csrfToken(r, got) {
		// The token is derived from the session, so a page filled before a new
		// sign-in carries one this session cannot verify. Reloading the page is
		// the only safe repair: the write did not happen.
		return "this page was opened in an earlier session; reload it and try again"
	}
	return ""
}

// sameOriginRequest is the second lock on the same door as the CSRF token: when the
// browser says where a request came from, that answer has to be this instance. A
// missing Origin and Referer is not evidence against a request — some clients and
// privacy settings send neither — so this can only refuse a request that named
// somewhere else.
func (w *Web) sameOriginRequest(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		origin = strings.TrimSpace(r.Header.Get("Referer"))
	}
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	have := u.Scheme + "://" + u.Host
	want := w.canonicalBase(r)
	if have == want {
		return true
	}
	// Behind a proxy the browser's origin is the public one while the request's own
	// origin is the internal one; public_url is then the only correct comparison,
	// which canonicalBase already used when it is set.
	return w.Cfg != nil && w.Cfg.BaseURL() != "" && strings.EqualFold(have, want)
}

func (w *Web) csrfToken(r *http.Request, got string) bool {
	pr := w.principal(r)
	if pr == nil || pr.session == nil || pr.session.CSRF == "" || got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(pr.session.CSRF)) == 1
}

func (w *Web) requireHTMLUser(rw http.ResponseWriter, r *http.Request) (*principal, bool) {
	pr := w.principal(r)
	if pr == nil {
		next := url.QueryEscape(r.URL.RequestURI())
		http.Redirect(rw, r, "/-/login?next="+next, http.StatusSeeOther)
		return nil, false
	}
	return pr, true
}

func (w *Web) requireAPIUser(rw http.ResponseWriter, r *http.Request) (*principal, bool) {
	pr := w.principal(r)
	if pr == nil {
		writeJSONError(rw, http.StatusUnauthorized, "sign in first")
		return nil, false
	}
	return pr, true
}

func writeJSON(rw http.ResponseWriter, status int, v any) {
	rw.Header().Set("Content-Type", "application/json; charset=utf-8")
	rw.WriteHeader(status)
	_ = json.NewEncoder(rw).Encode(v)
}

func writeJSONError(rw http.ResponseWriter, status int, msg string) {
	writeJSON(rw, status, map[string]string{"error": msg})
}

// ---------- ceremony state ----------

type ceremony struct {
	Kind        string // login | invite | passkey | register
	Data        webauthn.SessionData
	Name        string
	InviteToken string
	Label       string
	Expires     time.Time
}

// maxCeremonies bounds the in-flight ceremony map. Without a bound the map is
// memory an anonymous client can grow: each begin is a few hundred bytes, and a
// client that never finishes one never releases it. Five minutes of TTL and a cap
// mean the store is a fixed-size window, and a begin past the cap is refused
// rather than accepted into an unbounded table.
const maxCeremonies = 4096

type ceremonyStore struct {
	mu sync.Mutex
	m  map[string]ceremony
}

func newCeremonyStore() *ceremonyStore { return &ceremonyStore{m: map[string]ceremony{}} }

func (s *ceremonyStore) put(c ceremony) (string, error) {
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		return "", err
	}
	key := base64.RawURLEncoding.EncodeToString(id)
	c.Expires = time.Now().UTC().Add(ceremonyTTL)
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	// Sweep on every put: expired ceremonies are dropped the moment they are no
	// longer usable, so a slow client cannot keep the table full.
	for k, v := range s.m {
		if now.After(v.Expires) {
			delete(s.m, k)
		}
	}
	if len(s.m) >= maxCeremonies {
		return "", fmt.Errorf("too many sign-in attempts in progress; try again in a few minutes")
	}
	s.m[key] = c
	return key, nil
}

func (s *ceremonyStore) take(key string) (ceremony, bool) {
	if key == "" {
		return ceremony{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.m[key]
	if !ok {
		return ceremony{}, false
	}
	delete(s.m, key)
	if time.Now().UTC().After(c.Expires) {
		return ceremony{}, false
	}
	return c, true
}

func (w *Web) beginCeremony(rw http.ResponseWriter, c ceremony, v any) error {
	id, err := w.Ceremonies.put(c)
	if err != nil {
		return err
	}
	http.SetCookie(rw, &http.Cookie{
		Name:     ceremonyCookieName,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ceremonyTTL.Seconds()),
	})
	writeJSON(rw, http.StatusOK, v)
	return nil
}

func (w *Web) takeCeremony(rw http.ResponseWriter, r *http.Request) (ceremony, bool) {
	c, err := r.Cookie(ceremonyCookieName)
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "the ceremony expired; try again")
		return ceremony{}, false
	}
	w.clearCookie(rw, ceremonyCookieName)
	state, ok := w.Ceremonies.take(c.Value)
	if !ok {
		writeJSONError(rw, http.StatusBadRequest, "the ceremony expired; try again")
		return ceremony{}, false
	}
	return state, true
}

// ---------- WebAuthn user adapter ----------

type waUser struct {
	account *identity.Account
	creds   []webauthn.Credential
}

func (u *waUser) WebAuthnID() []byte                         { return []byte(u.account.Name) }
func (u *waUser) WebAuthnName() string                       { return u.account.Name }
func (u *waUser) WebAuthnDisplayName() string                { return u.account.Name }
func (u *waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func (w *Web) waUser(a *identity.Account) (*waUser, error) {
	creds, err := w.Ident.Credentials(a.Name)
	if err != nil {
		return nil, err
	}
	out := make([]webauthn.Credential, 0, len(creds))
	for _, c := range creds {
		out = append(out, toWebAuthn(c))
	}
	return &waUser{account: a, creds: out}, nil
}

func toWebAuthn(c identity.Credential) webauthn.Credential {
	transports := make([]protocol.AuthenticatorTransport, 0, len(c.Transport))
	for _, t := range c.Transport {
		transports = append(transports, protocol.AuthenticatorTransport(t))
	}
	return webauthn.Credential{
		ID:              c.ID,
		PublicKey:       c.PublicKey,
		AttestationType: c.AttestationType,
		Transport:       transports,
		Flags: webauthn.CredentialFlags{
			UserPresent:    c.Flags.UserPresent,
			UserVerified:   c.Flags.UserVerified,
			BackupEligible: c.Flags.BackupEligible,
			BackupState:    c.Flags.BackupState,
		},
		Authenticator: webauthn.Authenticator{
			AAGUID:       c.Authenticator.AAGUID,
			SignCount:    c.Authenticator.SignCount,
			CloneWarning: c.Authenticator.CloneWarning,
			Attachment:   protocol.AuthenticatorAttachment(c.Authenticator.Attachment),
		},
	}
}

func fromWebAuthn(c *webauthn.Credential, label string) identity.Credential {
	transports := make([]string, 0, len(c.Transport))
	for _, t := range c.Transport {
		transports = append(transports, string(t))
	}
	return identity.Credential{
		ID:              c.ID,
		PublicKey:       c.PublicKey,
		AttestationType: c.AttestationType,
		Transport:       transports,
		Flags: identity.CredentialFlags{
			UserPresent:    c.Flags.UserPresent,
			UserVerified:   c.Flags.UserVerified,
			BackupEligible: c.Flags.BackupEligible,
			BackupState:    c.Flags.BackupState,
		},
		Authenticator: identity.Authenticator{
			AAGUID:       c.Authenticator.AAGUID,
			SignCount:    c.Authenticator.SignCount,
			CloneWarning: c.Authenticator.CloneWarning,
			Attachment:   string(c.Authenticator.Attachment),
		},
		Label: strings.TrimSpace(label),
	}
}

// decodeJSONBody bounds every auth request before it reaches a parser.
func decodeJSONBody(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid request body")
	}
	return nil
}

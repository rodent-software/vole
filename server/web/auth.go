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

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/config"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/session"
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
			ResidentKey:      protocol.ResidentKeyRequirementPreferred,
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
		w.securityHeaders(rw)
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
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if w.Logger != nil {
				w.Logger("panic %s %s: %v", r.Method, r.URL.Path, v)
			}
			if sw.wroteHeader {
				// The reply is already partial; let net/http close the connection
				// rather than append a page to an archive or a git stream.
				panic(v)
			}
			w.serverError(sw, r, "")
		}()
		next.ServeHTTP(sw, r)
		w.recordPageView(r, sw)
	})
}

// recordPageView counts a successfully rendered HTML page. Static files, Git
// traffic, redirects, HTMX fragments and the status page itself are excluded, so
// the metric follows reading rather than polling or asset loads. It is
// best-effort: analytics must never turn a page into an error.
func (w *Web) recordPageView(r *http.Request, sw *statusWriter) {
	if w.PageViews == nil || r.Method != http.MethodGet || sw.status != http.StatusOK {
		return
	}
	if r.Header.Get("HX-Request") == "true" || r.URL.Path == "/status" {
		return
	}
	if !strings.HasPrefix(sw.Header().Get("Content-Type"), "text/html") {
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
// that signs everybody in as the same person.
func (w *Web) enableDevLogin(cfg *config.Config) error {
	name := strings.TrimSpace(cfg.DevLogin)
	if name == "" {
		return nil
	}
	if !loopbackListen(cfg.HTTPAddr) {
		return fmt.Errorf("dev_login requires http_addr on a loopback address, got %q", cfg.HTTPAddr)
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
	if w.devAccount == nil || !isLoopbackRequest(r) {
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

// isLoopbackRequest checks both ends. A loopback listener behind a reverse proxy
// sees loopback as RemoteAddr, so the Host check is what stops a public request
// from inheriting a development session.
func isLoopbackRequest(r *http.Request) bool {
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !loopbackHost(remote) {
		return false
	}
	if r.Host == "" {
		return true
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return loopbackHost(host)
}

func (w *Web) securityHeaders(rw http.ResponseWriter) {
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	rw.Header().Set("X-Frame-Options", "DENY")
	rw.Header().Set("Referrer-Policy", "same-origin")
	rw.Header().Set("Content-Security-Policy",
		"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	if w.Auth != nil && w.Auth.Enabled() {
		rw.Header().Set("Strict-Transport-Security", "max-age=31536000")
	}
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
	name := w.accountName(r)
	return name != "" && acl.CanDiscuss(name)
}

func (w *Web) canApprove(r *http.Request, acl *access.ACL, author string) bool {
	name := w.accountName(r)
	return name != "" && name != author && acl.CanApprove(name)
}

func (w *Web) page(r *http.Request, title string) Page {
	p := Page{Title: title, Section: pageSection(r.URL.Path)}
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
	if p.LoggedIn && w.Repos != nil {
		if name := r.PathValue("name"); name != "" {
			if m, err := w.Repos.Open(name); err == nil {
				if acl, err := m.ACL(); err == nil {
					// Instance admins get the Settings tab for its access section,
					// even when the repository has no role for them.
					p.CanAdmin = p.InstanceAdmin || acl.Can(p.AccountName, access.Admin)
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

func (w *Web) checkCSRF(r *http.Request) bool {
	pr := w.principal(r)
	if pr == nil || pr.session == nil || pr.session.CSRF == "" {
		return false
	}
	got := r.Header.Get("X-Vole-CSRF")
	if got == "" {
		_ = r.ParseForm()
		got = r.PostFormValue("csrf")
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(pr.session.CSRF)) == 1
}

func (w *Web) requireHTMLUser(rw http.ResponseWriter, r *http.Request) (*principal, bool) {
	pr := w.principal(r)
	if pr == nil {
		next := url.QueryEscape(r.URL.RequestURI())
		http.Redirect(rw, r, "/login?next="+next, http.StatusSeeOther)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.m {
		if time.Now().UTC().After(v.Expires) {
			delete(s.m, k)
		}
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

const authJS = `(function(){
  const csrf = (document.querySelector('meta[name="csrf"]') || {}).content || '';
  function b64(s){s=s.replace(/-/g,'+').replace(/_/g,'/');while(s.length%4)s+='=';const bin=atob(s);const out=new Uint8Array(bin.length);for(let i=0;i<bin.length;i++)out[i]=bin.charCodeAt(i);return out}
  function enc(buf){const b=new Uint8Array(buf);let s='';for(let i=0;i<b.length;i++)s+=String.fromCharCode(b[i]);return btoa(s).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'')}
  function prepCreate(o){o.publicKey.challenge=b64(o.publicKey.challenge);o.publicKey.user.id=b64(o.publicKey.user.id);(o.publicKey.excludeCredentials||[]).forEach(c=>c.id=b64(c.id));return o.publicKey}
  function prepGet(o){o.publicKey.challenge=b64(o.publicKey.challenge);(o.publicKey.allowCredentials||[]).forEach(c=>c.id=b64(c.id));return o.publicKey}
  function resp(c){const r=c.response;const out={id:c.id,rawId:enc(c.rawId),type:c.type,clientExtensionResults:c.getClientExtensionResults()};if(r.attestationObject){out.response={clientDataJSON:enc(r.clientDataJSON),attestationObject:enc(r.attestationObject)};if(r.getTransports)out.response.transports=r.getTransports()}else{out.response={clientDataJSON:enc(r.clientDataJSON),authenticatorData:enc(r.authenticatorData),signature:enc(r.signature)};if(r.userHandle)out.response.userHandle=enc(r.userHandle)}if(c.authenticatorAttachment)out.authenticatorAttachment=c.authenticatorAttachment;return out}
  async function post(url,body,withCSRF){const h={'Content-Type':'application/json'};if(withCSRF)h['X-Vole-CSRF']=csrf;const r=await fetch(url,{method:'POST',headers:h,body:JSON.stringify(body),credentials:'same-origin'});let d={};try{d=await r.json()}catch(e){}if(!r.ok)throw new Error(d.error||r.statusText);return d}
  function fail(form,err){const e=form.querySelector('[data-auth-error]')||document.querySelector('[data-auth-error]');if(e)e.textContent=err.message||String(err);else alert(err.message||String(err))}
  document.querySelectorAll('form[data-auth]').forEach(function(form){
    form.addEventListener('submit',async function(ev){
      ev.preventDefault();const btn=form.querySelector('button[type=submit]');if(btn)btn.disabled=true;
      try{
        if(form.dataset.auth==='login'){
          const b=await post('/auth/login/begin',{username:form.username.value.trim()});
          const c=await navigator.credentials.get({publicKey:prepGet(b)});
          await post('/auth/login/finish',resp(c));
          location.href=form.dataset.next||'/';
        }else if(form.dataset.auth==='invite'){
          const b=await post('/auth/invite/begin',{token:form.dataset.token});
          const c=await navigator.credentials.create({publicKey:prepCreate(b)});
          await post('/auth/invite/finish',resp(c));
          location.href='/';
        }else if(form.dataset.auth==='register'){
          const b=await post('/auth/register/begin',{username:form.username.value.trim()});
          const c=await navigator.credentials.create({publicKey:prepCreate(b)});
          await post('/auth/register/finish',resp(c));
          location.href='/';
        }else if(form.dataset.auth==='passkey'){
          const b=await post('/account/passkeys/begin',{label:form.label.value.trim()},true);
          const c=await navigator.credentials.create({publicKey:prepCreate(b)});
          await post('/account/passkeys/finish',resp(c),true);
          location.reload();
        }
      }catch(err){fail(form,err);if(btn)btn.disabled=false}
    })
  })
})();`

// AuthJS is the only script the CSP allows: same-origin, no eval, no CDN.
func (w *Web) AuthJS(rw http.ResponseWriter, r *http.Request) {
	rw.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	rw.Header().Set("Cache-Control", "no-cache")
	_, _ = rw.Write([]byte(authJS))
}

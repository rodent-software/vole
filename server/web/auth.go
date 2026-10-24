package web

// Browser authentication: passkey ceremonies, sessions and CSRF.
//
// The browser is a second credential for an account that already exists; it is
// not a second account. A passkey assertion resolves to the same account id an
// SSH key does, and every write still goes through that id.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
		return &Auth{Disabled: "set public_url to an https URL to enable browser login"}, nil
	}
	u, err := url.Parse(cfg.PublicURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return &Auth{Disabled: "browser login needs public_url to be an https URL"}, nil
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

// Middleware resolves the session cookie once per request and sets the browser
// security headers every response carries. An invalid or expired cookie is
// cleared rather than left to be retried on every page.
func (w *Web) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.securityHeaders(rw)
		if w.Sessions != nil {
			if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
				sess, serr := w.Sessions.Lookup(c.Value)
				if serr == nil {
					if acct, aerr := w.Ident.Find(sess.AccountID); aerr == nil && acct.Active() {
						r = r.WithContext(context.WithValue(r.Context(), principalKey{}, &principal{account: acct, session: sess}))
					} else {
						w.clearCookie(rw, sessionCookieName)
					}
				} else {
					w.clearCookie(rw, sessionCookieName)
				}
			}
		}
		next.ServeHTTP(rw, r)
	})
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
// instance can have browser login without accepting new accounts.
func (w *Web) registrationEnabled() bool {
	return w.enabled() && w.Cfg != nil && w.Cfg.OpenRegistration
}

func (w *Web) accountID(r *http.Request) string {
	if p := w.principal(r); p != nil {
		return p.account.ID
	}
	return ""
}

func (w *Web) canDiscuss(r *http.Request, acl *access.ACL) bool {
	id := w.accountID(r)
	return id != "" && acl.CanDiscuss(id)
}

func (w *Web) canApprove(r *http.Request, acl *access.ACL, authorID string) bool {
	id := w.accountID(r)
	return id != "" && id != authorID && acl.CanApprove(id)
}

func (w *Web) page(r *http.Request, title string) Page {
	p := Page{Title: title}
	if pr := w.principal(r); pr != nil {
		p.LoggedIn = true
		p.User = pr.account.Label()
		p.AccountID = pr.account.ID
		p.CSRF = pr.session.CSRF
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

func (w *Web) clearCookie(rw http.ResponseWriter, name string) {
	http.SetCookie(rw, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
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
		writeJSONError(rw, http.StatusUnauthorized, "log in first")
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
	AccountID   string
	InviteToken string
	Name        string
	Display     string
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

func (u *waUser) WebAuthnID() []byte                         { return []byte(u.account.ID) }
func (u *waUser) WebAuthnName() string                       { return u.account.Name }
func (u *waUser) WebAuthnDisplayName() string                { return u.account.Name }
func (u *waUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

func (w *Web) waUser(a *identity.Account) (*waUser, error) {
	creds, err := w.Ident.Credentials(a.ID)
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
          const b=await post('/auth/register/begin',{username:form.username.value.trim(),display:form.display?form.display.value.trim():''});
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

package web

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/session"
	"rodent.software/vole/internal/qrcode"
)

// LoginPage renders the passkey form. When public_url is not HTTPS the page
// explains the missing configuration instead of pretending login works.
func (w *Web) LoginPage(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	next := safeNext(r.URL.Query().Get("next"))
	w.render(rw, "login", struct {
		Page
		Next         string
		Enabled      bool
		Registration bool
		Reason       string
	}{
		Page:         w.page(r, "Sign in"),
		Next:         next,
		Enabled:      w.enabled(),
		Registration: w.registrationEnabled(),
		Reason:       authReason(w.Auth),
	}, 0)
}

// InvitePage is the enrollment page. The token is in the URL fragment, which the
// browser never sends anywhere: it is read by the page's script and posted to
// InviteBegin, so the link itself does not put a one-time credential into this
// instance's logs, a proxy's access log, or the Referer of anything the page
// loads. The page therefore renders the same thing whether or not the token is
// valid; the answer comes from InviteBegin, which is where the ceremony starts.
func (w *Web) InvitePage(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	w.render(rw, "invite", struct {
		Page
		Enabled bool
		Reason  string
	}{
		Page:    w.page(r, "Enrollment link"),
		Enabled: w.enabled(),
		Reason:  authReason(w.Auth),
	}, 0)
}

// LegacyInvitePage moves a link in the old /invite/<token> shape into the fragment
// and sends the browser to the page. The token in the request path is the reason
// the shape changed; this keeps links that were already sent working, and the
// instance's own logs redact the path either way.
func (w *Web) LegacyInvitePage(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	token := r.PathValue("token")
	http.Redirect(rw, r, "/-/invite#"+url.PathEscape(token), http.StatusSeeOther)
}

func authReason(a *Auth) string {
	if a == nil {
		return "browser sign-in is not configured"
	}
	return a.Disabled
}

func safeNext(next string) string {
	if next == "" || strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(u.Path, "/") {
		return "/"
	}
	return next
}

func (w *Web) LoginBegin(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	if !w.enabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, authReason(w.Auth))
		return
	}
	if !w.limit(rw, r, w.limits.beginAddress, "login:"+w.clientAddress(r)) {
		return
	}
	var body struct {
		Username string `json:"username"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(rw, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(body.Username)
	if name == "" {
		// Conditional UI and a browser without a username field start here. The
		// account is resolved from the credential when the ceremony finishes.
		w.beginDiscoverableLogin(rw)
		return
	}
	// A name that could not be an account is answered with the same decoy as an
	// unknown account, but it must not reach the per-account limiter or the
	// ceremony store at whatever length the client chose.
	if err := identity.ValidateName(name); err != nil {
		if !w.limit(rw, r, w.limits.beginAccount, "login:invalid") {
			return
		}
		w.beginDecoyLogin(rw, "unknown")
		return
	}
	if !w.limit(rw, r, w.limits.beginAccount, "login:"+name) {
		return
	}
	acct, err := w.Ident.Find(name)
	if err != nil || !acct.Active() {
		w.beginDecoyLogin(rw, name)
		return
	}
	user, err := w.waUser(acct)
	if err != nil || len(user.creds) == 0 {
		w.beginDecoyLogin(rw, name)
		return
	}
	w.beginLoginCeremony(rw, user, acct.Name)
}

// beginDecoyLogin answers a sign-in for an account that does not exist, is
// retired, or has no passkey with the same shape a real one gets: an ordinary
// assertion request naming one credential that will not be found. WebAuthn itself
// cannot tell "no such account" from "no matching credential", and neither may
// this endpoint, or it becomes a way to ask whether somebody has an account here.
func (w *Web) beginDecoyLogin(rw http.ResponseWriter, name string) {
	decoy := make([]byte, 32)
	if _, err := rand.Read(decoy); err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot begin sign-in")
		return
	}
	user := &waUser{
		account: &identity.Account{Name: name, Status: "active"},
		creds:   []webauthn.Credential{{ID: decoy}},
	}
	w.beginLoginCeremony(rw, user, name)
}

func (w *Web) beginLoginCeremony(rw http.ResponseWriter, user *waUser, name string) {
	assertion, data, err := w.Auth.WA.BeginLogin(user)
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "cannot begin sign-in")
		return
	}
	if err := w.beginCeremony(rw, ceremony{Kind: "login", Data: *data, Name: name}, assertion); err != nil {
		w.Logger("auth: cannot store a login ceremony: %v", err)
		writeJSONError(rw, http.StatusServiceUnavailable,
			"too many sign-in attempts in progress; try again in a few minutes")
	}
}

// beginDiscoverableLogin starts the usernameless flow: the assertion carries no
// allowCredentials, and the authenticator returns the user handle with the
// assertion. The account is only known when LoginFinish resolves the credential.
func (w *Web) beginDiscoverableLogin(rw http.ResponseWriter) {
	assertion, data, err := w.Auth.WA.BeginDiscoverableLogin()
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "cannot begin sign-in")
		return
	}
	if err := w.beginCeremony(rw, ceremony{Kind: "login", Data: *data}, assertion); err != nil {
		w.Logger("auth: cannot store a sign-in ceremony: %v", err)
		writeJSONError(rw, http.StatusServiceUnavailable,
			"too many sign-in attempts in progress; try again in a few minutes")
	}
}

func (w *Web) LoginFinish(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	if !w.enabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, authReason(w.Auth))
		return
	}
	if !w.limit(rw, r, w.limits.finish, "login:"+w.clientAddress(r)) {
		return
	}
	c, ok := w.takeCeremony(rw, r)
	if !ok {
		return
	}
	if c.Kind != "login" {
		writeJSONError(rw, http.StatusBadRequest, "wrong ceremony")
		return
	}
	var (
		acct *identity.Account
		cred *webauthn.Credential
		err  error
	)
	if c.Name == "" {
		cred, err = w.Auth.WA.FinishDiscoverableLogin(func(rawID, userHandle []byte) (webauthn.User, error) {
			_, a, err := w.Ident.FindCredential(rawID)
			if err != nil {
				return nil, err
			}
			// The credential id already names the account. The user handle comes
			// from the authenticator and must agree with it; a mismatch is not a
			// sign-in for either account.
			if string(userHandle) != a.Name {
				return nil, identity.ErrCredentialNotFound
			}
			acct = a
			return w.waUser(a)
		}, c.Data, r)
	} else {
		acct, err = w.Ident.Find(c.Name)
		if err != nil || !acct.Active() {
			writeJSONError(rw, http.StatusUnauthorized, "sign-in failed")
			return
		}
		user, uerr := w.waUser(acct)
		if uerr != nil {
			writeJSONError(rw, http.StatusUnauthorized, "sign-in failed")
			return
		}
		cred, err = w.Auth.WA.FinishLogin(user, c.Data, r)
	}
	if err != nil || acct == nil || cred == nil {
		writeJSONError(rw, http.StatusUnauthorized, "sign-in failed")
		return
	}
	// A passkey's signature counter only goes up. If it did not, two copies of the
	// key exist and one of them may not be the account holder's, so the sign-in is
	// refused rather than answered with a session either copy could have asked for.
	// The ceremony has already proved possession, which is why this is an audited
	// event rather than a silent 401.
	if cred.Authenticator.CloneWarning {
		w.audit("auth.clone-warning", acct.Name, acct.Name,
			"the passkey's signature counter did not advance; sign-in refused")
		writeJSONError(rw, http.StatusUnauthorized,
			"this passkey looks copied: its signature counter did not advance. Ask an instance admin to review it.")
		return
	}
	if err := w.Ident.UpdateCredential(cred.ID, cred.Authenticator.SignCount, time.Now().UTC()); err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot update the passkey")
		return
	}
	sess, err := w.Sessions.Create(acct.Name, cred.ID, r.UserAgent())
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot create a session")
		return
	}
	w.setSessionCookie(rw, sess)
	writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "redirect": "/"})
}

func (w *Web) InviteBegin(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	if !w.enabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, authReason(w.Auth))
		return
	}
	if !w.limit(rw, r, w.limits.beginAddress, "invite:"+w.clientAddress(r)) {
		return
	}
	var body struct {
		Token string `json:"token"`
		Label string `json:"label"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(rw, http.StatusBadRequest, err.Error())
		return
	}
	label := strings.TrimSpace(body.Label)
	if err := identity.ValidateCredentialLabel(label); err != nil {
		writeJSONError(rw, http.StatusBadRequest, err.Error())
		return
	}
	acct, err := w.Ident.InviteAccount(strings.TrimSpace(body.Token))
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "this enrollment link is no longer valid")
		return
	}
	user, err := w.waUser(acct)
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot read the account")
		return
	}
	creation, data, err := w.Auth.WA.BeginRegistration(user,
		webauthn.WithExclusions(webauthn.Credentials(user.WebAuthnCredentials()).CredentialDescriptors()),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired))
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "cannot begin enrollment: "+err.Error())
		return
	}
	if err := w.beginCeremony(rw, ceremony{
		Kind: "invite", Data: *data, Name: acct.Name,
		InviteToken: strings.TrimSpace(body.Token), Label: label,
	}, creation); err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot store the ceremony")
	}
}

func (w *Web) InviteFinish(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	if !w.enabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, authReason(w.Auth))
		return
	}
	if !w.limit(rw, r, w.limits.finish, "invite:"+w.clientAddress(r)) {
		return
	}
	c, ok := w.takeCeremony(rw, r)
	if !ok {
		return
	}
	if c.Kind != "invite" {
		writeJSONError(rw, http.StatusBadRequest, "wrong ceremony")
		return
	}
	acct, err := w.Ident.InviteAccount(c.InviteToken)
	if err != nil || acct.Name != c.Name {
		writeJSONError(rw, http.StatusBadRequest, "this enrollment link is no longer valid")
		return
	}
	user, err := w.waUser(acct)
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot read the account")
		return
	}
	cred, err := w.Auth.WA.FinishRegistration(user, c.Data, r)
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "enrollment failed: "+err.Error())
		return
	}
	label := strings.TrimSpace(c.Label)
	if label == "" {
		if len(user.creds) == 0 {
			label = "first passkey"
		} else {
			label = "passkey"
		}
	}
	acct, err = w.Ident.AcceptInvite(c.InviteToken, fromWebAuthn(cred, label), acct.Name)
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "this enrollment link is no longer valid")
		return
	}
	sess, err := w.Sessions.Create(acct.Name, cred.ID, r.UserAgent())
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot create a session")
		return
	}
	w.setSessionCookie(rw, sess)
	writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "redirect": "/"})
}

// RegisterPage is only reachable when the operator explicitly enabled open
// registration. There is no half-open state where a page loads but the POST is
// refused for a different reason.
func (w *Web) RegisterPage(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	if !w.registrationEnabled() {
		w.notFound(rw, r)
		return
	}
	role, err := w.registrationRole()
	if err != nil {
		w.serverError(rw, r, "open registration role: "+err.Error())
		return
	}
	w.render(rw, "register", struct {
		Page
		Reason              string
		Role                string
		Capability          string
		ShowBranchNamespace bool
	}{
		Page:                w.page(r, "Create an account"),
		Reason:              authReason(w.Auth),
		Role:                role.String(),
		Capability:          registrationRoleCopy(role),
		ShowBranchNamespace: role == access.Contribute,
	}, 0)
}

func (w *Web) registrationRole() (access.Role, error) {
	role, err := access.ParseRole(w.Cfg.OpenRegistrationRole)
	if err != nil {
		return access.None, fmt.Errorf("open_registration_role: %w", err)
	}
	if role.AtLeast(access.Runner) {
		return access.None, fmt.Errorf("open_registration_role cannot grant runner access")
	}
	return role, nil
}

// registrationRoleCopy tells a new account what its configured instance-wide
// role actually grants. The role applies to public repositories only, so the
// copy must not promise private access or shared-branch writes.
func registrationRoleCopy(role access.Role) string {
	switch role {
	case access.Contribute:
		return "You can discuss issues, push your own branches under contrib/<name>/, and open change requests in public repositories. Private repositories still need access from a maintainer."
	case access.Read:
		return "You can read code, issues, and change requests in public repositories. Ask a maintainer if you want to contribute code."
	default:
		return "Your account has no instance-wide role yet. You can read public repositories, and an instance or repository administrator can grant more access."
	}
}

func (w *Web) RegisterBegin(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	if !w.limit(rw, r, w.limits.register, "register:"+w.clientAddress(r)) {
		return
	}
	if !w.registrationEnabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, "open registration is disabled")
		return
	}
	if _, err := w.registrationRole(); err != nil {
		writeJSONError(rw, http.StatusServiceUnavailable, err.Error())
		return
	}
	var body struct {
		Username string `json:"username"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(rw, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(body.Username)
	if err := identity.ValidateName(name); err != nil {
		writeJSONError(rw, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := w.Ident.Find(name); err == nil {
		writeJSONError(rw, http.StatusConflict, "that account name is already taken")
		return
	}
	// The name is the user handle, fixed now and written only when the ceremony
	// succeeds. An abandoned registration therefore reserves no account.
	user := &waUser{account: &identity.Account{Name: name, Status: "active"}}
	creation, data, err := w.Auth.WA.BeginRegistration(user,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired))
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "cannot begin registration: "+err.Error())
		return
	}
	if err := w.beginCeremony(rw, ceremony{
		Kind: "register", Data: *data, Name: name,
	}, creation); err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot store the ceremony")
	}
}

func (w *Web) RegisterFinish(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	if !w.limit(rw, r, w.limits.register, "register:"+w.clientAddress(r)) {
		return
	}
	if !w.registrationEnabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, "open registration is disabled")
		return
	}
	c, ok := w.takeCeremony(rw, r)
	if !ok {
		return
	}
	if c.Kind != "register" {
		writeJSONError(rw, http.StatusBadRequest, "wrong ceremony")
		return
	}
	role, err := w.registrationRole()
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, err.Error())
		return
	}
	user := &waUser{account: &identity.Account{Name: c.Name, Status: "active"}}
	cred, err := w.Auth.WA.FinishRegistration(user, c.Data, r)
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "registration failed: "+err.Error())
		return
	}
	acct, err := w.Ident.CreatePasskeyWithRole(c.Name, role, fromWebAuthn(cred, "first passkey"), "self-registration")
	if err != nil {
		writeJSONError(rw, http.StatusConflict, "cannot create the account: "+err.Error())
		return
	}
	sess, err := w.Sessions.Create(acct.Name, cred.ID, r.UserAgent())
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot create a session")
		return
	}
	w.audit("web.register", acct.Name, acct.Name, "registered")
	w.setSessionCookie(rw, sess)
	writeJSON(rw, http.StatusOK, map[string]any{"ok": true, "redirect": "/-/welcome"})
}

func (w *Web) Logout(rw http.ResponseWriter, r *http.Request) {
	// Signing out carries only a CSRF field, so the body is bounded before
	// anything parses it. A client with no session has nothing to sign out of and
	// gets the same answer as a successful one.
	if pr := w.principal(r); pr != nil {
		r.Body = http.MaxBytesReader(rw, r.Body, maxTinyForm)
		if err := r.ParseForm(); err != nil {
			http.Error(rw, "cannot read the form", http.StatusBadRequest)
			return
		}
		if problem := w.csrfProblem(r); problem != "" {
			http.Error(rw, problem, http.StatusForbidden)
			return
		}
	}
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" && w.Sessions != nil {
		_ = w.Sessions.Revoke(c.Value)
	}
	if c, err := r.Cookie(devSessionCookieName); err == nil && c.Value != "" && w.Sessions != nil {
		_ = w.Sessions.Revoke(c.Value)
	}
	w.clearCookie(rw, sessionCookieName)
	if w.devAccount != nil {
		// Signing out must stick even though loopback would otherwise sign us back
		// in. /dev/login clears this opt-out.
		w.clearCookieFor(rw, devSessionCookieName, false)
		http.SetCookie(rw, &http.Cookie{
			Name: devOffCookieName, Value: "1", Path: "/", HttpOnly: true,
			SameSite: http.SameSiteLaxMode, MaxAge: 3600,
		})
	}
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

// accountPageView is the whole Account page. A failed write re-renders this
// same view with the error and any value worth preserving, so the person keeps
// the page and the form instead of receiving a bare text error.
type accountCredentialRow struct {
	Kind             string
	Type             string
	Icon             string
	Detail           string
	ID               string
	IDName           string
	IDShort          string
	Label            string
	EmptyLabel       string
	LabelPlaceholder string
	CopyTitle        string
	RenameAction     string
	RemoveAction     string
	RemoveConfirm    string
	Created          time.Time
	LastUsed         time.Time
}

type accountPageView struct {
	Page
	Account        *identity.Account
	Keys           []identity.Key
	Credentials    []identity.Credential
	CredentialRows []accountCredentialRow
	Sessions       []session.Session
	CurrentSession string
	Enabled        bool
	Reason         string
	Error          string
	KeyInput       string
	KeyLabelInput  string
	OpenCredential string
	EditKind       string
	EditID         string
	EditLabel      string
	BioEditor      markdownEditorView
	Notice         string
	Tab            string
	Tabs           []accountTab
}

func accountCredentialRows(keys []identity.Key, creds []identity.Credential) []accountCredentialRow {
	rows := make([]accountCredentialRow, 0, len(keys)+len(creds))
	for _, key := range keys {
		confirm := "Remove this SSH key?"
		if len(keys) == 1 && len(creds) == 0 {
			confirm = "This is your last credential. If you remove it, an instance admin will need to issue an enrollment link. Remove this SSH key?"
		}
		rows = append(rows, accountCredentialRow{
			Kind:             "key",
			Type:             "SSH key",
			Icon:             "terminal",
			Detail:           key.Type,
			ID:               key.Fingerprint,
			IDName:           "fingerprint",
			IDShort:          shortenMiddle(key.Fingerprint, 15, 4),
			Label:            key.Comment,
			EmptyLabel:       "Add a label",
			LabelPlaceholder: "work laptop, build key",
			CopyTitle:        "Copy SSH key fingerprint",
			RenameAction:     "/-/account/keys/rename",
			RemoveAction:     "/-/account/keys/remove",
			RemoveConfirm:    confirm,
			Created:          key.Created,
			LastUsed:         key.LastUsed,
		})
	}
	for _, cred := range creds {
		id := identity.CredentialIDString(cred.ID)
		confirm := "Remove this passkey? Sessions that signed in with it end now."
		if len(creds) == 1 && len(keys) == 0 {
			confirm = "This is your last credential. If you remove it, an instance admin will need to issue an enrollment link. Remove this passkey?"
		}
		rows = append(rows, accountCredentialRow{
			Kind:             "passkey",
			Type:             "Passkey",
			Icon:             "lock",
			Detail:           "WebAuthn",
			ID:               id,
			IDName:           "credential",
			IDShort:          shortenMiddle(id, 10, 6),
			Label:            cred.Label,
			EmptyLabel:       "Add a label",
			LabelPlaceholder: "laptop, phone, security key",
			CopyTitle:        "Copy passkey credential ID",
			RenameAction:     "/-/account/passkeys/rename",
			RemoveAction:     "/-/account/passkeys/remove",
			RemoveConfirm:    confirm,
			Created:          cred.Created,
			LastUsed:         cred.LastUsed,
		})
	}
	return rows
}

func (w *Web) accountPageView(r *http.Request, pr *principal, tab string) (accountPageView, error) {
	keys, err := w.Ident.Keys(pr.account.Name)
	if err != nil {
		return accountPageView{}, err
	}
	creds, err := w.Ident.Credentials(pr.account.Name)
	if err != nil {
		return accountPageView{}, err
	}
	var sessions []session.Session
	if w.Sessions != nil {
		sessions, _ = w.Sessions.List(pr.account.Name)
	}
	if tab == "" {
		tab = parseAccountTab(r.URL.Query().Get("tab"))
	}
	currentSession := ""
	if pr.session != nil {
		currentSession = pr.session.ID
	}
	bioEditor := markdownEditor("", "bio-text", "bio", pr.account.Bio,
		"Tell people what you work on, or leave this blank.", "Profile bio", "Profile bio", "", false, false, false, false)
	bioEditor.PreviewURL = "/-/account/bio/preview"
	bioEditor.MaxLength = identity.MaxBio
	return accountPageView{
		Page:           w.page(r, "Account"),
		Account:        pr.account,
		Keys:           keys,
		Credentials:    creds,
		CredentialRows: accountCredentialRows(keys, creds),
		Sessions:       sessions,
		CurrentSession: currentSession,
		Enabled:        w.enabled(),
		Reason:         authReason(w.Auth),
		BioEditor:      bioEditor,
		Notice:         accountNotice(r.URL.Query().Get("saved")),
		Tab:            tab,
		Tabs:           accountTabs,
	}, nil
}

// renderAccountError answers a refused credential write with the Security tab,
// the error and the submitted value. status is the refusal's 4xx status.
func (w *Web) renderAccountError(rw http.ResponseWriter, r *http.Request, pr *principal, status int, msg, keyInput string) {
	view, err := w.accountPageView(r, pr, "security")
	if err != nil {
		w.serverError(rw, r, "cannot read credentials: "+err.Error())
		return
	}
	view.Error = msg
	view.KeyInput = keyInput
	if keyInput != "" {
		view.OpenCredential = "ssh-key"
		view.Page.InlineError = true
	}
	w.render(rw, "account", view, status)
}

func (w *Web) renderAccountKeyError(rw http.ResponseWriter, r *http.Request, pr *principal, status int, msg, keyInput, labelInput string) {
	view, err := w.accountPageView(r, pr, "security")
	if err != nil {
		w.serverError(rw, r, "cannot read credentials: "+err.Error())
		return
	}
	view.Error = msg
	view.KeyInput = keyInput
	view.KeyLabelInput = labelInput
	view.OpenCredential = "ssh-key"
	view.Page.InlineError = true
	w.render(rw, "account", view, status)
}

func (w *Web) renderAccountPasskeyError(rw http.ResponseWriter, r *http.Request, pr *principal, status int, msg, credential, label string) {
	view, err := w.accountPageView(r, pr, "security")
	if err != nil {
		w.serverError(rw, r, "cannot read credentials: "+err.Error())
		return
	}
	view.Error = msg
	view.EditKind = "passkey"
	view.EditID = credential
	view.EditLabel = label
	w.render(rw, "account", view, status)
}

func (w *Web) renderAccountKeyRenameError(rw http.ResponseWriter, r *http.Request, pr *principal, status int, msg, fingerprint, label string) {
	view, err := w.accountPageView(r, pr, "security")
	if err != nil {
		w.serverError(rw, r, "cannot read credentials: "+err.Error())
		return
	}
	view.Error = msg
	view.EditKind = "key"
	view.EditID = fingerprint
	view.EditLabel = label
	w.render(rw, "account", view, status)
}

func (w *Web) renderAccountBioError(rw http.ResponseWriter, r *http.Request, pr *principal, status int, msg, bio string) {
	view, err := w.accountPageView(r, pr, "profile")
	if err != nil {
		w.serverError(rw, r, "cannot read profile: "+err.Error())
		return
	}
	view.Error = msg
	view.BioEditor.Value = bio
	w.render(rw, "account", view, status)
}

func (w *Web) AccountPage(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	view, err := w.accountPageView(r, pr, "")
	if err != nil {
		w.serverError(rw, r, "cannot read passkeys: "+err.Error())
		return
	}
	w.render(rw, "account", view, 0)
}

// WelcomePage is the short first-run stop after self-registration. A browser
// passkey signs in to the website, while an SSH key authenticates Git over SSH
// and the vole CLI, so the page points at the key form before sending the new
// account on its way.
func (w *Web) WelcomePage(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	w.render(rw, "welcome", struct {
		Page
		HasKey bool
	}{
		Page:   w.page(r, "Welcome"),
		HasKey: len(pr.account.Keys) > 0,
	}, 0)
}

func (w *Web) AddPasskeyBegin(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	if !w.limit(rw, r, w.limits.finish, "passkey:"+w.clientAddress(r)) {
		return
	}
	pr, ok := w.requireAPIUser(rw, r)
	if !ok {
		return
	}
	if !w.checkCSRF(r) {
		writeJSONError(rw, http.StatusForbidden, "bad request")
		return
	}
	if !w.enabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, authReason(w.Auth))
		return
	}
	var body struct {
		Label string `json:"label"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		writeJSONError(rw, http.StatusBadRequest, err.Error())
		return
	}
	label := strings.TrimSpace(body.Label)
	if err := identity.ValidateCredentialLabel(label); err != nil {
		writeJSONError(rw, http.StatusBadRequest, err.Error())
		return
	}
	user, err := w.waUser(pr.account)
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot read the account")
		return
	}
	creation, data, err := w.Auth.WA.BeginRegistration(user,
		webauthn.WithExclusions(webauthn.Credentials(user.WebAuthnCredentials()).CredentialDescriptors()),
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired))
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "cannot begin registration: "+err.Error())
		return
	}
	if err := w.beginCeremony(rw, ceremony{
		Kind: "passkey", Data: *data, Name: pr.account.Name,
		Label: label,
	}, creation); err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot store the ceremony")
	}
}

func (w *Web) AddPasskeyFinish(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	if !w.limit(rw, r, w.limits.finish, "passkey:"+w.clientAddress(r)) {
		return
	}
	pr, ok := w.requireAPIUser(rw, r)
	if !ok {
		return
	}
	if !w.checkCSRF(r) {
		writeJSONError(rw, http.StatusForbidden, "bad request")
		return
	}
	if !w.enabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, authReason(w.Auth))
		return
	}
	c, ok := w.takeCeremony(rw, r)
	if !ok {
		return
	}
	if c.Kind != "passkey" || c.Name != pr.account.Name {
		writeJSONError(rw, http.StatusBadRequest, "wrong ceremony")
		return
	}
	user, err := w.waUser(pr.account)
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot read the account")
		return
	}
	cred, err := w.Auth.WA.FinishRegistration(user, c.Data, r)
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "registration failed: "+err.Error())
		return
	}
	label := c.Label
	if label == "" {
		label = "passkey"
	}
	if err := w.Ident.AddCredential(pr.account.Name, fromWebAuthn(cred, label), pr.account.Name); err != nil {
		writeJSONError(rw, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(rw, http.StatusOK, map[string]any{"ok": true})
}

// DeviceLinkBegin starts a step-up assertion for the signed-in account. The
// assertion must prove the account still has a passkey, and finishing it mints
// a short-lived enrollment link for adding a passkey on another device.
func (w *Web) DeviceLinkBegin(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	pr, ok := w.requireAPIUser(rw, r)
	if !ok {
		return
	}
	if !w.checkCSRF(r) {
		writeJSONError(rw, http.StatusForbidden, "bad request")
		return
	}
	if !w.enabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, authReason(w.Auth))
		return
	}
	if !w.limit(rw, r, w.limits.beginAddress, "device-link:"+w.clientAddress(r)) {
		return
	}
	if !w.limit(rw, r, w.limits.beginAccount, "device-link:"+pr.account.Name) {
		return
	}
	user, err := w.waUser(pr.account)
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot read the account")
		return
	}
	if len(user.creds) == 0 {
		writeJSONError(rw, http.StatusConflict, "this account has no passkey to verify with; add a passkey on this device or use your SSH key")
		return
	}
	assertion, data, err := w.Auth.WA.BeginLogin(user, webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, "cannot begin verification: "+err.Error())
		return
	}
	if err := w.beginCeremony(rw, ceremony{
		Kind: "device-link", Data: *data, Name: pr.account.Name,
	}, assertion); err != nil {
		w.Logger("auth: cannot store a device-link ceremony: %v", err)
		writeJSONError(rw, http.StatusServiceUnavailable,
			"too many enrollment attempts in progress; try again in a few minutes")
	}
}

// DeviceLinkFinish verifies the step-up assertion and creates a one-time link
// for adding a passkey on another device. It supersedes any earlier unused link
// for the same account, and the new credential is added when that link is
// redeemed rather than replacing the passkey used here.
func (w *Web) DeviceLinkFinish(rw http.ResponseWriter, r *http.Request) {
	w.noStore(rw)
	pr, ok := w.requireAPIUser(rw, r)
	if !ok {
		return
	}
	if !w.checkCSRF(r) {
		writeJSONError(rw, http.StatusForbidden, "bad request")
		return
	}
	if !w.enabled() {
		writeJSONError(rw, http.StatusServiceUnavailable, authReason(w.Auth))
		return
	}
	if !w.limit(rw, r, w.limits.finish, "device-link:"+w.clientAddress(r)) {
		return
	}
	c, ok := w.takeCeremony(rw, r)
	if !ok {
		return
	}
	if c.Kind != "device-link" || c.Name != pr.account.Name {
		writeJSONError(rw, http.StatusBadRequest, "wrong ceremony")
		return
	}
	acct, err := w.Ident.Find(pr.account.Name)
	if err != nil || !acct.Active() {
		writeJSONError(rw, http.StatusUnauthorized, "verification failed")
		return
	}
	user, err := w.waUser(acct)
	if err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot read the account")
		return
	}
	cred, err := w.Auth.WA.FinishLogin(user, c.Data, r)
	if err != nil || cred == nil {
		writeJSONError(rw, http.StatusUnauthorized, "passkey verification failed")
		return
	}
	if cred.Authenticator.CloneWarning {
		w.audit("auth.clone-warning", acct.Name, acct.Name,
			"the passkey's signature counter did not advance; device enrollment refused")
		writeJSONError(rw, http.StatusUnauthorized,
			"this passkey looks copied: its signature counter did not advance. Ask an instance admin to review it.")
		return
	}
	if err := w.Ident.UpdateCredential(cred.ID, cred.Authenticator.SignCount, time.Now().UTC()); err != nil {
		writeJSONError(rw, http.StatusInternalServerError, "cannot update the passkey")
		return
	}
	inv, err := w.Ident.Invite(acct.Name, acct.Name, identity.DeviceEnrollTTL)
	if err != nil {
		writeJSONError(rw, http.StatusBadRequest, err.Error())
		return
	}
	link := "/-/invite#" + inv.Token
	if base := w.Cfg.BaseURL(); base != "" {
		link = base + link
	}
	payload, err := deviceLinkPayload(link, inv.Expires)
	if err != nil {
		// The link is still the credential that matters; return it without a QR
		// rather than making a minted token unusable.
		w.Logger("auth: cannot render device-link QR code: %v", err)
		payload = map[string]any{
			"ok": true, "link": link,
			"expires": inv.Expires.UTC().Format(time.RFC3339),
		}
	}
	writeJSON(rw, http.StatusOK, payload)
}

// deviceLinkPayload is the response for a freshly minted device enrollment
// link. The QR code is encoded here from the same link, so the token never
// leaves the browser for a third-party renderer.
func deviceLinkPayload(link string, expires time.Time) (map[string]any, error) {
	qr, err := qrcode.PNGDataURL(link)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"ok": true, "link": link, "qr": qr,
		"expires": expires.UTC().Format(time.RFC3339),
	}, nil
}

// DevLogin signs a loopback browser in as the account named by dev_login. It is
// a development shortcut, not a second authentication path: the listener must be
// loopback, the account is resolved at startup, and a normal instance has no
// devAccount at all.
func (w *Web) DevLogin(rw http.ResponseWriter, r *http.Request) {
	if w.devAccount == nil || !w.loopbackBrowser(r) {
		w.notFound(rw, r)
		return
	}
	if w.Sessions == nil {
		w.serverError(rw, r, "sessions are unavailable")
		return
	}
	// Visiting /dev/login is the explicit way back after a logout opted out.
	w.clearCookieFor(rw, devOffCookieName, false)
	sess := w.ensureDevSession()
	if sess == nil {
		w.serverError(rw, r, "cannot create a development session")
		return
	}
	w.setDevSessionCookie(rw, sess)
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

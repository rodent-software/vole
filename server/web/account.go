package web

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"rodent.software/vole/forge/identity"
)

// accountTab is one destination in the Account page's tab row. The profile tab
// is the default and its URL carries no query, matching the other tabbed
// surfaces.
type accountTab struct {
	Key   string
	Label string
	Icon  string
}

var accountTabs = []accountTab{
	{Key: "profile", Label: "Profile", Icon: "user"},
	{Key: "security", Label: "Security", Icon: "lock"},
}

func parseAccountTab(raw string) string {
	switch raw {
	case "profile", "security":
		return raw
	}
	return "profile"
}

// accountNotice returns the flash message a saved query value names. Unknown
// values stay empty so a stale link does not claim an action succeeded.
func accountNotice(saved string) string {
	switch strings.TrimSpace(saved) {
	case "bio":
		return "Bio saved."
	case "key-added":
		return "SSH key added."
	case "key-renamed":
		return "SSH key renamed."
	case "key-removed":
		return "SSH key removed."
	case "passkey-renamed":
		return "Passkey renamed."
	case "passkey-removed":
		return "Passkey removed."
	case "session-revoked":
		return "Session signed out."
	case "sessions-revoked":
		return "Other sessions signed out."
	}
	return ""
}

// SaveAccountBio updates the bio shown on the signed-in account's public
// profile. The text is Markdown; it is stored raw in the roster and rendered
// through the same parser and sanitizer as issue bodies when a profile is read.
func (w *Web) SaveAccountBio(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxFormBody)
	if !ok {
		return
	}
	bio := r.PostFormValue("bio")
	if _, err := w.Ident.SetBio(pr.account.Name, bio, pr.account.Name); err != nil {
		w.renderAccountBioError(rw, r, pr, http.StatusBadRequest, err.Error(), bio)
		return
	}
	w.audit("web.account.bio", pr.account.Name, "", "updated")
	http.Redirect(rw, r, "/-/account?saved=bio#bio", http.StatusSeeOther)
}

// AddAccountKey lets a signed-in person attach an SSH public key without an
// instance admin. Open registration is only useful for Git contributions if the
// account can turn its browser session into a key that pushes.
func (w *Web) AddAccountKey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	key := strings.TrimSpace(r.PostFormValue("key"))
	label := strings.TrimSpace(r.PostFormValue("label"))
	if key == "" {
		w.renderAccountKeyError(rw, r, pr, http.StatusBadRequest, "paste an SSH public key", key, label)
		return
	}
	fp, err := w.Ident.AddKeyWithLabel(pr.account.Name, key, label, pr.account.Name)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "already registered") {
			// Do not turn a known public key into a lookup of somebody else's name.
			msg = "that SSH key is already registered"
		} else if strings.Contains(msg, "not an SSH public key") {
			// The parser's diagnostic names internal line positions; say what to do
			// instead of repeating it in the modal.
			msg = "that is not an SSH public key; paste the contents of a .pub file"
		}
		w.renderAccountKeyError(rw, r, pr, http.StatusBadRequest, msg, key, label)
		return
	}
	w.audit("web.key.add", pr.account.Name, "", fp)
	http.Redirect(rw, r, "/-/account?tab=security&saved=key-added", http.StatusSeeOther)
}

// RenameAccountKey relabels one of the signed-in account's own SSH keys. The
// key line and fingerprint stay unchanged; only the display label moves.
func (w *Web) RenameAccountKey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	fingerprint := strings.TrimSpace(r.PostFormValue("fingerprint"))
	label := strings.TrimSpace(r.PostFormValue("label"))
	if fingerprint == "" {
		w.renderAccountKeyRenameError(rw, r, pr, http.StatusBadRequest, "choose a key", fingerprint, label)
		return
	}
	if err := w.Ident.RenameKey(pr.account.Name, fingerprint, label, pr.account.Name); err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "has no key") {
			status = http.StatusNotFound
		}
		w.renderAccountKeyRenameError(rw, r, pr, status, err.Error(), fingerprint, label)
		return
	}
	w.audit("web.key.rename", pr.account.Name, "", fingerprint+" "+label)
	http.Redirect(rw, r, "/-/account?tab=security&saved=key-renamed", http.StatusSeeOther)
}

// RenameAccountPasskey relabels one of the signed-in account's own passkeys. A label
// is display text: the credential id is what signs in, so this is a small update and
// not a re-registration.
func (w *Web) RenameAccountPasskey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	credential := strings.TrimSpace(r.PostFormValue("credential"))
	id, err := identity.ParseCredentialID(credential)
	label := strings.TrimSpace(r.PostFormValue("label"))
	if err != nil {
		w.renderAccountPasskeyError(rw, r, pr, http.StatusBadRequest, "choose a passkey", credential, label)
		return
	}
	if err := w.Ident.RenameCredential(pr.account.Name, id, label, pr.account.Name); err != nil {
		if errors.Is(err, identity.ErrCredentialNotFound) {
			w.renderAccountPasskeyError(rw, r, pr, http.StatusNotFound, err.Error(), credential, label)
			return
		}
		w.renderAccountPasskeyError(rw, r, pr, http.StatusBadRequest, err.Error(), credential, label)
		return
	}
	w.audit("web.passkey.rename", pr.account.Name, "", identity.CredentialIDString(id)+" "+label)
	http.Redirect(rw, r, "/-/account?tab=security&saved=passkey-renamed", http.StatusSeeOther)
}

// RemoveAccountPasskey revokes one of the signed-in account's own passkeys, and with
// it the sessions that signed in with it.
//
// The last passkey is the last way into the browser, so it is refused when the account
// has no SSH key either: an account with neither can only be brought back by an
// instance admin, and losing the only way in should never be a click that succeeded.
// An SSH key is a way in — it pushes, clones, and can authorize a new enrollment
// link — so an account that has one loses only its current browser sign-in.
func (w *Web) RemoveAccountPasskey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	credential := strings.TrimSpace(r.PostFormValue("credential"))
	id, err := identity.ParseCredentialID(credential)
	if err != nil {
		w.renderAccountPasskeyError(rw, r, pr, http.StatusBadRequest, "choose a passkey", credential, "")
		return
	}
	creds, err := w.Ident.Credentials(pr.account.Name)
	if err != nil {
		w.serverError(rw, r, "cannot read passkeys: "+err.Error())
		return
	}
	last := len(creds) == 1 && identity.CredentialIDString(creds[0].ID) == identity.CredentialIDString(id)
	if last && len(pr.account.Keys) == 0 {
		w.renderAccountError(rw, r, pr, http.StatusConflict,
			"this is the only way into your account: register another passkey or add an SSH key "+
				"first, or ask an instance admin for an invite", "")
		return
	}
	if err := w.Ident.RemoveCredential(pr.account.Name, id, pr.account.Name); err != nil {
		if errors.Is(err, identity.ErrCredentialNotFound) {
			w.renderAccountError(rw, r, pr, http.StatusNotFound, err.Error(), "")
			return
		}
		w.renderAccountError(rw, r, pr, http.StatusBadRequest, err.Error(), "")
		return
	}
	w.audit("web.passkey.remove", pr.account.Name, "", identity.CredentialIDString(id))
	http.Redirect(rw, r, "/-/account?tab=security&saved=passkey-removed", http.StatusSeeOther)
}

func (w *Web) RemoveAccountKey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	fp := strings.TrimSpace(r.PostFormValue("fingerprint"))
	if fp == "" {
		w.renderAccountError(rw, r, pr, http.StatusBadRequest, "choose a key", "")
		return
	}
	if err := w.Ident.RemoveKey(pr.account.Name, fp, pr.account.Name); err != nil {
		w.renderAccountError(rw, r, pr, http.StatusBadRequest, err.Error(), "")
		return
	}
	w.audit("web.key.remove", pr.account.Name, "", fp)
	http.Redirect(rw, r, "/-/account?tab=security&saved=key-removed", http.StatusSeeOther)
}

// RemoveAccountSession signs out one of the signed-in account's other sessions.
// The current session is signed out with the global Sign out control instead, so
// a stale form cannot accidentally end the session reading the page.
func (w *Web) RemoveAccountSession(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	if w.Sessions == nil || pr.session == nil || pr.session.ID == "" {
		w.serverError(rw, r, "sessions are unavailable")
		return
	}
	id := strings.TrimSpace(r.PostFormValue("session"))
	if id == "" {
		http.Error(rw, "choose a session", http.StatusBadRequest)
		return
	}
	if id == pr.session.ID {
		http.Error(rw, "use Sign out to end this session", http.StatusBadRequest)
		return
	}
	if err := w.Sessions.RevokeSession(pr.account.Name, id); err != nil {
		w.serverError(rw, r, "cannot sign out the session: "+err.Error())
		return
	}
	w.audit("web.session.revoke", pr.account.Name, "", "session")
	http.Redirect(rw, r, "/-/account?tab=security&saved=session-revoked", http.StatusSeeOther)
}

// RemoveOtherAccountSessions signs out every session of the signed-in account
// except the one making the request.
func (w *Web) RemoveOtherAccountSessions(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	if w.Sessions == nil || pr.session == nil || pr.session.ID == "" {
		w.serverError(rw, r, "sessions are unavailable")
		return
	}
	n, err := w.Sessions.RevokeOtherSessions(pr.account.Name, pr.session.ID)
	if err != nil {
		w.serverError(rw, r, "cannot sign out other sessions: "+err.Error())
		return
	}
	w.audit("web.session.revoke-others", pr.account.Name, "", fmt.Sprintf("%d session(s)", n))
	http.Redirect(rw, r, "/-/account?tab=security&saved=sessions-revoked", http.StatusSeeOther)
}

package web

import (
	"errors"
	"net/http"
	"strings"

	"rodent.software/vole/forge/identity"
)

// AddAccountKey lets a signed-in person attach an SSH public key without an
// instance admin. Open registration is only useful for Git contributions if the
// account can turn its browser session into a key that pushes.
func (w *Web) AddAccountKey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	key := strings.TrimSpace(r.PostFormValue("key"))
	if key == "" {
		http.Error(rw, "paste an SSH public key", http.StatusBadRequest)
		return
	}
	fp, err := w.Ident.AddKey(pr.account.Name, key, pr.account.Name)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "already registered") {
			// Do not turn a known public key into a lookup of somebody else's name.
			msg = "that SSH key is already registered"
		}
		http.Error(rw, msg, http.StatusBadRequest)
		return
	}
	w.audit("web.key.add", pr.account.Name, "", fp)
	http.Redirect(rw, r, "/-/account", http.StatusSeeOther)
}

// RemoveAccountKey detaches one of the signed-in account's own keys. It is the
// same operation an instance admin can perform, scoped by the session account.
// RenameAccountPasskey relabels one of the signed-in account's own passkeys. A label
// is display text: the credential id is what signs in, so this is a small update and
// not a re-registration.
func (w *Web) RenameAccountPasskey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	id, err := identity.ParseCredentialID(strings.TrimSpace(r.PostFormValue("credential")))
	if err != nil {
		http.Error(rw, "choose a passkey", http.StatusBadRequest)
		return
	}
	label := strings.TrimSpace(r.PostFormValue("label"))
	if err := w.Ident.RenameCredential(pr.account.Name, id, label, pr.account.Name); err != nil {
		if errors.Is(err, identity.ErrCredentialNotFound) {
			http.Error(rw, err.Error(), http.StatusNotFound)
			return
		}
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.passkey.rename", pr.account.Name, "", identity.CredentialIDString(id)+" "+label)
	http.Redirect(rw, r, "/-/account", http.StatusSeeOther)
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
	id, err := identity.ParseCredentialID(strings.TrimSpace(r.PostFormValue("credential")))
	if err != nil {
		http.Error(rw, "choose a passkey", http.StatusBadRequest)
		return
	}
	creds, err := w.Ident.Credentials(pr.account.Name)
	if err != nil {
		w.serverError(rw, r, "cannot read passkeys: "+err.Error())
		return
	}
	last := len(creds) == 1 && identity.CredentialIDString(creds[0].ID) == identity.CredentialIDString(id)
	if last && len(pr.account.Keys) == 0 {
		http.Error(rw,
			"this is the only way into your account: register another passkey or add an SSH key "+
				"first, or ask an instance admin for an invite", http.StatusConflict)
		return
	}
	if err := w.Ident.RemoveCredential(pr.account.Name, id, pr.account.Name); err != nil {
		if errors.Is(err, identity.ErrCredentialNotFound) {
			http.Error(rw, err.Error(), http.StatusNotFound)
			return
		}
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.passkey.remove", pr.account.Name, "", identity.CredentialIDString(id))
	http.Redirect(rw, r, "/-/account", http.StatusSeeOther)
}

func (w *Web) RemoveAccountKey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginPost(rw, r, maxTinyForm)
	if !ok {
		return
	}
	fp := strings.TrimSpace(r.PostFormValue("fingerprint"))
	if fp == "" {
		http.Error(rw, "choose a key", http.StatusBadRequest)
		return
	}
	if err := w.Ident.RemoveKey(pr.account.Name, fp, pr.account.Name); err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.key.remove", pr.account.Name, "", fp)
	http.Redirect(rw, r, "/-/account", http.StatusSeeOther)
}

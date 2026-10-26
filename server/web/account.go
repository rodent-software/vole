package web

import (
	"net/http"
	"strings"
)

// AddAccountKey lets a signed-in person attach an SSH public key without an
// instance admin. Open registration is only useful for Git contributions if the
// account can turn its browser session into a key that pushes.
func (w *Web) AddAccountKey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 64<<10)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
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
	w.audit("web.key.add", pr.account.Name, fp)
	http.Redirect(rw, r, "/account", http.StatusSeeOther)
}

// RemoveAccountKey detaches one of the signed-in account's own keys. It is the
// same operation an instance admin can perform, scoped by the session account.
func (w *Web) RemoveAccountKey(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 16<<10)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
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
	w.audit("web.key.remove", pr.account.Name, fp)
	http.Redirect(rw, r, "/account", http.StatusSeeOther)
}

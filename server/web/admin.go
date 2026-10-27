package web

// Instance administration is split across the surfaces it belongs to: accounts
// live on their own Accounts page in the top navigation, and a repository's access
// rules are part of that repository's Settings page. An instance admin has the
// Admin role on every repository, so they can administer Settings there too.

import (
	"net/http"
)

// requireInstanceAdmin redirects an anonymous visitor to login and hides the
// admin surface from an authenticated non-admin.
func (w *Web) requireInstanceAdmin(rw http.ResponseWriter, r *http.Request) (*principal, bool) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return nil, false
	}
	if w.Ident == nil || !w.Ident.IsAdmin(pr.account.Name) {
		w.notFound(rw, r)
		return nil, false
	}
	return pr, true
}

func (w *Web) accountStatus(name string) string {
	if w.Ident == nil {
		return "missing"
	}
	acct, err := w.Ident.Find(name)
	if err != nil {
		return "missing"
	}
	return acct.Status
}

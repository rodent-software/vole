package web

// Instance admin accounts: the operations that used to need `vole admin account`.
// Account creation goes through CreateWithInvite, so the browser never asks an
// operator to paste somebody else's SSH key; the one-time enrollment link is the
// credential and is shown once.

import (
	"net/http"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/session"
)

type adminUserRow struct {
	Account  *identity.Account
	Sessions int
}

type adminUserView struct {
	Page
	Account  *identity.Account
	Sessions []session.Session
	// RoleScope and RoleHelp keep the role picker honest for a bot: it may hold
	// an instance role, but not the instance-admin role.
	RoleScope string
	RoleHelp  string
	Error     string
}

type adminInviteView struct {
	Page
	Account      *identity.Account
	Link         string
	Expires      time.Time
	BrowserLogin bool
}

// adminUserRows is the roster table on the Accounts tab. The session count is a
// read of each account's sessions, so it follows the same rule the account page
// does: a failure shows zero rather than failing the roster.
func (w *Web) adminUserRows() []adminUserRow {
	accounts := w.Ident.All()
	rows := make([]adminUserRow, 0, len(accounts))
	for _, acct := range accounts {
		row := adminUserRow{Account: acct}
		if w.Sessions != nil {
			if list, err := w.Sessions.List(acct.Name); err == nil {
				row.Sessions = len(list)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func (w *Web) adminUserView(r *http.Request, acct *identity.Account, msg string) adminUserView {
	v := adminUserView{
		Page: w.page(r, acct.Name), Account: acct, Error: msg,
		RoleScope: "instance",
		RoleHelp:  "Instance roles apply to public repositories. A repository-specific role can grant more on one repository. admin is the exception: it applies to every repository, private ones included.",
	}
	if acct.Bot() {
		v.RoleScope = "bot"
		v.RoleHelp = "Instance roles apply to public repositories. A repository-specific role can grant more on one repository. A bot cannot be an instance admin."
	}
	if w.Sessions != nil {
		v.Sessions, _ = w.Sessions.List(acct.Name)
	}
	return v
}

func (w *Web) adminInviteView(r *http.Request, acct *identity.Account, inv *identity.Invite) adminInviteView {
	// The token is in the fragment, so it is not sent to the server, not written to
	// an access log in front of it, and not carried in a Referer when the page
	// links anywhere.
	link := "/invite#" + inv.Token
	if base := w.Cfg.BaseURL(); base != "" {
		link = base + link
	}
	return adminInviteView{
		Page: w.page(r, "Enrollment link for "+acct.Name), Account: acct,
		Link: link, Expires: inv.Expires, BrowserLogin: w.enabled(),
	}
}

// adminUserPost is the shared gate for the action endpoints: instance admin,
// existing account, CSRF, and a parsed form.
func (w *Web) adminUserPost(rw http.ResponseWriter, r *http.Request) (*identity.Account, *principal, bool) {
	pr, ok := w.beginAdminPost(rw, r, maxSmallForm)
	if !ok {
		return nil, nil, false
	}
	acct, err := w.Ident.Find(r.PathValue("name"))
	if err != nil {
		w.notFound(rw, r)
		return nil, nil, false
	}
	return acct, pr, true
}

// AdminUsersPage keeps the old roster URL working. The roster is the Accounts tab
// on the Admin page now; the gate still runs here so an anonymous visitor is sent
// to login and a non-admin still gets the same 404 a missing page gets.
func (w *Web) AdminUsersPage(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireInstanceAdmin(rw, r); !ok {
		return
	}
	http.Redirect(rw, r, "/admin?tab=accounts", http.StatusMovedPermanently)
}

func (w *Web) CreateAdminUser(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.beginAdminPost(rw, r, maxSmallForm); !ok {
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	role, err := access.ParseRole(r.PostFormValue("role"))
	if err != nil {
		w.renderAdminTab(rw, r, "accounts", err.Error(), http.StatusBadRequest)
		return
	}
	acct, inv, err := w.Ident.CreateWithInviteRole(name, role, w.accountName(r), 0)
	if err != nil {
		w.renderAdminTab(rw, r, "accounts", err.Error(), http.StatusBadRequest)
		return
	}
	w.noStore(rw)
	w.render(rw, "admin_invite", w.adminInviteView(r, acct, inv), 0)
}

// CreateAdminBot creates an automation account. A bot has no browser sign-in, so
// an enrollment link would be a secret it could never use: the form collects the
// SSH key it acts with instead. The identity layer records the same audit line
// the CLI does, with the kind and the role.
func (w *Web) CreateAdminBot(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.beginAdminPost(rw, r, maxSmallForm)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	role, err := access.ParseRole(r.PostFormValue("role"))
	if err != nil {
		w.renderAdminTab(rw, r, "accounts", err.Error(), http.StatusBadRequest)
		return
	}
	key := strings.TrimSpace(r.PostFormValue("key"))
	if key == "" {
		w.renderAdminTab(rw, r, "accounts", "Paste a public key for the bot. A bot signs in with a key, not a browser.", http.StatusBadRequest)
		return
	}
	acct, err := w.Ident.CreateBot(name, role, key, pr.account.Name)
	if err != nil {
		w.renderAdminTab(rw, r, "accounts", err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(rw, r, "/users/"+acct.Name, http.StatusSeeOther)
}

func (w *Web) AdminUserPage(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireInstanceAdmin(rw, r); !ok {
		return
	}
	acct, err := w.Ident.Find(r.PathValue("name"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	w.render(rw, "admin_user", w.adminUserView(r, acct, ""), 0)
}

func (w *Web) SetAdminUserRole(rw http.ResponseWriter, r *http.Request) {
	acct, pr, ok := w.adminUserPost(rw, r)
	if !ok {
		return
	}
	role, err := access.ParseRole(r.PostFormValue("role"))
	if err != nil {
		w.render(rw, "admin_user", w.adminUserView(r, acct, err.Error()), http.StatusBadRequest)
		return
	}
	if _, err := w.Ident.SetInstanceRole(acct.Name, role, pr.account.Name); err != nil {
		w.render(rw, "admin_user", w.adminUserView(r, acct, err.Error()), http.StatusBadRequest)
		return
	}
	http.Redirect(rw, r, "/users/"+acct.Name, http.StatusSeeOther)
}

func (w *Web) RetireAdminUser(rw http.ResponseWriter, r *http.Request) {
	acct, pr, ok := w.adminUserPost(rw, r)
	if !ok {
		return
	}
	if got := strings.TrimSpace(r.PostFormValue("confirm")); got != acct.Name {
		w.render(rw, "admin_user", w.adminUserView(r, acct, "Type the account name exactly to confirm retirement."), http.StatusBadRequest)
		return
	}
	if _, err := w.Ident.Retire(acct.Name, pr.account.Name); err != nil {
		w.render(rw, "admin_user", w.adminUserView(r, acct, err.Error()), http.StatusBadRequest)
		return
	}
	http.Redirect(rw, r, "/admin?tab=accounts", http.StatusSeeOther)
}

func (w *Web) InviteAdminUser(rw http.ResponseWriter, r *http.Request) {
	acct, pr, ok := w.adminUserPost(rw, r)
	if !ok {
		return
	}
	inv, err := w.Ident.Invite(acct.Name, pr.account.Name, 0)
	if err != nil {
		w.render(rw, "admin_user", w.adminUserView(r, acct, err.Error()), http.StatusBadRequest)
		return
	}
	w.noStore(rw)
	w.render(rw, "admin_invite", w.adminInviteView(r, acct, inv), 0)
}

func (w *Web) RevokeAdminUserSessions(rw http.ResponseWriter, r *http.Request) {
	acct, _, ok := w.adminUserPost(rw, r)
	if !ok {
		return
	}
	if w.Sessions == nil {
		w.serverError(rw, r, "sessions are unavailable")
		return
	}
	if _, err := w.Sessions.RevokeAccount(acct.Name); err != nil {
		w.serverError(rw, r, "cannot revoke sessions: "+err.Error())
		return
	}
	http.Redirect(rw, r, "/users/"+acct.Name, http.StatusSeeOther)
}

func (w *Web) RemoveAdminUserKey(rw http.ResponseWriter, r *http.Request) {
	acct, pr, ok := w.adminUserPost(rw, r)
	if !ok {
		return
	}
	fingerprint := strings.TrimSpace(r.PostFormValue("fingerprint"))
	if fingerprint == "" {
		w.render(rw, "admin_user", w.adminUserView(r, acct, "Choose a key to remove."), http.StatusBadRequest)
		return
	}
	if err := w.Ident.RemoveKey(acct.Name, fingerprint, pr.account.Name); err != nil {
		w.render(rw, "admin_user", w.adminUserView(r, acct, err.Error()), http.StatusBadRequest)
		return
	}
	http.Redirect(rw, r, "/users/"+acct.Name, http.StatusSeeOther)
}

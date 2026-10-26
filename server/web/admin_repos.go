package web

// Creating a repository is an instance-admin operation because it chooses the
// owner and the name that every clone URL will use. After creation the admin is
// sent straight to the access editor, which is the next thing they usually need.

import (
	"net/http"
	"strings"

	"github.com/rodent-software/vole/forge/identity"
)

type adminRepoNewView struct {
	Page
	Accounts    []*identity.Account
	Name        string
	Description string
	Owner       string
	Error       string
}

func (w *Web) adminRepoNewView(r *http.Request, msg string) adminRepoNewView {
	var accounts []*identity.Account
	for _, acct := range w.Ident.All() {
		if acct.Active() {
			accounts = append(accounts, acct)
		}
	}
	return adminRepoNewView{Page: w.page(r, "New repository"), Accounts: accounts, Error: msg}
}

func (w *Web) AdminNewRepoPage(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireInstanceAdmin(rw, r); !ok {
		return
	}
	w.render(rw, "admin_repo_new", w.adminRepoNewView(r, ""), 0)
}

func (w *Web) CreateAdminRepo(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireInstanceAdmin(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	ownerName := strings.TrimSpace(r.PostFormValue("owner"))
	description := strings.TrimSpace(r.PostFormValue("description"))

	view := w.adminRepoNewView(r, "")
	view.Name, view.Owner, view.Description = name, ownerName, description
	fail := func(msg string) {
		view.Error = msg
		w.render(rw, "admin_repo_new", view, http.StatusBadRequest)
	}

	owner, err := w.Ident.Find(ownerName)
	if err != nil || !owner.Active() {
		fail("Choose an active account as the owner.")
		return
	}
	m, err := w.Repos.Create(name, owner.Name, description)
	if err != nil {
		fail(err.Error())
		return
	}
	if w.Index != nil {
		if err := w.Index.Upsert(m); err != nil {
			w.serverError(rw, r, "repository created but the index was not updated: "+err.Error())
			return
		}
	}
	w.audit("web.admin.repo.create", pr.account.Name, m.Name+" owner="+owner.Name)
	http.Redirect(rw, r, "/admin/repos/"+m.Name+"/access", http.StatusSeeOther)
}

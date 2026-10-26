package web

// Repository settings: the facts the repository admin owns, rather than the
// instance-wide access rules. Visibility is still an ACL default, because that
// is what the read path already consults; this page only toggles the anonymous
// role between none and read and leaves every explicit entry alone.

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

type settingsView struct {
	Page
	Name          string
	Description   string
	DefaultBranch string
	Public        bool
	Branches      []string
	Error         string
	Saved         bool
}

func (w *Web) settingsView(r *http.Request, m *repo.Meta, acl *access.ACL) settingsView {
	v := settingsView{
		Page:          w.page(r, m.Name+" · settings"),
		Name:          m.Name,
		Description:   m.Description,
		DefaultBranch: m.DefaultBranch,
		Public:        acl.Can("", access.Read),
	}
	if refs, err := m.Git().ListRefs("refs/heads/"); err == nil {
		internal := strings.TrimPrefix(metadata.Ref, "refs/heads/")
		for ref := range refs {
			name := strings.TrimPrefix(ref, "refs/heads/")
			if name == "" || name == internal || strings.HasPrefix(name, "contrib/") {
				continue
			}
			v.Branches = append(v.Branches, name)
		}
		sort.Strings(v.Branches)
	}
	v.Saved = r.URL.Query().Get("saved") == "1"
	return v
}

// settingsRepo applies the read rule before the admin rule, so a private
// repository is a 404 to an anonymous viewer and settings cannot confirm it.
func (w *Web) settingsRepo(rw http.ResponseWriter, r *http.Request) (*repo.Meta, *access.ACL, *principal, bool) {
	m, ok := w.open(rw, r)
	if !ok {
		return nil, nil, nil, false
	}
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return nil, nil, nil, false
	}
	acl, err := m.ACL()
	if err != nil {
		w.serverError(rw, r, "cannot read access rules: "+err.Error())
		return nil, nil, nil, false
	}
	if !acl.Can(pr.account.Name, access.Admin) {
		// Settings is an admin surface; a non-admin gets the same answer as a
		// missing page rather than a reminder that the tab exists.
		w.notFound(rw, r)
		return nil, nil, nil, false
	}
	return m, acl, pr, true
}

func (w *Web) SettingsPage(rw http.ResponseWriter, r *http.Request) {
	m, acl, _, ok := w.settingsRepo(rw, r)
	if !ok {
		return
	}
	w.render(rw, "settings", w.settingsView(r, m, acl), 0)
}

func (w *Web) SaveSettings(rw http.ResponseWriter, r *http.Request) {
	m, acl, pr, ok := w.settingsRepo(rw, r)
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

	description := strings.TrimSpace(r.PostFormValue("description"))
	branch := strings.TrimPrefix(strings.TrimSpace(r.PostFormValue("default_branch")), "refs/heads/")
	visibility := strings.ToLower(strings.TrimSpace(r.PostFormValue("visibility")))

	view := w.settingsView(r, m, acl)
	fail := func(msg string) {
		view.Error = msg
		view.Description = description
		view.DefaultBranch = branch
		w.render(rw, "settings", view, http.StatusBadRequest)
	}

	if utf8.RuneCountInString(description) > 500 {
		fail("The description is limited to 500 characters.")
		return
	}
	switch visibility {
	case "public":
		view.Public = true
	case "private":
		view.Public = false
	default:
		fail("Choose private or public visibility.")
		return
	}
	internal := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	if branch == internal || strings.HasPrefix(branch, "contrib/") {
		fail("Choose a shared branch, not an internal or contributor branch.")
		return
	}

	oldDescription, oldBranch := m.Description, m.DefaultBranch
	changed := false
	if branch != oldBranch {
		if err := m.SetDefaultBranch(branch); err != nil {
			fail(err.Error())
			return
		}
		changed = true
	}
	if description != oldDescription {
		if err := m.SetDescription(description); err != nil {
			w.serverError(rw, r, "cannot save the description: "+err.Error())
			return
		}
		changed = true
	}
	wasPublic := acl.Can("", access.Read)
	if view.Public != wasPublic {
		if view.Public {
			acl.Default = access.Read.String()
		} else {
			acl.Default = access.None.String()
		}
		if err := m.SetACL(acl, pr.account.Name); err != nil {
			w.serverError(rw, r, "cannot save access rules: "+err.Error())
			return
		}
		changed = true
	}
	if changed {
		if w.Index != nil {
			if err := w.Index.Upsert(m); err != nil {
				w.serverError(rw, r, "cannot update the repository index: "+err.Error())
				return
			}
		}
		detail := m.Name
		if description != oldDescription {
			detail += " description"
		}
		if branch != oldBranch {
			detail += " default_branch=" + branch
		}
		if view.Public != wasPublic {
			if view.Public {
				detail += " visibility=public"
			} else {
				detail += " visibility=private"
			}
		}
		w.audit("web.repo.settings", pr.account.Name, detail)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/settings?saved=1", http.StatusSeeOther)
}

// settingsFailure re-renders the form with the page's current values and a
// message, which is the right answer for a rejected confirmation or name.
func (w *Web) settingsFailure(rw http.ResponseWriter, r *http.Request, m *repo.Meta, acl *access.ACL, msg string) {
	v := w.settingsView(r, m, acl)
	v.Error = msg
	w.render(rw, "settings", v, http.StatusBadRequest)
}

func (w *Web) RenameRepository(rw http.ResponseWriter, r *http.Request) {
	m, acl, pr, ok := w.settingsRepo(rw, r)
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
	next := strings.TrimSpace(r.PostFormValue("name"))
	if strings.TrimSpace(r.PostFormValue("confirm")) != "yes" {
		w.settingsFailure(rw, r, m, acl, "Confirm that existing links will stop working.")
		return
	}
	if err := repo.ValidateName(next); err != nil {
		w.settingsFailure(rw, r, m, acl, err.Error())
		return
	}
	if next == m.Name {
		w.settingsFailure(rw, r, m, acl, "That is already the repository's name.")
		return
	}
	if _, err := w.Repos.Open(next); err == nil {
		w.settingsFailure(rw, r, m, acl, fmt.Sprintf("Repository %q already exists.", next))
		return
	}
	if w.RenameRepo == nil {
		w.serverError(rw, r, "repository rename is not wired into this server")
		return
	}
	if err := w.RenameRepo(m.Name, next); err != nil {
		w.serverError(rw, r, "cannot rename the repository: "+err.Error())
		return
	}
	w.audit("web.repo.rename", pr.account.Name, m.Name+" -> "+next)
	http.Redirect(rw, r, "/r/"+next+"/settings", http.StatusSeeOther)
}

func (w *Web) DeleteRepository(rw http.ResponseWriter, r *http.Request) {
	m, acl, pr, ok := w.settingsRepo(rw, r)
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
	if got := strings.TrimSpace(r.PostFormValue("confirm")); got != m.Name {
		w.settingsFailure(rw, r, m, acl, "Type the repository name exactly to confirm deletion.")
		return
	}
	if w.DeleteRepo == nil {
		w.serverError(rw, r, "repository deletion is not wired into this server")
		return
	}
	if err := w.DeleteRepo(m.Name); err != nil {
		w.serverError(rw, r, "cannot delete the repository: "+err.Error())
		return
	}
	w.audit("web.repo.delete", pr.account.Name, m.Name)
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

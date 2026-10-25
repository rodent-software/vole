package web

// Instance administration starts with the per-repository access rules. The
// routes are instance-admin only: a repository admin manages description,
// branch, and visibility, but not who gets which role or what CI may be trusted.

import (
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
)

var aclRoles = []string{"none", "read", "contributor", "maintain", "admin"}

type adminRepoView struct {
	Name        string
	Description string
	Public      bool
	Default     string
	Principals  int
	Runners     int
}

type aclRow struct {
	ID     string
	Label  string
	Name   string
	Status string
	Role   string
	Runner bool
}

type adminAccessView struct {
	Page
	Name        string
	Description string
	Public      bool
	Default     string
	Approvals   int
	Checks      bool
	Protected   string
	Roles       []string
	Rows        []aclRow
	Error       string
	Saved       bool
}

// requireInstanceAdmin redirects an anonymous visitor to login and hides the
// admin surface from an authenticated non-admin.
func (w *Web) requireInstanceAdmin(rw http.ResponseWriter, r *http.Request) (*principal, bool) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return nil, false
	}
	if w.Ident == nil || !w.Ident.IsAdmin(pr.account.ID) {
		w.notFound(rw, r)
		return nil, false
	}
	return pr, true
}

func (w *Web) AdminPage(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireInstanceAdmin(rw, r); !ok {
		return
	}
	repos, err := w.Repos.List()
	if err != nil {
		w.serverError(rw, r, "cannot list repositories: "+err.Error())
		return
	}
	views := make([]adminRepoView, 0, len(repos))
	for _, m := range repos {
		acl, err := m.ACL()
		if err != nil {
			w.serverError(rw, r, "cannot read access rules for "+m.Name+": "+err.Error())
			return
		}
		views = append(views, adminRepoView{
			Name:        m.Name,
			Description: m.Description,
			Public:      acl.Can("", access.Read),
			Default:     acl.Default,
			Principals:  len(acl.Entries),
			Runners:     len(acl.Runners),
		})
	}
	w.render(rw, "admin", struct {
		Page
		Repos []adminRepoView
	}{w.page(r, "Admin"), views}, 0)
}

func (w *Web) adminAccessView(r *http.Request, m *repo.Meta, acl *access.ACL, msg string) adminAccessView {
	return adminAccessView{
		Page:        w.page(r, m.Name+" · access"),
		Name:        m.Name,
		Description: m.Description,
		Public:      acl.Can("", access.Read),
		Default:     acl.Default,
		Approvals:   acl.RequiredApprovals(),
		Checks:      acl.RequiresChecks(),
		Protected:   strings.Join(acl.Protected, "\n"),
		Roles:       aclRoles,
		Rows:        w.aclRows(acl),
		Error:       msg,
		Saved:       r.URL.Query().Get("saved") == "1",
	}
}

func (w *Web) aclRows(a *access.ACL) []aclRow {
	isRunner := func(id string) bool {
		for _, runner := range a.Runners {
			if runner == id {
				return true
			}
		}
		return false
	}
	role := func(id string) string {
		if r, ok := a.Entries[id]; ok {
			return r
		}
		return access.None.String()
	}

	seen := map[string]bool{}
	var rows []aclRow
	add := func(id, label, name, status string) {
		seen[id] = true
		rows = append(rows, aclRow{
			ID: id, Label: label, Name: name, Status: status,
			Role: role(id), Runner: isRunner(id),
		})
	}
	if w.Ident != nil {
		for _, acct := range w.Ident.All() {
			add(acct.ID, acct.Label(), acct.Name, acct.Status)
		}
	}
	var extra []string
	for id := range a.Entries {
		if !seen[id] {
			extra = append(extra, id)
		}
	}
	for _, id := range a.Runners {
		if !seen[id] && !slices.Contains(extra, id) {
			extra = append(extra, id)
		}
	}
	sort.Strings(extra)
	for _, id := range extra {
		add(id, id, "", "missing")
	}
	return rows
}

func (w *Web) AdminAccessPage(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireInstanceAdmin(rw, r); !ok {
		return
	}
	m, err := w.Repos.Open(r.PathValue("name"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	acl, err := m.ACL()
	if err != nil {
		w.serverError(rw, r, "cannot read access rules: "+err.Error())
		return
	}
	w.render(rw, "admin_access", w.adminAccessView(r, m, acl, ""), 0)
}

func (w *Web) SaveAdminAccess(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireInstanceAdmin(rw, r)
	if !ok {
		return
	}
	m, err := w.Repos.Open(r.PathValue("name"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	acl, err := m.ACL()
	if err != nil {
		w.serverError(rw, r, "cannot read access rules: "+err.Error())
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

	updated := *acl
	updated.Entries = map[string]string{}
	defaultRole, err := access.ParseRole(r.PostFormValue("default"))
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	updated.Default = defaultRole.String()
	approvals, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("approvals")))
	if err != nil || approvals < 0 {
		http.Error(rw, "approvals must be a non-negative number", http.StatusBadRequest)
		return
	}
	updated.ApprovalsRequired = &approvals
	checks := r.PostFormValue("checks") != ""
	updated.ChecksRequired = &checks
	updated.Protected = splitLines(r.PostFormValue("protected"))

	var runners []string
	for _, row := range w.aclRows(acl) {
		// A field the form did not submit keeps whatever the ACL already had,
		// so a race with a newly added entry cannot silently delete it.
		if raw, present := r.PostForm["role:"+row.ID]; present {
			role, err := access.ParseRole(raw[0])
			if err != nil {
				http.Error(rw, "account "+row.Label+": "+err.Error(), http.StatusBadRequest)
				return
			}
			if role != access.None {
				updated.Entries[row.ID] = role.String()
			}
		} else if existing, ok := acl.Entries[row.ID]; ok {
			updated.Entries[row.ID] = existing
		}
		if r.PostFormValue("runner:"+row.ID) != "" {
			runners = append(runners, row.ID)
		}
	}
	updated.Runners = nil
	updated.SetRunners(runners)
	if err := m.SetACL(&updated, pr.account.ID); err != nil {
		w.serverError(rw, r, "cannot save access rules: "+err.Error())
		return
	}
	if w.Index != nil {
		if err := w.Index.Upsert(m); err != nil {
			w.serverError(rw, r, "cannot update the repository index: "+err.Error())
			return
		}
	}
	w.audit("web.admin.acl", pr.account.ID, m.Name)
	http.Redirect(rw, r, "/admin/repos/"+m.Name+"/access?saved=1", http.StatusSeeOther)
}

func splitLines(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

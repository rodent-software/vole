package web

// Repository settings: the facts the repository admin owns, rather than the
// instance-wide access rules. Visibility is still an ACL default, because that
// is what the read path already consults; this page only toggles the anonymous
// role between none and read and leaves every explicit entry alone.

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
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

	RepoAdmin     bool
	InstanceAdmin bool
	AccessDefault string
	Approvals     int
	Checks        bool
	Protected     string
	ACLRows       []aclRow
	AddAccounts   []string
	AccessError   string
	AccessSaved   bool
	AccessAdded   bool
}

type settingsContext struct {
	m             *repo.Meta
	acl           *access.ACL
	pr            *principal
	repoAdmin     bool
	instanceAdmin bool
}

func (w *Web) settingsView(r *http.Request, ctx *settingsContext) settingsView {
	v := settingsView{
		Page:          w.page(r, ctx.m.Name+" · settings"),
		Name:          ctx.m.Name,
		Description:   ctx.m.Description,
		DefaultBranch: ctx.m.DefaultBranch,
		Public:        ctx.acl.Can("", access.Read),
		RepoAdmin:     ctx.repoAdmin,
		InstanceAdmin: ctx.instanceAdmin,
		AccessDefault: ctx.acl.Default,
		Approvals:     ctx.acl.RequiredApprovals(),
		Checks:        ctx.acl.RequiresChecks(),
		Protected:     strings.Join(ctx.acl.Protected, "\n"),
	}
	if ctx.instanceAdmin {
		v.ACLRows = w.aclRows(ctx.acl)
		v.AddAccounts = w.addableAccounts(v.ACLRows)
	}
	if refs, err := ctx.m.Git().ListRefs("refs/heads/"); err == nil {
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
	saved := r.URL.Query().Get("saved")
	v.Saved = saved == "1"
	v.AccessSaved = saved == "access"
	v.AccessAdded = saved == "added"
	return v
}

// settingsContext applies the read rule before any admin rule, so a private
// repository is a 404 to an anonymous viewer and settings cannot confirm it.
// Repository admins own the settings; an instance admin is Admin on every
// repository, private ones included, so they get the whole page too.
func (w *Web) settingsContext(rw http.ResponseWriter, r *http.Request) (*settingsContext, bool) {
	m, ok := w.open(rw, r)
	if !ok {
		return nil, false
	}
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return nil, false
	}
	acl, err := m.ACL()
	if err != nil {
		w.serverError(rw, r, "cannot read access rules: "+err.Error())
		return nil, false
	}
	ctx := &settingsContext{
		m:             m,
		acl:           acl,
		pr:            pr,
		repoAdmin:     acl.Can(pr.account.Name, access.Admin),
		instanceAdmin: w.Ident != nil && w.Ident.IsAdmin(pr.account.Name),
	}
	if !ctx.repoAdmin && !ctx.instanceAdmin {
		// Settings is an admin surface; a non-admin gets the same answer as a
		// missing page rather than a reminder that the tab exists.
		w.notFound(rw, r)
		return nil, false
	}
	return ctx, true
}

func (w *Web) SettingsPage(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.settingsContext(rw, r)
	if !ok {
		return
	}
	w.render(rw, "settings", w.settingsView(r, ctx), 0)
}

func (w *Web) SaveSettings(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.settingsContext(rw, r)
	if !ok {
		return
	}
	if !ctx.repoAdmin {
		w.notFound(rw, r)
		return
	}
	m, acl, pr := ctx.m, ctx.acl, ctx.pr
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

	view := w.settingsView(r, ctx)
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
func (w *Web) settingsFailure(rw http.ResponseWriter, r *http.Request, ctx *settingsContext, msg string) {
	v := w.settingsView(r, ctx)
	v.Error = msg
	w.render(rw, "settings", v, http.StatusBadRequest)
}

func (w *Web) RenameRepository(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.settingsContext(rw, r)
	if !ok {
		return
	}
	if !ctx.repoAdmin {
		w.notFound(rw, r)
		return
	}
	m, pr := ctx.m, ctx.pr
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
		w.settingsFailure(rw, r, ctx, "Confirm that existing links will stop working.")
		return
	}
	if err := repo.ValidateName(next); err != nil {
		w.settingsFailure(rw, r, ctx, err.Error())
		return
	}
	if next == m.Name {
		w.settingsFailure(rw, r, ctx, "That is already the repository's name.")
		return
	}
	if _, err := w.Repos.Open(next); err == nil {
		w.settingsFailure(rw, r, ctx, fmt.Sprintf("Repository %q already exists.", next))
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
	ctx, ok := w.settingsContext(rw, r)
	if !ok {
		return
	}
	if !ctx.repoAdmin {
		w.notFound(rw, r)
		return
	}
	m, pr := ctx.m, ctx.pr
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
		w.settingsFailure(rw, r, ctx, "Type the repository name exactly to confirm deletion.")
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

// accessFailure re-renders the access form with the page's current values and a
// message, so a rejected role does not throw away the rest of the editor.
func (w *Web) accessFailure(rw http.ResponseWriter, r *http.Request, ctx *settingsContext, msg string) {
	v := w.settingsView(r, ctx)
	v.AccessError = msg
	w.render(rw, "settings", v, http.StatusBadRequest)
}

// SaveRepositoryAccess applies the instance-admin half of Settings: who may do
// what here, and what a protected branch requires before it can land.
func (w *Web) SaveRepositoryAccess(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.settingsContext(rw, r)
	if !ok {
		return
	}
	if !ctx.instanceAdmin {
		w.notFound(rw, r)
		return
	}
	m, acl, pr := ctx.m, ctx.acl, ctx.pr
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
		w.accessFailure(rw, r, ctx, err.Error())
		return
	}
	updated.Default = defaultRole.String()
	approvals, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("approvals")))
	if err != nil || approvals < 0 {
		w.accessFailure(rw, r, ctx, "approvals must be a non-negative number")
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
		if raw, present := r.PostForm["role:"+row.Name]; present {
			role, err := access.ParseRole(raw[0])
			if err != nil {
				w.accessFailure(rw, r, ctx, "account "+row.Name+": "+err.Error())
				return
			}
			if role != access.None {
				updated.Entries[row.Name] = role.String()
			}
		} else if existing, ok := acl.Entries[row.Name]; ok {
			updated.Entries[row.Name] = existing
		}
		if r.PostFormValue("runner:"+row.Name) != "" {
			runners = append(runners, row.Name)
		}
	}
	updated.Runners = nil
	updated.SetRunners(runners)
	if err := m.SetACL(&updated, pr.account.Name); err != nil {
		w.serverError(rw, r, "cannot save access rules: "+err.Error())
		return
	}
	if w.Index != nil {
		if err := w.Index.Upsert(m); err != nil {
			w.serverError(rw, r, "cannot update the repository index: "+err.Error())
			return
		}
	}
	w.audit("web.admin.acl", pr.account.Name, m.Name)
	http.Redirect(rw, r, "/r/"+m.Name+"/settings?saved=access#access", http.StatusSeeOther)
}

// AddRepositoryAccess grants one account a repository role and saves
// immediately. It is a separate form and endpoint from SaveRepositoryAccess so
// the button under the accounts table cannot be mistaken for the add control.
func (w *Web) AddRepositoryAccess(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.settingsContext(rw, r)
	if !ok {
		return
	}
	if !ctx.instanceAdmin {
		w.notFound(rw, r)
		return
	}
	m, acl, pr := ctx.m, ctx.acl, ctx.pr
	r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("new_account"))
	if name == "" {
		w.accessFailure(rw, r, ctx, "Choose an account to add.")
		return
	}
	acct, err := w.Ident.Find(name)
	if err != nil || !acct.Active() {
		w.accessFailure(rw, r, ctx, "Choose an active account to add.")
		return
	}
	role, err := access.ParseRole(r.PostFormValue("new_role"))
	if err != nil {
		w.accessFailure(rw, r, ctx, "New account "+acct.Name+": "+err.Error())
		return
	}
	if role == access.None {
		w.accessFailure(rw, r, ctx, "Choose a role to grant.")
		return
	}
	acl.Entries[acct.Name] = role.String()
	if err := m.SetACL(acl, pr.account.Name); err != nil {
		w.serverError(rw, r, "cannot save access rules: "+err.Error())
		return
	}
	if w.Index != nil {
		if err := w.Index.Upsert(m); err != nil {
			w.serverError(rw, r, "cannot update the repository index: "+err.Error())
			return
		}
	}
	w.audit("web.admin.acl.add", pr.account.Name, m.Name+" "+acct.Name+"="+role.String())
	http.Redirect(rw, r, "/r/"+m.Name+"/settings?saved=added#access", http.StatusSeeOther)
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

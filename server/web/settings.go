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
	"github.com/rodent-software/vole/forge/secret"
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
	// CanMaintain is who the secrets section is for: the accounts that approve
	// work and allow CI own the credentials the repository's jobs use. It is also
	// why a maintainer who is not an admin may open this page at all.
	CanMaintain bool
	// Secrets are the repository's secret names and versions. The page never holds
	// a value.
	Secrets       []secret.Info
	SecretError   string
	SavedSecret   string
	DeletedSecret string
	// SecretLimit is the most one value may hold, said in the form's help text.
	SecretLimit int
	// Access is the instance-admin half of the page, nil for a repository admin
	// who is not an instance admin.
	Access *accessView
}

type settingsContext struct {
	m             *repo.Meta
	acl           *access.ACL
	pr            *principal
	repoAdmin     bool
	canMaintain   bool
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
		CanMaintain:   ctx.canMaintain,
		InstanceAdmin: ctx.instanceAdmin,
		Access:        w.accessView(r, ctx),
	}
	if ctx.canMaintain && w.Secrets != nil {
		if infos, err := w.Secrets.List(ctx.m.ID); err == nil {
			v.Secrets = infos
		} else {
			v.SecretError = "The secrets could not be read: " + err.Error()
		}
	}
	v.SavedSecret = strings.TrimSpace(r.URL.Query().Get("secret_saved"))
	v.DeletedSecret = strings.TrimSpace(r.URL.Query().Get("secret_deleted"))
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
	v.Saved = r.URL.Query().Get("saved") == "1"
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
		repoAdmin:     canAdminister(acl, pr.account.Name),
		canMaintain:   canMaintain(acl, pr.account.Name),
		instanceAdmin: w.Ident != nil && w.Ident.IsAdmin(pr.account.Name),
	}
	if !ctx.canMaintain && !ctx.instanceAdmin {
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
	if !w.readForm(rw, r, maxSmallForm) {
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
		want := access.None
		if view.Public {
			want = access.Read
		}
		// Visibility is the one field this half of the page owns. Writing the whole
		// rule set back from a page that was loaded before an instance admin's change
		// would undo it — including restoring a role that was just revoked — so the
		// update is applied to the row as it is now.
		if _, err := m.UpdateACL(pr.account.Name, func(cur *access.ACL) error {
			cur.Default = want.String()
			return nil
		}); err != nil {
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
			// The card's head and language belong to the default branch, which may
			// have just changed.
			if branch != oldBranch {
				if _, err := w.Index.RefreshHead(m); err != nil && w.Logger != nil {
					w.Logger("web: refresh head for %s: %v", m.Name, err)
				} else if err := w.Index.RefreshContributors(m); err != nil && w.Logger != nil {
					w.Logger("web: refresh contributors for %s: %v", m.Name, err)
				}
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
		w.audit("web.repo.settings", pr.account.Name, m.Name, detail)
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
	if !w.readForm(rw, r, maxSmallForm) {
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
	w.audit("web.repo.rename", pr.account.Name, m.Name, "-> "+next)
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
	if !w.readForm(rw, r, maxSmallForm) {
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
	if err := w.DeleteRepo(m.Name, pr.account.Name); err != nil {
		w.serverError(rw, r, "cannot delete the repository: "+err.Error())
		return
	}
	w.audit("web.repo.delete", pr.account.Name, m.Name, "")
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

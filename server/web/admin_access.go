package web

// The instance-admin half of a repository's Settings page: the access rules, the
// review policy, and which accounts' CI results count as checks. It is the Access
// tab.
//
// It is a separate file from settings.go because it is a separate rule and a
// separate audience. A repository admin owns the description, the default branch
// and whether the repository is public; an instance admin owns who may do what in
// it. Both halves are tabs of one page because that is where an operator looks; the
// Access tab is only in the row for an instance admin, and a page whose only tab is
// this one says that the repository's details stay with its admins.

import (
	"net/http"
	"sort"
	"strconv"
	"strings"

	"rodent.software/vole/forge/access"
)

type aclRow struct {
	Name          string
	Status        string
	Role          string // repository-specific entry, or none when inherited
	InstanceRole  string
	EffectiveRole string
}

// accessView is the access section. It is built only for an instance admin: the
// page renders it with {{with .Access}}, so a nil view means no section.
type accessView struct {
	Default         string
	Approvals       int
	Checks          bool
	LinkedIssue     bool
	RequireFindings bool
	Protected       string
	PathRules       string
	Rows            []aclRow
	AddAccounts     []string
	Error           string
	Saved           bool
	Added           bool
}

func (w *Web) accessView(r *http.Request, ctx *settingsContext) *accessView {
	if !ctx.instanceAdmin {
		return nil
	}
	v := &accessView{
		Default:         ctx.acl.Default,
		Approvals:       ctx.acl.RequiredApprovals(),
		Checks:          ctx.acl.RequiresChecks(),
		LinkedIssue:     ctx.acl.RequiresLinkedIssue(),
		RequireFindings: ctx.acl.RequiresResolvedFindings(),
		Protected:       strings.Join(ctx.acl.Protected, "\n"),
		PathRules:       formatPathRules(ctx.acl.PathRules),
		Rows:            w.aclRows(ctx.acl),
	}
	v.AddAccounts = w.addableAccounts(v.Rows)
	switch r.URL.Query().Get("saved") {
	case "access":
		v.Saved = true
	case "added":
		v.Added = true
	}
	return v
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
	if !w.readForm(rw, r, maxSmallForm) {
		return
	}

	defaultRole, err := access.ParseRole(r.PostFormValue("default"))
	if err != nil {
		w.accessFailure(rw, r, ctx, err.Error())
		return
	}
	approvals, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("approvals")))
	if err != nil || approvals < 0 {
		w.accessFailure(rw, r, ctx, "approvals must be a non-negative number")
		return
	}
	checks := r.PostFormValue("checks") != ""
	linkedIssue := r.PostFormValue("require_linked_issue") != ""
	requireFindings := r.PostFormValue("require_resolved_findings") != ""
	protected := splitLines(r.PostFormValue("protected"))
	// The same rule the CLI applies: a pattern that can never match would show
	// the branch as protected in Settings and leave it open in the hook.
	if err := access.ValidateProtectedPatterns(protected); err != nil {
		w.accessFailure(rw, r, ctx, err.Error())
		return
	}
	pathLines := splitLines(r.PostFormValue("path_rules"))
	pathRules := make([]access.PathRule, 0, len(pathLines))
	for _, line := range pathLines {
		rule, err := access.ParsePathRuleLine(line)
		if err != nil {
			w.accessFailure(rw, r, ctx, err.Error())
			return
		}
		pathRules = append(pathRules, rule)
	}
	pathRules, err = access.NormalizePathRules(pathRules)
	if err != nil {
		w.accessFailure(rw, r, ctx, err.Error())
		return
	}

	// The rows this page rendered, and what the form said about each one. Anything
	// the form did not submit is not this submission's to change: an entry another
	// admin added while this page was open must survive the save.
	type roleChange struct {
		name string
		role access.Role
	}
	var roles []roleChange
	for _, row := range w.aclRows(acl) {
		if raw, present := r.PostForm["role:"+row.Name]; present {
			role, err := access.ParseRole(raw[0])
			if err != nil {
				w.accessFailure(rw, r, ctx, "account "+row.Name+": "+err.Error())
				return
			}
			roles = append(roles, roleChange{name: row.Name, role: role})
		}
	}

	if _, err := m.UpdateACL(pr.account.Name, func(cur *access.ACL) error {
		cur.Default = defaultRole.String()
		cur.ApprovalsRequired = &approvals
		cur.ChecksRequired = &checks
		cur.RequireLinkedIssue = linkedIssue
		cur.RequireResolvedFindings = &requireFindings
		cur.Protected = protected
		cur.PathRules = pathRules
		for _, rc := range roles {
			if rc.role == access.None {
				delete(cur.Entries, rc.name)
				continue
			}
			cur.Entries[rc.name] = rc.role.String()
		}
		return nil
	}); err != nil {
		w.serverError(rw, r, "cannot save access rules: "+err.Error())
		return
	}
	if w.Index != nil {
		if err := w.Index.Upsert(m); err != nil {
			w.serverError(rw, r, "cannot update the repository index: "+err.Error())
			return
		}
	}
	w.audit("web.admin.acl", pr.account.Name, m.Name, "")
	http.Redirect(rw, r, "/"+m.Name+"/settings?tab=access&saved=access#access", http.StatusSeeOther)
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
	m, pr := ctx.m, ctx.pr
	if !w.readForm(rw, r, maxSmallForm) {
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
	// One entry, applied to the rules as they are now: a page loaded before another
	// admin's change must not write that change away.
	if _, err := m.UpdateACL(pr.account.Name, func(cur *access.ACL) error {
		cur.Entries[acct.Name] = role.String()
		return nil
	}); err != nil {
		w.serverError(rw, r, "cannot save access rules: "+err.Error())
		return
	}
	if w.Index != nil {
		if err := w.Index.Upsert(m); err != nil {
			w.serverError(rw, r, "cannot update the repository index: "+err.Error())
			return
		}
	}
	w.audit("web.admin.acl.add", pr.account.Name, m.Name, acct.Name+"="+role.String())
	http.Redirect(rw, r, "/"+m.Name+"/settings?tab=access&saved=added#access", http.StatusSeeOther)
}

// accessFailure re-renders the access form with the page's current values and a
// message, so a rejected role does not throw away the rest of the editor.
func (w *Web) accessFailure(rw http.ResponseWriter, r *http.Request, ctx *settingsContext, msg string) {
	v := w.settingsView(r, ctx)
	v.focusTab("access")
	if v.Access == nil {
		v.Access = &accessView{}
	}
	v.Access.Error = msg
	w.render(rw, "settings", v, http.StatusBadRequest)
}

func formatPathRules(rules []access.PathRule) string {
	lines := make([]string, 0, len(rules))
	for _, r := range rules {
		lines = append(lines, access.FormatPathRule(r))
	}
	return strings.Join(lines, "\n")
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

// aclRows lists only the accounts this repository actually mentions: an explicit
// role entry. The roster is not enumerated here, because a repository with three
// entries should not render every account on the instance.
func (w *Web) aclRows(a *access.ACL) []aclRow {
	role := func(id string) string {
		if r, ok := a.Entries[id]; ok {
			return r
		}
		return access.None.String()
	}

	seen := map[string]bool{}
	var rows []aclRow
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		instance := access.None
		instanceAdmin := false
		if w.Ident != nil {
			instance = w.Ident.InstanceRole(name)
			instanceAdmin = w.Ident.IsAdmin(name)
		}
		rows = append(rows, aclRow{
			Name: name, Status: w.accountStatus(name),
			Role:          role(name),
			InstanceRole:  instance.String(),
			EffectiveRole: a.EffectiveRole(name, instanceAdmin).String(),
		})
	}
	for id := range a.Entries {
		add(id)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows
}

// addableAccounts are active accounts with no explicit role entry in this
// repository. They are the choices for the "Add account" control.
func (w *Web) addableAccounts(rows []aclRow) []string {
	if w.Ident == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.Name] = true
	}
	var out []string
	for _, acct := range w.Ident.All() {
		if acct.Active() && !seen[acct.Name] {
			out = append(out, acct.Name)
		}
	}
	sort.Strings(out)
	return out
}

package web

// Instance administration is split across the surfaces it belongs to: accounts
// live on their own Accounts page in the top navigation, and a repository's access
// rules are part of that repository's Settings page. An instance admin has the
// Admin role on every repository, so they can administer Settings there too.

import (
	"net/http"
	"sort"

	"github.com/rodent-software/vole/forge/access"
)

type roleOption struct {
	Value       string
	Name        string
	Description string
}

var instanceRoleOptions = []roleOption{
	{"none", "none", "no instance-wide access"},
	{"read", "read", "read and clone public repositories"},
	{"contribute", "contribute", "read, discuss, and push your own contrib branches"},
	{"maintain", "maintain", "push shared branches, triage, and approve on public repositories"},
	{"admin", "admin", "full admin on every repository, including private ones"},
}

var repoRoleOptions = []roleOption{
	{"none", "none", "no repository-specific entry"},
	{"read", "read", "clone, fetch, and browse"},
	{"contribute", "contribute", "discuss and push your own contrib branches"},
	{"maintain", "maintain", "push shared branches, triage, and approve"},
	{"admin", "admin", "manage access, protected branches, and settings"},
}

type rolePickerData struct {
	Name     string
	Selected string
	Legend   string
	Help     string
	Compact  bool
	Options  []roleOption
}

// newRolePicker is the one role-selection control. scope chooses the wording:
// instance roles apply to public repositories, while repository roles describe
// what the entry grants in one repository. compact is for table rows, where the
// descriptions live in the radio's accessible label rather than on screen.
func newRolePicker(name, selected, legend, help, scope string, compact bool) rolePickerData {
	options := instanceRoleOptions
	if scope == "repo" {
		options = repoRoleOptions
	}
	return rolePickerData{
		Name: name, Selected: selected, Legend: legend, Help: help,
		Compact: compact, Options: options,
	}
}

type aclRow struct {
	Name          string
	Status        string
	Role          string // repository-specific entry, or none when inherited
	InstanceRole  string
	EffectiveRole string
	Runner        bool
}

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

// aclRows lists only the accounts this repository actually mentions: an
// explicit role entry or a runner allowlist entry. The roster is not enumerated
// here, because a repository with three entries should not render every account
// on the instance.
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
			Role: role(name), Runner: isRunner(name),
			InstanceRole:  instance.String(),
			EffectiveRole: a.EffectiveRole(name, instanceAdmin).String(),
		})
	}
	for id := range a.Entries {
		add(id)
	}
	for _, id := range a.Runners {
		add(id)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows
}

// addableAccounts are active accounts with no explicit role or runner entry in
// this repository. They are the choices for the "Add account" control.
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

package web

// Instance administration is split across the surfaces it belongs to: accounts
// live on their own Users page in the top navigation, and a repository's access
// rules are part of that repository's Settings page. Both are instance-admin
// operations; repository admins own the rest of Settings.

import (
	"net/http"
	"slices"
	"sort"

	"github.com/rodent-software/vole/forge/access"
)

var aclRoles = []string{"none", "read", "contributor", "maintain", "admin"}

type aclRow struct {
	Name   string
	Status string
	Role   string
	Runner bool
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
	add := func(name, status string) {
		seen[name] = true
		rows = append(rows, aclRow{
			Name: name, Status: status,
			Role: role(name), Runner: isRunner(name),
		})
	}
	if w.Ident != nil {
		for _, acct := range w.Ident.All() {
			add(acct.Name, acct.Status)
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
	for _, name := range extra {
		add(name, "missing")
	}
	return rows
}

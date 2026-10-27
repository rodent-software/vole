package web

// The data every page and every fragment starts from: the document title, who is
// looking, the CSRF token, and which navigation item is current. A handler builds
// it with w.page, never by hand, so the chrome cannot disagree with the ACL that
// admitted the request.

import (
	"strings"

	"github.com/rodent-software/vole/forge/access"
)

// Page is embedded by every view. Exported so html/template can promote its
// fields; an unexported embedded type is not reachable from a template.
type Page struct {
	Title       string
	Error       string
	LoggedIn    bool
	User        string
	AccountName string
	// CSRF is derived from the session token and must be on every state-changing
	// form or fetch.
	CSRF string
	// DevLogin names the account a loopback browser is signed in as. Empty on a
	// normal instance; the header uses it to make the development state visible.
	DevLogin string
	// CanAdmin reports whether the viewer may administer the repository named in
	// the request path. The repository header uses it to show Settings.
	CanAdmin bool
	// InstanceAdmin reports whether the viewer may use the instance-wide admin
	// surface. The global bar uses it to show Admin.
	InstanceAdmin bool
	// Query is the repository search on the index page. The global search box
	// echoes it; other pages leave it empty.
	Query string
	// Section is the global destination the current page belongs to, used by the
	// rail to mark the current item. It is presentation only.
	Section string
}

// pageSection maps a request path to the global destination it belongs to. A
// repository page belongs to Repositories: the repository's own tabs carry the
// finer context.
func pageSection(path string) string {
	switch {
	case path == "/" || path == "/repos/new" || strings.HasPrefix(path, "/r/"):
		return "repos"
	case strings.HasPrefix(path, "/activity"):
		return "activity"
	case path == "/users" || strings.HasPrefix(path, "/users/"):
		return "users"
	case strings.HasPrefix(path, "/account"):
		return "account"
	}
	return ""
}

// who renders an account name for a page. It is a presentation helper only:
// nothing is authorized by what this returns.
func (w *Web) who(name string) string {
	if w.Ident == nil || name == "" {
		return name
	}
	a, err := w.Ident.Find(name)
	if err != nil {
		return name
	}
	return a.Name
}

// repoNav is the repository header's data: which repository, which tab is
// current, and whether anonymous readers can see it. Visibility comes from the
// same ACL rule the handlers use, so the lock/globe icon cannot disagree with
// whether an anonymous clone works. Templates call it as
// {{template "repohead" (nav .Name "issues")}}.
func (w *Web) repoNav(name, tab string, canAdmin bool) repoNavData {
	n := repoNavData{Name: name, Tab: tab, Private: true, CanAdmin: canAdmin}
	m, err := w.Repos.Open(name)
	if err != nil {
		return n
	}
	n.Description = m.Description
	if acl, err := m.ACL(); err == nil {
		n.Private = !acl.Can("", access.Read)
	}
	return n
}

type repoNavData struct {
	Name        string
	Description string
	Tab         string
	Private     bool
	CanAdmin    bool
}

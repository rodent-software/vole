package web

// The data every page and every fragment starts from: the document title, who is
// looking, the CSRF token, and which navigation item is current. A handler builds
// it with w.page, never by hand, so the chrome cannot disagree with the ACL that
// admitted the request.

import (
	"strings"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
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
// current, whether anonymous readers can see it, and how many open issues and
// change requests its tabs should advertise. Visibility comes from the same ACL
// rule the handlers use, so the lock/globe icon cannot disagree with whether an
// anonymous clone works. Templates call it as
// {{template "repohead" (nav .Name "issues" .CanAdmin)}}.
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
	n.OpenIssues, n.OpenRequests = w.openCounts(m)
	return n
}

// openCounts returns the counts the repository tabs show. They describe the
// whole repository, not a filtered page: a badge that changed when you searched
// would be a lie. A read that fails leaves a zero rather than failing the page
// the reader asked for; the tab still links to the list, which reports its own
// error if the same read fails there.
func (w *Web) openCounts(m *repo.Meta) (issues, requests int) {
	if w.Index != nil {
		if err := w.Index.Ensure(m); err == nil {
			if n, err := w.Index.IssueCount(m.ID, "open"); err == nil {
				issues = n
			}
		}
	}
	if list, err := metadata.LoadRequests(m.Git(), metadata.Ref); err == nil {
		for _, req := range list {
			if req.State == "open" {
				requests++
			}
		}
	}
	return issues, requests
}

type repoNavData struct {
	Name         string
	Description  string
	Tab          string
	Private      bool
	CanAdmin     bool
	OpenIssues   int
	OpenRequests int
}

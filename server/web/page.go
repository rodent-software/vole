package web

// The data every page and every fragment starts from: the document title, who is
// looking, the CSRF token, and which navigation item is current. A handler builds
// it with w.page, never by hand, so the chrome cannot disagree with the ACL that
// admitted the request.

import (
	"net/http"
	"net/url"
	"strings"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
)

// Page is embedded by every view. Exported so html/template can promote its
// fields; an unexported embedded type is not reachable from a template.
type Page struct {
	Title string
	Error string
	// RepoName is the repository the path names, empty on instance-wide pages.
	// The header reads it instead of parsing the URL again.
	RepoName    string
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
	// CanMaintain reports whether the viewer holds the maintainer capability. The
	// header shows Settings for a maintainer because that page holds the
	// repository's secrets, and a maintainer is who owns them.
	CanMaintain bool
	// CloneURL and SSHURL are the two transports the repository header offers to
	// copy. They are empty when the path does not name a repository.
	CloneURL string
	SSHURL   string
	// Site is the repository's deployed site URL. It is empty unless sites are
	// enabled, the repository is public, and its pages branch exists.
	Site string
	// InstanceAdmin reports whether the viewer may use the instance-wide admin
	// surface. The global bar uses it to show Admin.
	InstanceAdmin bool
	// NoIndex asks a crawler to leave the page out of an index. The account
	// directory and a profile are public on purpose, but a scraped roster is not
	// what "public" has to mean.
	NoIndex bool
	// Query is the repository search on the index page. Other pages leave it
	// empty.
	Query string
	// Section is the global destination the current page belongs to, used by the
	// rail to mark the current item. It is presentation only.
	Section string
	// InstanceName is what the instance calls itself: the configured
	// instance_name, or "Vole" when the file does not name one. The document
	// title and the brand link read it, so a renamed instance is renamed in the
	// tab as well as in the heading. It is never empty.
	InstanceName string
	// InstanceCSS and InstanceFavicon are the instance repository's overrides,
	// empty when the repository has no such file. The chrome links them after the
	// built-in assets so a theme wins without removing the defaults.
	InstanceCSS     string
	InstanceFavicon string
	// InstanceThemes are the selectable theme stylesheets from the instance
	// repository. The chrome links all of them; each is scoped to its own
	// data-theme value, so only the selected one applies.
	InstanceThemes []instanceThemeView
	// memo is what this request has already read. It is unexported because no
	// template may depend on it: the header only needs it to stop repeating work
	// the handler did.
	memo *requestMemo
}

// instanceThemeView is one theme in the Appearance picker and its stylesheet
// URL. The URL carries the commit so a push cannot leave a browser on a stale
// theme file.
type instanceThemeView struct {
	ID   string
	Name string
	URL  string
}

// pageSection maps a request path to the global destination it belongs to. The
// landing page is Home; a repository page belongs to Repositories, which is not
// the same place, so the bar does not mark Home current there.
func pageSection(path string) string {
	if path == "/" {
		return "home"
	}
	// Everything the forge itself serves lives under /-/, and everything else is
	// a repository page. A repository named "admin" is a repository.
	if !strings.HasPrefix(path, "/-/") {
		return "repos"
	}
	switch {
	case path == "/-/repos/new":
		return "repos"
	case strings.HasPrefix(path, "/-/activity"):
		return "activity"
	case path == "/-/admin" || path == "/-/status" || path == "/-/users" || strings.HasPrefix(path, "/-/users/"):
		return "admin"
	case path == "/-/u" || strings.HasPrefix(path, "/-/u/"):
		return "people"
	case strings.HasPrefix(path, "/-/account"):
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

// userRef is an account name as a template should render it. Known is false for
// a name that does not belong to an account, and the template then prints the
// name without a link: a commit author who never registered is a string, not a
// person, and a typo in a mention should not become a 404 somebody can click.
//
// Nothing is authorized by what this returns; the profile page applies the same
// read rules as every other page.
type userRef struct {
	Name  string
	Href  string
	Known bool
}

func (w *Web) userRef(name string) userRef {
	ref := userRef{Name: name}
	if w.Ident == nil || name == "" {
		return ref
	}
	a, err := w.Ident.Find(name)
	if err != nil {
		return ref
	}
	ref.Name = a.Name
	ref.Href = "/-/u/" + url.PathEscape(a.Name)
	ref.Known = true
	return ref
}

// repoNav is the repository header's data: which repository, which tab is
// current, whether anonymous readers can see it, the clone transports and site
// to offer, and how many open issues and change requests its tabs should
// advertise. Visibility comes from the same ACL rule the handlers use, so the
// lock/globe icon cannot disagree with whether an anonymous clone works.
// Templates call it as
// {{template "repohead" (nav .Page "issues")}}.
func (w *Web) repoNav(p Page, tab string) repoNavData {
	n := repoNavData{Name: p.RepoName, Tab: tab, Private: true, CanAdmin: p.CanMaintain || p.CanAdmin,
		CloneURL: p.CloneURL, SSHURL: p.SSHURL, Site: p.Site}
	if p.RepoName == "" {
		return n
	}
	m, err := w.repo(p.memo, p.RepoName)
	if err != nil {
		return n
	}
	n.Description = m.Description
	if acl, err := m.ACL(); err == nil {
		n.Private = !acl.Can("", access.Read)
	}
	n.OpenIssues, n.OpenRequests = w.openCounts(p.memo, m)
	return n
}

// openCounts returns the counts the repository tabs show. They describe the
// whole repository, not a filtered page: an "open" badge that changes when you
// searched would be a lie. A read that fails leaves a zero rather than failing
// the page the reader asked for; the tab still links to the list, which reports
// its own error if the same read fails there. The counts are remembered for the
// rest of the request, because the page asked for the same list.
func (w *Web) openCounts(memo *requestMemo, m *repo.Meta) (issues, requests int) {
	if memo != nil {
		memo.mu.Lock()
		c, ok := memo.counts[m.Name]
		memo.mu.Unlock()
		if ok {
			return c.issues, c.requests
		}
	}
	if w.Index != nil {
		if err := w.ensureIndex(memo, m); err == nil {
			if n, err := w.Index.IssueCount(m.ID, "open"); err == nil {
				issues = n
			}
			if n, err := w.Index.RequestCount(m.ID, "open"); err == nil {
				requests = n
			}
		}
	} else if list, err := w.requestsAt(memo, m); err == nil {
		// A server without an index (a test, or a CLI-shaped Web) still counts
		// from the branch.
		for _, req := range list {
			if req.State == "open" {
				requests++
			}
		}
	}
	if memo != nil {
		memo.mu.Lock()
		memo.counts[m.Name] = memoCounts{issues: issues, requests: requests}
		memo.mu.Unlock()
	}
	return issues, requests
}

// siteDeployed reports whether the repository actually has a site to link to.
// A configured pages domain is not enough: the site server only answers for a
// public repository's pages branch, so a link shown otherwise would lead to a
// 404. A missing branch is the normal state before the first deploy.
func (w *Web) siteDeployed(m *repo.Meta, acl *access.ACL) bool {
	if w.Cfg == nil || strings.TrimSpace(w.Cfg.PagesDomain) == "" || acl == nil {
		return false
	}
	if !acl.Can("", access.Read) {
		return false
	}
	ref := strings.TrimSpace(w.Cfg.PagesRef)
	if ref == "" {
		ref = "pages"
	}
	full := "refs/heads/" + ref
	refs, err := m.Git().ListRefs(full)
	if err != nil {
		return false
	}
	_, ok := refs[full]
	return ok
}

// RepoCounts answers the poll behind the repository tabs: the two open counts as
// out-of-band updates to the badges the header already shows. It reads the same
// counts the page did, so a new issue or change appears while the reader is on
// the page, and it sends nothing else, so the current tab, the clone menu and
// any form the reader has open stay where they are. A repository the viewer may
// not read answers 404 like every other page, so the poll cannot confirm that a
// private repository exists.
func (w *Web) RepoCounts(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	issues, requests := w.openCounts(memoOf(r), m)
	w.render(rw, "repo_counts_live", repoNavData{
		Name: m.Name, OpenIssues: issues, OpenRequests: requests, Live: true,
	}, 0)
}

type repoNavData struct {
	Name         string
	Description  string
	Tab          string
	Private      bool
	CanAdmin     bool
	CloneURL     string
	SSHURL       string
	Site         string
	OpenIssues   int
	OpenRequests int
	// Live marks a render of the count badges alone, where each one carries the
	// out-of-band swap the header's poll answers with.
	Live bool
}

package web

// Instance administration is one page with a tab for each part of it: how the
// instance is doing, what it stores, which runners are connected, the effective
// configuration, the accounts roster, and the audit log. A repository's access
// rules stay on that repository's Settings page, because they belong to the
// repository; an instance admin has the Admin role there too.

import (
	"net/http"
	"strings"
	"time"
)

// adminTab is one destination in the Admin page's tab row. The key is the value
// of ?tab= and, apart from the default, the URL the tab links to.
type adminTab struct {
	Key   string
	Label string
	Icon  string
}

// adminTabs is the tab order: the instance's state first, then the people, then
// the record of what they did.
var adminTabs = []adminTab{
	{Key: "overview", Label: "Overview", Icon: "layout-dashboard"},
	{Key: "storage", Label: "Storage", Icon: "hard-drive"},
	{Key: "runners", Label: "Runners", Icon: "server"},
	{Key: "configuration", Label: "Configuration", Icon: "sliders-horizontal"},
	{Key: "accounts", Label: "Accounts", Icon: "users"},
	{Key: "audit", Label: "Audit log", Icon: "history"},
}

func adminTabFrom(raw string) string {
	for _, t := range adminTabs {
		if t.Key == raw {
			return t.Key
		}
	}
	return "overview"
}

// adminPageView is the whole Admin page. Every tab reads the fields it needs and
// leaves the rest at zero, so one template can own the header, the tab row and
// the footer while each tab stays a section of its own.
type adminPageView struct {
	Page
	Tab  string
	Tabs []adminTab

	// Overview, storage, runners, configuration, and landing page.
	Accounts       int
	Repos          int
	Started        time.Time
	Storage        statusStorageView
	LFS            statusLFSView
	Views          statusViewsView
	RunnerErr      string
	RunnerSessions []runnerView
	RunnerQueue    []queueView
	RunnerWindow   string
	Config         *statusConfigView

	// InstanceRepo is the Configuration tab's Instance repository panel.
	InstanceRepo instanceRepoView

	// AccountSummary is the overview's counts, derived from the roster the users
	// directory lists.
	AccountSummary adminAccountSummary

	// Audit log.
	Audit       auditPageView
	RecentAudit adminAuditSummary

	// Configuration attention: the warnings from the configuration tab, repeated
	// on the overview so a development setting is visible without a click.
	ConfigWarnings []statusSetting
}

// adminAccountSummary is the roster at a glance: who can act, and who has been
// retired. A retired account keeps its name, so it is counted separately rather
// than hidden.
type adminAccountSummary struct {
	People  int
	Bots    int
	Admins  int
	Retired int
}

func (w *Web) accountSummary() adminAccountSummary {
	var s adminAccountSummary
	if w.Ident == nil {
		return s
	}
	for _, a := range w.Ident.All() {
		if !a.Active() {
			s.Retired++
			continue
		}
		if a.Bot() {
			s.Bots++
		} else {
			s.People++
		}
		if a.Admin {
			s.Admins++
		}
	}
	return s
}

// UsersNote is the Users card's one-line breakdown. Zero counts are left out,
// so a clean instance reads as "3 people" rather than a row of zeros, and each
// number is spelled for its count.
func (s adminAccountSummary) UsersNote() string {
	parts := []string{countLabel(s.People, "person", "people")}
	if s.Bots > 0 {
		parts = append(parts, countLabel(s.Bots, "bot", "bots"))
	}
	if s.Admins > 0 {
		parts = append(parts, countLabel(s.Admins, "admin", "admins"))
	}
	if s.Retired > 0 {
		parts = append(parts, countLabel(s.Retired, "retired", "retired"))
	}
	return strings.Join(parts, " · ")
}

// AdminPage is the instance-admin surface. The gate runs before anything is
// read, so a non-admin cannot use the tab a request names to learn what exists.
func (w *Web) AdminPage(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireInstanceAdmin(rw, r); !ok {
		return
	}
	tab := adminTabFrom(r.URL.Query().Get("tab"))
	if tab == "audit" {
		w.noStore(rw)
	}
	w.render(rw, "admin", w.adminView(r, tab, ""), 0)
}

// adminView fills the fields the current tab renders. A message is the result of
// a form POST that failed on this tab.
func (w *Web) adminView(r *http.Request, tab, msg string) adminPageView {
	v := adminPageView{Page: w.page(r, "Admin"), Tab: tab, Tabs: adminTabs, Started: w.Started}
	v.Page.Error = msg
	switch tab {
	case "accounts":
		// The tab is the creation forms; an existing account is managed from the
		// users directory, which is already paginated and searchable.
	case "audit":
		v.Audit = w.auditView(r)
	default:
		w.fillStatusView(r, &v)
	}
	return v
}

// renderAdminTab answers a write that failed on a tab. It renders the page the
// form came from with the error, rather than redirecting and losing the message.
func (w *Web) renderAdminTab(rw http.ResponseWriter, r *http.Request, tab, msg string, status int) {
	w.render(rw, "admin", w.adminView(r, tab, msg), status)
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

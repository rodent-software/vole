package web

// One account's profile: what a person has opened, reviewed and commented on,
// and the repositories that work is in.
//
// The numbers and the feed come from the same rows. forge/index keeps one event
// per opening, comment, approval and state change, so a profile is a grouped read
// of the events table and the activity feed is a page of it: "twelve issues
// opened" cannot disagree with the twelve rows the feed shows, because they are
// the same rows.
//
// Every read is scoped to the repositories the viewer may open. Two people can
// therefore see different totals for the same account, which is the honest
// answer: a private repository's work is not a number an outsider gets to learn.
// Account names themselves are public on this instance, so an unknown name is the
// only 404.

import (
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/forge/index"
)

const (
	// profilePage is how many events one page of a profile's Activity tab shows.
	profilePage = 25
	// profileRecent is how many events the Overview tab previews before linking
	// to the full feed.
	profileRecent = 5
)

// profileTab is one destination in the profile's tab row.
type profileTab struct {
	Key   string
	Label string
	Icon  string
}

var profileTabs = []profileTab{
	{Key: "overview", Label: "Overview", Icon: "layout-dashboard"},
	{Key: "repositories", Label: "Repositories", Icon: "folder"},
	{Key: "activity", Label: "Activity", Icon: "activity"},
}

// parseProfileTab resolves the tab a request asks for. Old links name a feed
// filter with ?type= or a page with ?page= and no tab; they still open Activity,
// so a bookmarked filtered profile does not silently turn into an overview.
func parseProfileTab(raw, typ string, page int) string {
	switch raw {
	case "overview", "repositories", "activity":
		return raw
	}
	if typ != "" || page > 1 {
		return "activity"
	}
	return "overview"
}

// profileFilter is how a ?type= narrows the feed. The page offers the four
// things a person does that the forge records: open issues, open changes,
// review, and comment. A release is deliberately absent: its event names a Git
// tag's tagger, which Vole cannot verify is the account, so it is not counted as
// somebody's work. query is the recognised spelling, so a page link and a chip
// keep the filter the reader chose rather than the one they typed.
type profileFilter struct {
	kind  string
	typ   string
	label string
	query string
}

func parseProfileFilter(v string) profileFilter {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "issues":
		return profileFilter{kind: "issue", label: "Issues", query: v}
	case "changes":
		return profileFilter{kind: "change", label: "Changes", query: v}
	case "reviews":
		return profileFilter{typ: "approval", label: "Reviews", query: v}
	case "comments":
		return profileFilter{typ: "comment", label: "Comments", query: v}
	}
	return profileFilter{}
}

// profileStats are the four numbers a profile leads with. Each is a link to the
// feed narrowed to the events it counts, so a number is never a dead end.
type profileStats struct {
	Issues   int
	Changes  int
	Reviews  int
	Comments int
}

// profileRepoRow is one repository's share of the work, for the cards beside the
// feed. A repository the viewer cannot read never reaches this list.
type profileRepoRow struct {
	Name     string
	Issues   int
	Changes  int
	Reviews  int
	Comments int
}

type profileView struct {
	Page
	Name     string
	Bot      bool
	Active   bool
	Joined   time.Time
	ShowRole bool
	Role     string
	// Bio is the rendered, sanitized profile bio. Empty when the account has not
	// written one.
	Bio   template.HTML
	Tab   string
	Tabs  []profileTab
	Stats profileStats
	Repos []profileRepoRow
	// Type is the raw ?type= a chip keeps, empty for the whole feed.
	Type   string
	Events []activityEvent
	Pager  pager
}

// renderAccountBio renders the public profile bio with the shared Markdown
// sanitizer and mention linker. It has no repository context: names mention
// accounts, "#' references stay literal, and relative links are left as written.
func (w *Web) renderAccountBio(src string) template.HTML {
	return w.renderTreeMarkdown(treeDoc{Mentions: true}, src)
}

// ProfilePage serves GET /u/{name}.
func (w *Web) ProfilePage(rw http.ResponseWriter, r *http.Request) {
	if w.Ident == nil {
		w.notFound(rw, r)
		return
	}
	acct, err := w.Ident.Find(strings.TrimSpace(r.PathValue("name")))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if w.Index == nil {
		w.serverError(rw, r, "the index is unavailable, so a profile cannot be counted")
		return
	}

	typ := r.URL.Query().Get("type")
	filter := parseProfileFilter(typ)
	number, _ := strconv.Atoi(r.URL.Query().Get("page"))
	tab := parseProfileTab(r.URL.Query().Get("tab"), filter.query, number)

	entries, err := w.visibleRepos(r, "")
	if err != nil {
		w.serverError(rw, r, "index unavailable: "+err.Error())
		return
	}
	memo := memoOf(r)
	repoIDs, names := w.visibleIndexedRepos(memo, entries)

	counts, err := w.Index.ActorActivity(repoIDs, acct.Name)
	if err != nil {
		w.serverError(rw, r, "cannot read profile: "+err.Error())
		return
	}
	stats, repos := profileTotals(counts, names)

	var events []activityEvent
	var pages pager
	switch tab {
	case "activity":
		events, pages, err = w.profileEvents(repoIDs, names, acct.Name, filter, number)
	case "overview":
		// The overview previews the unfiltered feed; the Activity tab owns the
		// filters and the full pager.
		events, _, err = w.profileEvents(repoIDs, names, acct.Name, profileFilter{}, 1)
		if len(events) > profileRecent {
			events = events[:profileRecent]
		}
	}
	if err != nil {
		w.serverError(rw, r, "cannot read profile activity: "+err.Error())
		return
	}

	page := w.page(r, acct.Name)
	if filter.label != "" && tab == "activity" {
		page.Title = acct.Name + " · " + filter.label
	}
	page.NoIndex = true
	var bio template.HTML
	if text := strings.TrimSpace(acct.Bio); text != "" {
		bio = w.renderAccountBio(text)
	}
	view := profileView{
		Page: page, Name: acct.Name, Bot: acct.Bot(), Active: acct.Active(), Joined: acct.Created,
		Bio: bio, Tab: tab, Tabs: profileTabs,
		Stats: stats, Repos: repos, Type: filter.query, Events: events, Pager: pages,
	}
	// The instance role is a targeting list rather than a description of
	// someone's work, so only an instance admin is told who administers the
	// instance.
	if page.InstanceAdmin {
		view.ShowRole = true
		view.Role = acct.Role.String()
	}
	w.render(rw, "profile", view, 0)
}

// visibleIndexedRepos returns the readable repositories' ids and names, with each
// repository's derived rows brought up to date. It is the set every instance-wide
// count is allowed to include; a repository the viewer cannot read is absent, not
// zero. The refresh is the same one /activity and the landing page pay for, so a
// browser write is visible without waiting for a push.
func (w *Web) visibleIndexedRepos(memo *requestMemo, entries []index.Entry) ([]string, map[string]string) {
	repoIDs := make([]string, 0, len(entries))
	names := make(map[string]string, len(entries))
	for _, e := range entries {
		m, err := w.Repos.Meta(e.Name)
		if err != nil {
			continue
		}
		if err := w.ensureIndex(memo, m); err != nil {
			if w.Logger != nil {
				w.Logger("web: index for %s: %v", e.Name, err)
			}
			continue
		}
		repoIDs = append(repoIDs, e.ID)
		names[e.ID] = e.Name
	}
	return repoIDs, names
}

// profileEvents is one page of an account's feed. The count and the page are the
// same filter, so the pager's total and the rows cannot describe different sets.
func (w *Web) profileEvents(repoIDs []string, names map[string]string, actor string,
	f profileFilter, number int) ([]activityEvent, pager, error) {
	count, err := w.Index.ActorEventCount(repoIDs, f.kind, f.typ, actor)
	if err != nil {
		return nil, pager{}, err
	}
	p := newPager(count, profilePage, number, profileURL(actor, f.query))
	p.Label = "Profile pages"
	if p.Total == 0 {
		return nil, p, nil
	}
	from, _ := p.rows()
	rows, err := w.Index.ActorEvents(repoIDs, f.kind, f.typ, actor, profilePage, from)
	if err != nil {
		return nil, p, err
	}
	events := make([]activityEvent, 0, len(rows))
	for _, row := range rows {
		events = append(events, w.activityEventFromRow(row, names[row.RepoID], true))
	}
	return events, p, nil
}

// profileURL builds a page link that keeps the filter, so paging never silently
// widens what the reader asked for. typ is the page's own spelling of the filter
// ("reviews"), not the event type it maps to ("approval").
func profileURL(name, typ string) func(int) string {
	return func(n int) string {
		v := url.Values{}
		if typ != "" {
			v.Set("type", typ)
		}
		if n > 1 {
			v.Set("page", strconv.Itoa(n))
		}
		base := "/-/u/" + url.PathEscape(name)
		if q := v.Encode(); q != "" {
			return base + "?" + q
		}
		return base
	}
}

// profileTotals folds the grouped event rows into the stat panel and the
// repository cards. It is a pure function of the rows so the counting rules can be
// tested without a database, and so the panel and the cards cannot disagree.
func profileTotals(counts []index.ActorCount, names map[string]string) (profileStats, []profileRepoRow) {
	var stats profileStats
	byRepo := map[string]*profileRepoRow{}
	for _, c := range counts {
		row := byRepo[c.RepoID]
		if row == nil {
			row = &profileRepoRow{Name: names[c.RepoID]}
			byRepo[c.RepoID] = row
		}
		switch {
		case c.Kind == "issue" && c.Type == "open":
			stats.Issues += c.N
			row.Issues += c.N
		case c.Kind == "change" && c.Type == "open":
			stats.Changes += c.N
			row.Changes += c.N
		case c.Type == "approval":
			stats.Reviews += c.N
			row.Reviews += c.N
		case c.Type == "comment":
			stats.Comments += c.N
			row.Comments += c.N
		}
	}
	repos := make([]profileRepoRow, 0, len(byRepo))
	for _, row := range byRepo {
		// A repository where the only events are state changes has nothing to put
		// on a card; the feed still shows those events.
		if row.Issues+row.Changes+row.Reviews+row.Comments == 0 {
			continue
		}
		repos = append(repos, *row)
	}
	sort.Slice(repos, func(i, j int) bool { return repos[i].Name < repos[j].Name })
	return stats, repos
}

package web

// The landing page and the instance-wide activity feed.
//
// The landing page answers three questions in one screen: what this forge is,
// what is in it, and what happened lately. Repositories are the main column; the
// merged feed is a rail beside them. Both come from one read per repository, so
// listing a repository does not cost a second walk over its history.

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/internal/lang"
)

const (
	// homeEventLimit is what fits in the rail without turning the landing page
	// back into a feed. The full feed has its own page at /activity.
	homeEventLimit = 10
	// instanceEventPage is what one page of /activity shows.
	instanceEventPage = 50
)

// instanceInfo is the identity the landing page shows. It is derived from the
// configuration rather than hard-coded, so an operator can name their forge
// without changing the wordmark.
type instanceInfo struct {
	Name    string
	Tagline string
}

// homeVitals are the signs of life on the landing page. Every number is derived
// from what the viewer can read: a private repository's activity is not counted.
type homeVitals struct {
	Repos        int
	LastActivity time.Time
}

// repoCard is one repository in the repository grid. It is a summary of the same
// activity feed the rail uses, not a second source of truth.
type repoCard struct {
	Name        string
	Description string
	Branch      string
	Private     bool
	Commit      *git.Commit
	LastTag     *git.Tag
	OpenIssues  int
	OpenChanges int
	Language    string
	LangClass   string
	Updated     time.Time
}

type homeData struct {
	Page
	Instance         instanceInfo
	Vitals           homeVitals
	Cards            []repoCard
	Events           []activityEvent
	OpenRegistration bool
}

type instanceActivityData struct {
	Page
	Kind   string
	Events []activityEvent
	Pager  pager
}

// IndexPage serves GET /{$}: the landing page, or repository search results when
// q is set. Search results reuse the repository cards so a match looks like a
// repository rather than a table row.
func (w *Web) IndexPage(rw http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	entries, err := w.visibleRepos(r, query)
	if err != nil {
		w.serverError(rw, r, "index unavailable: "+err.Error())
		return
	}

	page := w.page(r, "Repositories")
	page.Query = query
	data := homeData{
		Page:             page,
		Instance:         w.instanceInfo(r),
		OpenRegistration: w.Cfg != nil && w.Cfg.OpenRegistration,
	}

	var events []activityEvent
	memo := memoOf(r)
	if w.Index != nil {
		data.Cards = w.repoCards(memo, entries)
		events = w.homeEvents(memo, entries)
	} else {
		// A Web without an index (a test, or a CLI-shaped Web) builds the cards
		// and the rail from git, as every page used to.
		data.Cards, events = w.repoCardsFromGit(memo, entries)
	}
	if query != "" {
		sort.SliceStable(data.Cards, func(i, j int) bool { return data.Cards[i].Name < data.Cards[j].Name })
	} else {
		sortCards(data.Cards)
		if len(events) > homeEventLimit {
			events = events[:homeEventLimit]
		}
		data.Events = events
		data.Vitals = w.homeVitals(r, entries, events)
	}
	w.render(rw, "index", data, 0)
}

// InstanceActivity serves GET /activity: the whole feed, with the type filter
// that would make the landing page rail too heavy.
func (w *Web) InstanceActivity(rw http.ResponseWriter, r *http.Request) {
	kind := normalizeActivityKind(r.URL.Query().Get("kind"))
	entries, err := w.visibleRepos(r, "")
	if err != nil {
		w.serverError(rw, r, "index unavailable: "+err.Error())
		return
	}
	number, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if w.Index == nil {
		w.serverError(rw, r, "the activity feed is unavailable right now")
		return
	}
	repoIDs := make([]string, 0, len(entries))
	names := make(map[string]string, len(entries))
	metas := make([]*repo.Meta, 0, len(entries))
	memo := memoOf(r)
	for _, e := range entries {
		m, err := w.Repos.Meta(e.Name)
		if err != nil {
			continue
		}
		// The feed reads the index directly, so each repository it can show has
		// to be current: a browser write never passes through the push hook.
		if err := w.ensureIndex(memo, m); err != nil {
			if w.Logger != nil {
				w.Logger("web: activity index for %s: %v", e.Name, err)
			}
			continue
		}
		repoIDs = append(repoIDs, e.ID)
		names[e.ID] = e.Name
		metas = append(metas, m)
	}
	events, pager, err := w.activityPage(repoIDs, names, kind, "", "", true,
		number, instanceEventPage, instanceActivityURL(kind), "Activity pages")
	if err != nil {
		w.serverError(rw, r, "cannot read activity: "+err.Error())
		return
	}
	w.render(rw, "instance_activity", instanceActivityData{
		Page: w.page(r, "Activity"), Kind: kind, Events: events, Pager: pager,
	}, 0)
}

// visibleRepos returns the repositories the viewer may read, optionally narrowed
// by a name/description search. A repository the viewer cannot read is absent,
// the same answer as a repository that does not exist.
func (w *Web) visibleRepos(r *http.Request, query string) ([]index.Entry, error) {
	entries, err := w.Index.List()
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(query))
	var visible []index.Entry
	for _, e := range entries {
		// Meta rather than Open: visibility needs the id and the ACL, not the
		// default branch, so do not spend a git call per repository on it.
		m, err := w.Repos.Meta(e.Name)
		if err != nil {
			continue
		}
		if !w.canRead(r, m) {
			continue
		}
		if needle != "" &&
			!strings.Contains(strings.ToLower(e.Name), needle) &&
			!strings.Contains(strings.ToLower(e.Description), needle) {
			continue
		}
		visible = append(visible, e)
	}
	return visible, nil
}

// repoCards builds one card per repository from the index: the head summary and
// language were recorded when the push landed, the counts and the newest event
// time are index reads, and the ACL is the instance's rules. Nothing here starts
// a git process.
func (w *Web) repoCards(memo *requestMemo, entries []index.Entry) []repoCard {
	type item struct {
		entry           index.Entry
		issues, changes int
		acl             *access.ACL
	}
	items := make([]item, 0, len(entries))
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		m, err := w.Repos.Meta(e.Name)
		if err != nil {
			continue
		}
		it := item{entry: e}
		if err := w.ensureIndex(memo, m); err == nil {
			it.issues, _ = w.Index.IssueCount(e.ID, "open")
			it.changes, _ = w.Index.RequestCount(e.ID, "open")
		}
		it.acl, _ = m.ACL()
		items = append(items, it)
		ids = append(ids, e.ID)
	}
	updated, _ := w.Index.LastEventTimes(ids)
	releases, _ := w.Index.LastReleases(ids)

	cards := make([]repoCard, 0, len(items))
	for _, it := range items {
		e := it.entry
		card := repoCard{
			Name: e.Name, Description: e.Description, Branch: e.DefaultBranch,
			Private: true, OpenIssues: it.issues, OpenChanges: it.changes,
		}
		if e.HeadSHA != "" {
			card.Commit = &git.Commit{
				SHA: e.HeadSHA, Subject: e.HeadSubject, Author: e.HeadAuthor, When: e.HeadWhen,
			}
			card.Language, card.LangClass = e.Language, e.LangClass
		}
		if it.acl != nil {
			card.Private = !it.acl.Can("", access.Read)
		}
		if name, ok := releases[e.ID]; ok {
			card.LastTag = &git.Tag{Name: name}
		}
		if t, ok := updated[e.ID]; ok {
			card.Updated = t
		} else if e.HeadSHA != "" {
			card.Updated = time.Unix(e.HeadWhen, 0).UTC()
		}
		cards = append(cards, card)
	}
	return cards
}

// homeEvents is the landing page rail: the newest events across every visible
// repository, one events-table query, bounded to what fits in the rail.
func (w *Web) homeEvents(memo *requestMemo, entries []index.Entry) []activityEvent {
	repoIDs := make([]string, 0, len(entries))
	names := make(map[string]string, len(entries))
	for _, e := range entries {
		m, err := w.Repos.Meta(e.Name)
		if err != nil {
			continue
		}
		if err := w.ensureIndex(memo, m); err != nil {
			continue
		}
		repoIDs = append(repoIDs, e.ID)
		names[e.ID] = e.Name
	}
	rows, err := w.Index.Events(repoIDs, "", "", "", homeEventLimit, 0)
	if err != nil {
		return nil
	}
	out := make([]activityEvent, 0, len(rows))
	for _, row := range rows {
		out = append(out, w.activityEventFromRow(row, names[row.RepoID], true))
	}
	return out
}

// repoCardsFromGit is the fallback for a Web without an index: one pass per
// repository builds the card and its events from git.
func (w *Web) repoCardsFromGit(memo *requestMemo, entries []index.Entry) ([]repoCard, []activityEvent) {
	cards := make([]repoCard, 0, len(entries))
	var events []activityEvent
	for _, e := range entries {
		m, err := w.repo(memo, e.Name)
		if err != nil {
			continue
		}
		feed := w.repoActivity(memo, m, "", "", "", homeEventLimit)
		card := repoCard{
			Name: e.Name, Description: e.Description, Branch: m.DefaultBranch,
			Private: true, Commit: feed.LastCommit, LastTag: feed.LastTag,
			OpenIssues: feed.OpenIssues, OpenChanges: feed.OpenChanges,
		}
		if feed.LastCommit != nil {
			if tree, err := m.Git().LsTreeR(feed.LastCommit.SHA); err == nil {
				card.Language, card.LangClass = lang.Top(tree)
			}
		}
		if acl, err := m.ACL(); err == nil {
			card.Private = !acl.Can("", access.Read)
		}
		if len(feed.Events) > 0 {
			card.Updated = feed.Events[0].Time
		} else if feed.LastCommit != nil {
			card.Updated = time.Unix(feed.LastCommit.When, 0).UTC()
		}
		cards = append(cards, card)
		for _, ev := range feed.Events {
			ev.Repo = m.Name
			events = append(events, ev)
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].Time.After(events[j].Time) })
	return cards, events
}

// instanceActivityURL builds a page link for /activity, keeping the kind filter
// so paging never silently widens the feed.
func instanceActivityURL(kind string) func(int) string {
	return func(n int) string {
		v := url.Values{}
		if kind != "" {
			v.Set("kind", kind)
		}
		if n > 1 {
			v.Set("page", strconv.Itoa(n))
		}
		if q := v.Encode(); q != "" {
			return "/activity?" + q
		}
		return "/activity"
	}
}

func paginate(events []activityEvent, number, perPage int, urlFor func(int) string, label string) ([]activityEvent, pager) {
	p := newPager(len(events), perPage, number, urlFor)
	p.Label = label
	if len(events) == 0 {
		return nil, p
	}
	from, to := p.rows()
	return events[from:to], p
}

// sortCards puts the repository that changed most recently first. A repository
// with no history sorts last, by name, so a fresh instance still has a stable
// order.
func sortCards(cards []repoCard) {
	sort.SliceStable(cards, func(i, j int) bool {
		a, b := cards[i].Updated, cards[j].Updated
		if !a.Equal(b) {
			return a.After(b)
		}
		return cards[i].Name < cards[j].Name
	})
}

// homeVitals is the public front-door summary. Runner presence is deliberately
// absent: the status page is the instance-admin surface for that.
func (w *Web) homeVitals(r *http.Request, entries []index.Entry, events []activityEvent) homeVitals {
	v := homeVitals{Repos: len(entries)}
	if len(events) > 0 {
		v.LastActivity = events[0].Time
	}
	return v
}

// instanceInfo names the forge. The address is already in the browser bar, so
// the page does not repeat it.
func (w *Web) instanceInfo(_ *http.Request) instanceInfo {
	info := instanceInfo{
		Name:    "Vole",
		Tagline: "Code, issues, changes, and CI, hosted here.",
	}
	if w.Cfg != nil {
		if v := strings.TrimSpace(w.Cfg.InstanceName); v != "" {
			info.Name = v
		}
		if v := strings.TrimSpace(w.Cfg.InstanceTagline); v != "" {
			info.Tagline = v
		}
	}
	return info
}

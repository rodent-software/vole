package web

// The landing page and the instance-wide activity feed.
//
// The landing page is the repository grid beside a rail of what is happening and
// what the code is written in. The cards and the rail come from one read per
// repository, so listing a repository does not cost a second walk over its
// history.

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/lang"
)

const (
	// homeEventLimit is what fits in the rail without turning the landing page
	// back into a feed. The full feed has its own page at /activity.
	homeEventLimit = 10
	// homeRepoLimit is how many repository cards the landing page shows before
	// linking to the full directory at /-/repos. Pinned repositories are ordered
	// first, so an admin can keep an important repository on the home page.
	homeRepoLimit = 10
	// homeContributorLimit is how many accounts the landing page's forge-wide
	// contributor list names, matching the repository overview's short list.
	homeContributorLimit = overviewContributorLimit
	// instanceEventPage is what one page of /activity shows.
	instanceEventPage = 50
)

// repoCard is one repository in the repository grid. It is a summary of the same
// activity feed the rail uses, not a second source of truth.
type repoCard struct {
	ID          string
	Name        string
	Description string
	Branch      string
	Private     bool
	Site        string
	LastTag     *git.Tag
	OpenIssues  int
	OpenChanges int
	Language    string
	LangClass   string
	Updated     time.Time
	Pinned      bool
	// Home marks the landing page's larger cards. CanPin and Next are set only
	// for an instance admin, so the card can offer a pin control without the
	// handler handing the template an authorization decision.
	Home   bool
	CanPin bool
	CSRF   string
	Next   string
}

type homeData struct {
	Page
	Cards            []repoCard
	Events           []activityEvent
	Contributors     []contributorView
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
	data, err := w.homeView(r, query)
	if err != nil {
		w.serverError(rw, r, "index unavailable: "+err.Error())
		return
	}
	w.render(rw, "index", data, 0)
}

// homeView builds the landing page: the repository grid and the activity rail.
func (w *Web) homeView(r *http.Request, query string) (homeData, error) {
	entries, err := w.visibleRepos(r, query)
	if err != nil {
		return homeData{}, err
	}
	page := w.page(r, w.instanceName())
	page.Query = query
	data := homeData{
		Page:             page,
		OpenRegistration: w.Cfg != nil && w.Cfg.OpenRegistration,
	}

	var (
		events       []activityEvent
		contributors []contributorView
	)
	memo := memoOf(r)
	if w.Index != nil {
		data.Cards = w.repoCards(memo, entries, r)
		events = w.homeEvents(memo, entries)
		if query == "" {
			contributors = w.instanceContributors(memo, entries)
		}
	} else {
		// A Web without an index (a test, or a CLI-shaped Web) builds the cards
		// and the rail from git, as every page used to.
		data.Cards, events = w.repoCardsFromGit(memo, entries, r)
	}
	pinNames := w.pinnedNames(entries)
	for i := range data.Cards {
		if _, ok := pinNames[data.Cards[i].Name]; ok {
			data.Cards[i].Pinned = true
		}
		data.Cards[i].Home = true
		if page.InstanceAdmin && w.Pins != nil {
			data.Cards[i].CanPin = true
			data.Cards[i].CSRF = page.CSRF
			data.Cards[i].Next = "/"
		}
	}
	if query != "" {
		sort.SliceStable(data.Cards, func(i, j int) bool { return data.Cards[i].Name < data.Cards[j].Name })
	} else {
		sortCardsWithPins(data.Cards, pinNames)
		if len(data.Cards) > homeRepoLimit {
			data.Cards = data.Cards[:homeRepoLimit]
		}
		if len(events) > homeEventLimit {
			events = events[:homeEventLimit]
		}
		data.Events = events
		data.Contributors = contributors
	}
	return data, nil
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
func (w *Web) repoCards(memo *requestMemo, entries []index.Entry, r *http.Request) []repoCard {
	type item struct {
		entry           index.Entry
		issues, changes int
		acl             *access.ACL
		site            string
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
		if it.acl != nil && w.siteDeployed(m, it.acl) {
			it.site = w.siteURL(r, e.Name)
		}
		items = append(items, it)
		ids = append(ids, e.ID)
	}
	updated, _ := w.Index.LastEventTimes(ids)
	releases, _ := w.Index.LastReleases(ids)

	cards := make([]repoCard, 0, len(items))
	for _, it := range items {
		e := it.entry
		card := repoCard{
			ID: e.ID, Name: e.Name, Description: e.Description, Branch: e.DefaultBranch,
			Private: true, Site: it.site, OpenIssues: it.issues, OpenChanges: it.changes,
		}
		if e.HeadSHA != "" {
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

// instanceContributors is the landing page's forge-wide contributor list. It
// adds the same counts the repository overview shows across every repository
// the viewer can read, then ranks the accounts once. A repository missing from
// entries is either invisible to this viewer or unreadable, so it contributes
// nothing.
func (w *Web) instanceContributors(memo *requestMemo, entries []index.Entry) []contributorView {
	if w.Index == nil || len(entries) == 0 {
		return nil
	}
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		m, err := w.Repos.Meta(e.Name)
		if err != nil {
			continue
		}
		if err := w.ensureIndex(memo, m); err != nil {
			continue
		}
		ids = append(ids, e.ID)
	}
	sums, err := w.Index.ContributorSummariesFor(ids)
	if err != nil {
		return nil
	}
	return w.rankContributors(sums, homeContributorLimit)
}

// repoCardsFromGit is the fallback for a Web without an index: one pass per
// repository builds the card and its events from git.
func (w *Web) repoCardsFromGit(memo *requestMemo, entries []index.Entry, r *http.Request) ([]repoCard, []activityEvent) {
	cards := make([]repoCard, 0, len(entries))
	var events []activityEvent
	for _, e := range entries {
		m, err := w.repo(memo, e.Name)
		if err != nil {
			continue
		}
		feed := w.repoActivity(memo, m, "", "", "", homeEventLimit)
		card := repoCard{
			ID: e.ID, Name: e.Name, Description: e.Description, Branch: m.DefaultBranch,
			Private: true, LastTag: feed.LastTag,
			OpenIssues: feed.OpenIssues, OpenChanges: feed.OpenChanges,
		}
		if feed.LastCommit != nil {
			if tree, err := m.Git().LsTreeR(feed.LastCommit.SHA); err == nil {
				card.Language, card.LangClass = lang.Top(tree)
			}
		}
		if acl, err := m.ACL(); err == nil {
			card.Private = !acl.Can("", access.Read)
			if w.siteDeployed(m, acl) {
				card.Site = w.siteURL(r, m.Name)
			}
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
			return "/-/activity?" + q
		}
		return "/-/activity"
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

// sortCardsWithPins puts the pinned repositories first in pin order, then sorts
// the rest the way the landing page always has: newest activity first, name as
// the tie breaker. The comparator is total, so pinned cards cannot shuffle
// between requests.
func sortCardsWithPins(cards []repoCard, pins map[string]int) {
	sort.SliceStable(cards, func(i, j int) bool {
		aRank, aPinned := pins[cards[i].Name]
		bRank, bPinned := pins[cards[j].Name]
		if aPinned != bPinned {
			return aPinned
		}
		if aPinned && aRank != bRank {
			return aRank < bRank
		}
		a, b := cards[i].Updated, cards[j].Updated
		if !a.Equal(b) {
			return a.After(b)
		}
		return cards[i].Name < cards[j].Name
	})
}

// pinnedNames maps the visible repositories' names to their pin order. Pins for
// repositories the reader cannot see are absent, so a private repository never
// appears on the landing page and an orphan pin cannot displace a visible card.
func (w *Web) pinnedNames(entries []index.Entry) map[string]int {
	if w.Pins == nil {
		return nil
	}
	ids, err := w.Pins.List()
	if err != nil {
		if w.Logger != nil {
			w.Logger("web: pinned repositories: %v", err)
		}
		return nil
	}
	names := make(map[string]string, len(entries))
	for _, e := range entries {
		names[e.ID] = e.Name
	}
	out := make(map[string]int, len(ids))
	rank := 0
	for _, id := range ids {
		name, ok := names[id]
		if !ok {
			continue
		}
		out[name] = rank
		rank++
	}
	return out
}

// instanceName is what the instance calls itself. The config file names the
// forge; an instance that never set it is "Vole". Every page's document title and
// brand link carry it, and the home page shows it as its heading.
func (w *Web) instanceName() string {
	if w.Cfg != nil {
		if v := strings.TrimSpace(w.Cfg.InstanceName); v != "" {
			return v
		}
	}
	return "Vole"
}

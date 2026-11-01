package web

// The account directory: everyone who has an account here, and what they have
// been working on.
//
// Account names on this instance are public, which is why this page lists them
// and why /u/{name} answers for anybody in the roster. Activity is not public:
// every count beside a name is limited to the repositories the reader may open,
// so a private repository's work contributes nothing to a stranger's view. The
// page says so, once, rather than repeating a caveat on every row.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/index"
)

// peoplePage is how many accounts one page of the directory shows.
const peoplePage = 50

// peopleRow is one account in the directory. The counts are a summary of the same
// events a profile reads, so a row and the page it opens tell the same story.
type peopleRow struct {
	Name    string
	Active  bool
	Joined  time.Time
	Role    string // rendered only for an instance admin
	Summary index.ActorSummary
}

type peopleView struct {
	Page
	Query   string
	Rows    []peopleRow
	Retired []peopleRow
	Pager   pager
	// Total is every account on the instance, or the number that matched a
	// search, so the subtitle can say which question was answered.
	Total    int
	Filtered bool
}

// PeoplePage serves GET /u, the directory of accounts.
func (w *Web) PeoplePage(rw http.ResponseWriter, r *http.Request) {
	if w.Ident == nil {
		w.notFound(rw, r)
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	number, _ := strconv.Atoi(r.URL.Query().Get("page"))

	// All reads the roster once and already orders it active first, then by name:
	// people who are here are found by eye, and a returning reader finds a name
	// where it was last time.
	accounts := w.Ident.All()
	matched := make([]*identity.Account, 0, len(accounts))
	needle := strings.ToLower(query)
	for _, acct := range accounts {
		if needle != "" && !strings.Contains(strings.ToLower(acct.Name), needle) {
			continue
		}
		matched = append(matched, acct)
	}

	p := newPager(len(matched), peoplePage, number, peopleURL(query))
	p.Label = "People pages"
	from, to := p.rows()
	visible := matched[from:to]

	summaries := map[string]index.ActorSummary{}
	if w.Index != nil && len(visible) > 0 {
		names := make([]string, 0, len(visible))
		for _, acct := range visible {
			names = append(names, acct.Name)
		}
		entries, err := w.visibleRepos(r, "")
		if err != nil {
			w.serverError(rw, r, "index unavailable: "+err.Error())
			return
		}
		repoIDs, _ := w.visibleIndexedRepos(memoOf(r), entries)
		if summaries, err = w.Index.ActorSummary(repoIDs, names); err != nil {
			w.serverError(rw, r, "cannot read the directory: "+err.Error())
			return
		}
	}

	page := w.page(r, "People")
	page.NoIndex = true
	view := peopleView{
		Page: page, Query: query, Total: len(matched), Filtered: query != "", Pager: p,
	}
	for _, acct := range visible {
		row := peopleRow{
			Name: acct.Name, Active: acct.Active(), Joined: acct.Created,
			Summary: summaries[acct.Name],
		}
		if page.InstanceAdmin {
			row.Role = acct.Role.String()
		}
		if row.Active {
			view.Rows = append(view.Rows, row)
		} else {
			view.Retired = append(view.Retired, row)
		}
	}
	w.render(rw, "people", view, 0)
}

// peopleURL builds a page link that keeps the search, so paging never silently
// widens what the reader asked for.
func peopleURL(query string) func(int) string {
	return func(n int) string {
		v := url.Values{}
		if query != "" {
			v.Set("q", query)
		}
		if n > 1 {
			v.Set("page", strconv.Itoa(n))
		}
		if q := v.Encode(); q != "" {
			return "/u?" + q
		}
		return "/u"
	}
}

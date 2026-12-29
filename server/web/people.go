package web

// The user directory: everyone who has an account here, and what they have been
// working on.
//
// Account names on this instance are public, which is why this page lists them
// and why /u/{name} answers for anybody in the roster. Activity is not public:
// every count beside a name is limited to the repositories the reader may open,
// so a private repository's work contributes nothing to a stranger's view. The
// page says so, once, rather than repeating a caveat on every row.
//
// The table is read server-side. The search, the status filter, the order and the
// page all live in the URL, so a view can be linked and paging cannot quietly
// change the question. Sorting by a count needs every matched account's summary
// before the page is cut, which is why the index answers for the whole directory
// in one grouped query rather than one lookup per row.

import (
	"cmp"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
)

// peoplePage is how many accounts one page of the directory shows.
const peoplePage = 50

// peopleRow is one account in the table. The counts are the same summary a
// profile reads, so a row and the page it opens tell the same story.
type peopleRow struct {
	Name    string
	Bot     bool
	Active  bool
	Joined  time.Time
	Role    string // rendered only for an instance admin
	Summary index.ActorSummary
}

// peopleColumn is one sortable header. Href orders by this column: it flips the
// direction when the column is already the order, and takes the column's natural
// direction otherwise.
type peopleColumn struct {
	Key     string
	Label   string
	Href    string
	Active  bool
	Desc    bool
	Numeric bool
}

// peopleFilter is one chip above the table: a status the directory can be
// limited to, with the search and the order kept.
type peopleFilter struct {
	Label  string
	Href   string
	Active bool
}

type peopleView struct {
	Page
	Query    string
	Status   string
	Columns  []peopleColumn
	Filters  []peopleFilter
	Rows     []peopleRow
	Pager    pager
	Total    int
	Filtered bool
	// Sort and Dir are what the search form has to carry so a search does not
	// reset the order. They are empty for the default order, which keeps the
	// common URL short.
	Sort          string
	Dir           string
	ShowRole      bool
	HiddenRetired int
	ShowAllHref   string
}

// peopleSort is the order the table is read in.
type peopleSort struct {
	key  string
	desc bool
}

// peopleSortable is every column the directory can be ordered by.
const (
	sortName    = "name"
	sortRepos   = "repos"
	sortIssues  = "issues"
	sortChanges = "changes"
	sortReviews = "reviews"
	sortJoined  = "joined"
)

func parsePeopleSort(key, dir string) peopleSort {
	o := peopleSort{key: sortName}
	switch key {
	case sortName, sortRepos, sortIssues, sortChanges, sortReviews, sortJoined:
		o.key = key
	}
	switch dir {
	case "asc":
		o.desc = false
	case "desc":
		o.desc = true
	default:
		o.desc = peopleSortDescFirst(o.key)
	}
	return o
}

// peopleSortDescFirst is the direction a column takes the first time it is
// chosen: a count is most useful with the largest first, a joining date with the
// newest first, and a name from A to Z.
func peopleSortDescFirst(key string) bool {
	return key != sortName
}

// peopleStatus narrows the table to active or retired accounts. The default is
// active only; "all" includes retired accounts. An unknown value falls back to
// the default rather than erroring, so a stale link still shows something.
func parsePeopleStatus(value string) string {
	switch value {
	case "retired":
		return "retired"
	case "all":
		return "all"
	case "", "active":
		return ""
	}
	return ""
}

// peopleURL builds a directory link. The first page and the default order are
// left out, so the URL a reader copies is the short one.
func peopleURL(query, status string, order peopleSort, page int) string {
	v := url.Values{}
	if query != "" {
		v.Set("q", query)
	}
	if status != "" {
		v.Set("status", status)
	}
	if order.key != sortName || order.desc {
		v.Set("sort", order.key)
		if order.desc {
			v.Set("dir", "desc")
		} else {
			v.Set("dir", "asc")
		}
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	if q := v.Encode(); q != "" {
		return "/-/u?" + q
	}
	return "/-/u"
}

// peopleColumns builds the header row: one column per sortable field, each with
// the link that orders by it.
func peopleColumns(query, status string, order peopleSort) []peopleColumn {
	defs := []struct {
		key     string
		label   string
		numeric bool
	}{
		{sortName, "User", false},
		{sortRepos, "Repositories", true},
		{sortIssues, "Issues", true},
		{sortChanges, "Changes", true},
		{sortReviews, "Reviews", true},
		{sortJoined, "Joined", false},
	}
	cols := make([]peopleColumn, 0, len(defs))
	for _, d := range defs {
		next := order
		if order.key == d.key {
			next.desc = !order.desc
		} else {
			next.key = d.key
			next.desc = peopleSortDescFirst(d.key)
		}
		cols = append(cols, peopleColumn{
			Key: d.key, Label: d.label, Numeric: d.numeric,
			Href:   peopleURL(query, status, next, 1),
			Active: order.key == d.key, Desc: order.desc,
		})
	}
	return cols
}

// peopleFilters builds the status chips, each keeping the search and the order.
func peopleFilters(query string, order peopleSort, status string) []peopleFilter {
	defs := []struct{ value, label string }{
		{"", "Active"},
		{"all", "All accounts"},
		{"retired", "No longer active"},
	}
	out := make([]peopleFilter, 0, len(defs))
	for _, d := range defs {
		out = append(out, peopleFilter{
			Label:  d.label,
			Href:   peopleURL(query, d.value, order, 1),
			Active: d.value == status,
		})
	}
	return out
}

// PeoplePage serves GET /u, the directory of accounts.
func (w *Web) PeoplePage(rw http.ResponseWriter, r *http.Request) {
	if w.Ident == nil {
		w.notFound(rw, r)
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	status := parsePeopleStatus(r.URL.Query().Get("status"))
	order := parsePeopleSort(r.URL.Query().Get("sort"), r.URL.Query().Get("dir"))
	number, _ := strconv.Atoi(r.URL.Query().Get("page"))

	// All reads the roster once. The filter and the order are applied here rather
	// than in a store because the roster is already in memory as a snapshot.
	accounts := w.Ident.All()
	needle := strings.ToLower(query)
	matched := make([]*identity.Account, 0, len(accounts))
	hiddenRetired := 0
	for _, acct := range accounts {
		inSearch := needle == "" || strings.Contains(strings.ToLower(acct.Name), needle)
		switch status {
		case "all":
		case "retired":
			if acct.Active() {
				continue
			}
		default:
			if !acct.Active() {
				if inSearch {
					hiddenRetired++
				}
				continue
			}
		}
		if !inSearch {
			continue
		}
		matched = append(matched, acct)
	}

	// The counts are read for every matched account, not only the visible page:
	// the order can be by a count, and a page cannot be sorted by numbers the row
	// does not have.
	summaries := map[string]index.ActorSummary{}
	if w.Index != nil && len(matched) > 0 {
		entries, err := w.visibleRepos(r, "")
		if err != nil {
			w.serverError(rw, r, "index unavailable: "+err.Error())
			return
		}
		repoIDs, _ := w.visibleIndexedRepos(memoOf(r), entries)
		if summaries, err = w.Index.ActorSummaries(repoIDs); err != nil {
			w.serverError(rw, r, "cannot read the directory: "+err.Error())
			return
		}
	}

	page := w.page(r, "Users")
	page.NoIndex = true
	rows := make([]peopleRow, 0, len(matched))
	for _, acct := range matched {
		row := peopleRow{
			Name: acct.Name, Bot: acct.Bot(), Active: acct.Active(), Joined: acct.Created,
			Summary: summaries[acct.Name],
		}
		if page.InstanceAdmin {
			row.Role = acct.Role.String()
		}
		rows = append(rows, row)
	}
	sortPeople(rows, order)

	p := newPager(len(rows), peoplePage, number, func(n int) string {
		return peopleURL(query, status, order, n)
	})
	p.Label = "User pages"
	from, to := p.rows()

	view := peopleView{
		Page: page, Query: query, Status: status, Pager: p,
		Total: len(rows), Filtered: query != "" || status != "",
		Columns: peopleColumns(query, status, order),
		Filters: peopleFilters(query, order, status),
		Rows:    rows[from:to], ShowRole: page.InstanceAdmin,
		HiddenRetired: hiddenRetired,
		ShowAllHref:   peopleURL(query, "all", order, 1),
	}
	if order.key != sortName || order.desc {
		view.Sort = order.key
		view.Dir = "asc"
		if order.desc {
			view.Dir = "desc"
		}
	}
	w.render(rw, "people", view, 0)
}

// sortPeople orders the rows. Equal values fall back to the name, so the table
// does not shuffle between requests that ask the same question.
func sortPeople(rows []peopleRow, order peopleSort) {
	sort.SliceStable(rows, func(i, j int) bool {
		c := comparePeople(order.key, rows[i], rows[j])
		if c == 0 {
			return rows[i].Name < rows[j].Name
		}
		if order.desc {
			return c > 0
		}
		return c < 0
	})
}

func comparePeople(key string, a, b peopleRow) int {
	switch key {
	case sortRepos:
		return cmp.Compare(a.Summary.Repos, b.Summary.Repos)
	case sortIssues:
		return cmp.Compare(a.Summary.Issues, b.Summary.Issues)
	case sortChanges:
		return cmp.Compare(a.Summary.Changes, b.Summary.Changes)
	case sortReviews:
		return cmp.Compare(a.Summary.Reviews, b.Summary.Reviews)
	case sortJoined:
		return a.Joined.Compare(b.Joined)
	}
	return strings.Compare(a.Name, b.Name)
}

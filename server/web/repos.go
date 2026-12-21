package web

// The repository directory: every repository the viewer may read, one page at
// a time and searchable by name. The landing page shows a short list of the
// same cards; this page is the complete list, with the admin pin control beside
// each repository.
//
// Visibility is the same read rule as every other page. A private repository the
// viewer cannot read is absent here exactly as it is absent from the landing
// page and the command palette.

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// reposPage is how many repository cards one page of the directory shows.
const reposPage = 25

type reposView struct {
	Page
	Query    string
	Cards    []repoCard
	Pager    pager
	Total    int
	Filtered bool
}

// reposURL builds a directory link, keeping the search so paging never widens
// the question. The first page and an empty query leave the URL bare.
func reposURL(query string) func(int) string {
	return func(n int) string {
		v := url.Values{}
		if query != "" {
			v.Set("q", query)
		}
		if n > 1 {
			v.Set("page", strconv.Itoa(n))
		}
		if q := v.Encode(); q != "" {
			return "/-/repos?" + q
		}
		return "/-/repos"
	}
}

// ReposPage serves GET /-/repos: the searchable, paginated repository list.
func (w *Web) ReposPage(rw http.ResponseWriter, r *http.Request) {
	if w.Index == nil {
		w.serverError(rw, r, "the repository list is unavailable right now")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	number, _ := strconv.Atoi(r.URL.Query().Get("page"))
	entries, err := w.visibleRepos(r, query)
	if err != nil {
		w.serverError(rw, r, "index unavailable: "+err.Error())
		return
	}
	p := newPager(len(entries), reposPage, number, reposURL(query))
	p.Label = "Repository pages"
	from, to := p.rows()

	var cards []repoCard
	if from < to {
		cards = w.repoCards(memoOf(r), entries[from:to], r)
	}
	pinned := w.pinnedNames(entries)
	page := w.page(r, "Repositories")
	for i := range cards {
		if _, ok := pinned[cards[i].Name]; ok {
			cards[i].Pinned = true
		}
		if page.InstanceAdmin && w.Pins != nil {
			cards[i].CanPin = true
			cards[i].CSRF = page.CSRF
			cards[i].Next = reposURL(query)(p.Page)
		}
	}
	w.render(rw, "repos", reposView{
		Page: page, Query: query, Cards: cards, Pager: p,
		Total: len(entries), Filtered: query != "",
	}, 0)
}

package web

// Universal search: one page over issues, change requests and the discussion on
// both. The rows are derived from the metadata branch by forge/index, so the
// query itself is a database read; this file refreshes the repositories it may
// see and decides which of them the viewer may see at all, which is the rule no
// index can make for itself.

import (
	"html"
	"html/template"
	"net/http"
	"strings"

	"github.com/rodent-software/vole/forge/index"
)

// searchLimit bounds one result page. Search is a way to find the page you
// meant, not a way to export the repository; a term that matches everything
// stops at a screenful and says so.
const searchLimit = 30

type searchResultView struct {
	KindLabel string
	Repo      string
	URL       string
	Title     string
	Author    string
	Number    int
	Snippet   template.HTML
}

// Search answers GET /search. Anonymous readers see exactly the repositories
// they could open, so a private repository's titles never appear in a result.
func (w *Web) Search(rw http.ResponseWriter, r *http.Request) {
	if w.Index == nil {
		w.serverError(rw, r, "search is unavailable right now")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	visible, ids := w.searchableRepos(r)
	names := make(map[string]string, len(visible))
	for _, e := range visible {
		names[e.ID] = e.Name
	}

	var results []searchResultView
	if query != "" {
		list, err := w.Index.Search(ids, query, searchLimit)
		if err != nil {
			w.serverError(rw, r, "cannot search: "+err.Error())
			return
		}
		for _, res := range list {
			name := names[res.RepoID]
			results = append(results, searchResultView{
				KindLabel: searchKindLabel(res.Kind),
				Repo:      name,
				URL:       searchResultURL(name, res),
				Title:     res.Title,
				Author:    res.Author,
				Number:    res.Number,
				Snippet:   searchSnippet(res.Body),
			})
		}
	}
	w.render(rw, "search", struct {
		Page
		Query   string
		Results []searchResultView
		Limited bool
	}{w.page(r, "Search"), query, results, len(results) == searchLimit}, 0)
}

// searchableRepos returns the repositories the viewer may read, with their rows
// refreshed. A search can reach a repository nobody has opened since the last
// push, so freshness cannot depend on a page having been visited: the refresh
// runs here for the repositories the query is allowed to see.
func (w *Web) searchableRepos(r *http.Request) ([]index.Entry, []string) {
	if w.Repos == nil {
		return nil, nil
	}
	entries, err := w.Index.List()
	if err != nil {
		return nil, nil
	}
	memo := memoOf(r)
	visible := make([]index.Entry, 0, len(entries))
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		// Meta rather than Open: the refresh needs the repository's directory,
		// not its HEAD branch, so one git process per visible repository is not
		// spent on a fact the index already has.
		m, err := w.Repos.Meta(e.Name)
		if err != nil || !w.canRead(r, m) {
			continue
		}
		if err := w.ensureIndex(memo, m); err != nil {
			// A repository whose metadata cannot be read is left out rather than
			// searched from rows that may disagree with the branch.
			if w.Logger != nil {
				w.Logger("web: search index for %s: %v", e.Name, err)
			}
			continue
		}
		visible = append(visible, e)
		ids = append(ids, e.ID)
	}
	return visible, ids
}

func searchKindLabel(kind string) string {
	switch kind {
	case index.KindIssue:
		return "Issue"
	case index.KindRequest:
		return "Change"
	case index.KindIssueComment:
		return "Comment on an issue"
	case index.KindRequestComment:
		return "Comment on a change"
	}
	return "Result"
}

// searchResultURL is the page a result names, with the comment fragment when the
// result is a comment.
func searchResultURL(repoName string, res index.SearchResult) string {
	base := "/r/" + repoName
	switch res.Kind {
	case index.KindIssue:
		return base + "/issues/" + res.ID
	case index.KindRequest:
		return base + "/requests/" + res.ID
	case index.KindIssueComment:
		return base + "/issues/" + res.ParentID + "#c-" + res.ID
	case index.KindRequestComment:
		return base + "/requests/" + res.ParentID + "#c-" + res.ID
	}
	return base
}

// searchSnippet renders FTS5's highlighted excerpt. The markers are control
// characters so they cannot collide with text a person wrote; everything else is
// escaped before they become tags.
func searchSnippet(s string) template.HTML {
	if s == "" {
		return ""
	}
	s = html.EscapeString(s)
	s = strings.ReplaceAll(s, "\x01", "<mark>")
	s = strings.ReplaceAll(s, "\x02", "</mark>")
	return template.HTML(s)
}

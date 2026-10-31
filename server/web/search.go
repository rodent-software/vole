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
	"net/url"
	"strings"

	"github.com/rodent-software/vole/forge/index"
)

// searchLimit bounds one result page. Search is a way to find the page you
// meant, not a way to export the repository; a term that matches everything
// stops at a screenful and says so.
const searchLimit = 30

// paletteLimit is what the command palette shows without becoming a list. Its
// last row links to the full /search page for the same query.
const paletteLimit = 8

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
	results, err := w.searchResults(r, query, searchLimit)
	if err != nil {
		w.serverError(rw, r, "cannot search: "+err.Error())
		return
	}
	w.render(rw, "search", struct {
		Page
		Query   string
		Results []searchResultView
		Limited bool
	}{w.page(r, "Search"), query, results, len(results) == searchLimit}, 0)
}

// searchPaletteData is one answer to the command palette. Message is set when
// search is unavailable, so the fragment always has something to say; an empty
// Query with no Message means the reader has not typed yet.
type searchPaletteData struct {
	Query   string
	Results []searchResultView
	Message string
}

// SearchPalette answers GET /search/palette: the command palette's short result
// list. It asks the same question as /search and applies the same visibility
// rule, so a private repository's titles cannot enter the palette by a different
// door. Only the number of rows and the chrome differ.
func (w *Web) SearchPalette(rw http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	// Opening the fragment URL directly is a reader asking for search, not a
	// request from the dialog; send them to the page that carries the chrome.
	if !htmxRequest(r) {
		target := "/search"
		if query != "" {
			target += "?q=" + url.QueryEscape(query)
		}
		http.Redirect(rw, r, target, http.StatusFound)
		return
	}

	data := searchPaletteData{Query: query}
	switch {
	case w.Index == nil:
		data.Message = "Search is unavailable right now."
	case query != "":
		results, err := w.searchResults(r, query, paletteLimit)
		if err != nil {
			if w.Logger != nil {
				w.Logger("web: palette search: %v", err)
			}
			data.Message = "Search is unavailable right now."
		}
		data.Results = results
	}
	w.render(rw, "palette_results", data, 0)
}

// searchResults turns a query into rows a template can link. The index answers
// the text and number match; this function only drops repositories the viewer
// cannot open and resolves the display name. w.Index must be non-nil; both
// callers check before asking.
func (w *Web) searchResults(r *http.Request, query string, limit int) ([]searchResultView, error) {
	if query == "" {
		return nil, nil
	}
	visible, ids := w.searchableRepos(r)
	names := make(map[string]string, len(visible))
	for _, e := range visible {
		names[e.ID] = e.Name
	}
	list, err := w.Index.Search(ids, query, limit)
	if err != nil {
		return nil, err
	}
	results := make([]searchResultView, 0, len(list))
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
	return results, nil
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

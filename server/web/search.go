package web

// Universal search: the command palette over issues, change requests and the
// discussion on both. The rows are derived from the metadata branch by
// forge/index, so the query itself is a database read; this file refreshes the
// repositories it may see and decides which of them the viewer may see at all,
// which is the rule no index can make for itself.

import (
	"html"
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"rodent.software/vole/forge/index"
)

// searchLimit bounds one palette answer. Search is a way to find the page you
// meant, not a way to export the repository; a term that matches everything
// stops at a screenful and says so.
const searchLimit = 30

type searchResultView struct {
	Group     string
	KindLabel string
	Repo      string
	URL       string
	Title     string
	Number    int
	Snippet   template.HTML
}

// searchPaletteData is one answer to the command palette. Message is set when
// search is unavailable, so the fragment always has something to say; an empty
// Query with no Message means the reader has not typed yet. Limited says the
// query matched more rows than the palette shows.
type searchPaletteData struct {
	Query   string
	Results []searchResultView
	Message string
	Limited bool
}

// SearchPalette answers GET /search/palette: the command palette's result list.
// Anonymous readers see exactly the repositories they could open, so a private
// repository's titles never appear in a result.
func (w *Web) SearchPalette(rw http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	// Opening the fragment URL directly is a reader asking for search, not a
	// request from the dialog; the palette belongs to the shell it sits in.
	if !htmxRequest(r) {
		http.Redirect(rw, r, "/", http.StatusFound)
		return
	}

	data := searchPaletteData{Query: query}
	switch {
	case w.Index == nil:
		data.Message = "Search is unavailable right now."
	case query != "":
		results, err := w.searchResults(r, query, searchLimit)
		if err != nil {
			if w.Logger != nil {
				w.Logger("web: palette search: %v", err)
			}
			data.Message = "Search is unavailable right now."
		}
		data.Results = results
		data.Limited = len(results) == searchLimit
	}
	w.render(rw, "palette_results", data, 0)
}

// searchResults turns a query into rows a template can link. The index answers
// the text and number match; this function only drops repositories the viewer
// cannot open and resolves the display name. w.Index must be non-nil; the caller
// checks before asking.
func (w *Web) searchResults(r *http.Request, query string, limit int) ([]searchResultView, error) {
	if query == "" {
		return nil, nil
	}
	visible, ids := w.searchableRepos(r)
	names := make(map[string]string, len(visible))
	for _, e := range visible {
		names[e.ID] = e.Name
	}
	needle := strings.ToLower(query)
	results := make([]searchResultView, 0, limit)

	// Repositories and accounts are read from the visible set and roster, then
	// release tags from the index. The issue/change search fills the remaining
	// rows, so a repository or account named by the query is never buried under
	// a screenful of text matches.
	for _, e := range visible {
		if strings.Contains(strings.ToLower(e.Name), needle) ||
			strings.Contains(strings.ToLower(e.Description), needle) {
			results = append(results, searchResultView{
				Group: "Repositories", KindLabel: "Repository", Title: e.Name, URL: "/" + e.Name,
			})
		}
	}
	if w.Ident != nil {
		for _, a := range w.Ident.All() {
			if !strings.Contains(strings.ToLower(a.Name), needle) {
				continue
			}
			label := "Account"
			if a.Bot() {
				label = "Bot account"
			} else if !a.Active() {
				label = "Retired account"
			}
			results = append(results, searchResultView{
				Group: "Accounts", KindLabel: label, Title: a.Name,
				URL: "/-/u/" + url.PathEscape(a.Name),
			})
		}
	}
	for _, e := range visible {
		tags, err := w.Index.Tags(e.ID, 0)
		if err != nil {
			return nil, err
		}
		for _, tag := range tags {
			if !strings.Contains(strings.ToLower(tag.Name), needle) &&
				!strings.Contains(strings.ToLower(tag.Subject), needle) {
				continue
			}
			results = append(results, searchResultView{
				Group: "Releases", KindLabel: "Release", Repo: e.Name,
				Title: tag.Name, URL: "/" + e.Name + "/releases/" + url.PathEscape(tag.Name),
			})
		}
	}
	list, err := w.Index.Search(ids, query, limit)
	if err != nil {
		return nil, err
	}
	for _, res := range list {
		name := names[res.RepoID]
		results = append(results, searchResultView{
			Group: "Issues and changes", KindLabel: searchKindLabel(res.Kind),
			Repo: name, URL: searchResultURL(name, res), Title: res.Title,
			Number: res.Number, Snippet: searchSnippet(res.Body),
		})
	}
	if len(results) > limit {
		results = results[:limit]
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
	base := "/" + repoName
	switch res.Kind {
	case index.KindIssue:
		return base + "/issues/" + res.ID
	case index.KindRequest:
		return base + "/changes/" + res.ID
	case index.KindIssueComment:
		return base + "/issues/" + res.ParentID + "#c-" + res.ID
	case index.KindRequestComment:
		return base + "/changes/" + res.ParentID + "#c-" + res.ID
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

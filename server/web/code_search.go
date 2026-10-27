package web

// Code search at one ref. Content matching is delegated to git grep with fixed
// strings: there is no second index to go stale, and a user's query is data
// rather than a regular expression.

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	codeSearchBytes = 256 << 10
	codeSearchHits  = 200
	codeSearchFiles = 50
)

type codeHitLine struct {
	Line int
	Text string
}

type codeHitGroup struct {
	Path  string
	Lines []codeHitLine
}

type codeSearchView struct {
	Page
	Name      string
	Ref       string
	Commit    string
	Query     string
	FileHits  []string
	Groups    []codeHitGroup
	Hits      int
	Truncated bool
	Error     string
}

func (w *Web) CodeSearch(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	if ref == "" {
		ref = m.DefaultBranch
	}
	commit, _ := m.Git().RevParse(ref)
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	view := codeSearchView{
		Page: w.page(r, m.Name+" · code search"), Name: m.Name,
		Ref: ref, Commit: commit, Query: query,
	}
	if query == "" || commit == "" {
		w.render(rw, "code_search", view, 0)
		return
	}
	if utf8.RuneCountInString(query) > 200 {
		view.Error = "Search is limited to 200 characters."
		w.render(rw, "code_search", view, http.StatusBadRequest)
		return
	}

	release, ok := w.gitSlot(rw, r)
	if !ok {
		return
	}
	defer release()
	g, cancel := gitRepo(r, m)
	defer cancel()
	needle := strings.ToLower(query)
	if entries, err := g.LsTreeR(commit); err == nil {
		for _, e := range entries {
			if e.Type != "blob" || !strings.Contains(strings.ToLower(e.Name), needle) {
				continue
			}
			view.FileHits = append(view.FileHits, e.Name)
			if len(view.FileHits) == codeSearchFiles {
				view.Truncated = true
				break
			}
		}
	}

	raw, cut, err := g.Grep(commit, query, codeSearchBytes)
	if err != nil {
		w.serverError(rw, r, "code search failed: "+err.Error())
		return
	}
	view.Truncated = view.Truncated || cut
	byPath := map[string]int{}
	for _, line := range strings.Split(string(raw), "\n") {
		// git grep prefixes every record with the tree-ish it searched; strip
		// that when present, and accept the short form too.
		parts := strings.SplitN(line, ":", 4)
		if len(parts) == 4 && parts[0] == commit {
			parts = parts[1:]
		}
		if len(parts) != 3 {
			continue
		}
		n, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		group, ok := byPath[parts[0]]
		if !ok {
			group = len(view.Groups)
			byPath[parts[0]] = group
			view.Groups = append(view.Groups, codeHitGroup{Path: parts[0]})
		}
		view.Groups[group].Lines = append(view.Groups[group].Lines, codeHitLine{Line: n, Text: parts[2]})
		view.Hits++
		if view.Hits == codeSearchHits {
			view.Truncated = true
			break
		}
	}
	w.render(rw, "code_search", view, 0)
}

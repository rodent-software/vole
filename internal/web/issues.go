package web

import (
	"bytes"
	"html/template"
	"net/http"
	"sort"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"

	"github.com/rodent-software/vole/internal/index"
	"github.com/rodent-software/vole/internal/issues"
)

var (
	markdown  = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Typographer))
	sanitizer = bluemonday.UGCPolicy()
)

// renderMarkdown converts untrusted commit content into HTML that is safe to put
// in a page. Issues are authored by pushes, so this is the boundary where a
// <script> tag stops being text.
func renderMarkdown(src string) template.HTML {
	var buf bytes.Buffer
	if err := markdown.Convert([]byte(src), &buf); err != nil {
		return template.HTML(template.HTMLEscapeString(src))
	}
	return template.HTML(sanitizer.SanitizeBytes(buf.Bytes()))
}

// Issues lists a repo's issues from the index, refreshing it if the issues branch
// moved since it was last read.
func (w *Web) Issues(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if err := w.Index.EnsureIssues(m); err != nil {
		http.Error(rw, "issue index unavailable: "+err.Error(), http.StatusInternalServerError)
		return
	}
	rows, err := w.Index.Issues(m.ID)
	if err != nil {
		http.Error(rw, err.Error(), http.StatusInternalServerError)
		return
	}
	// Open first, then newest first within each state.
	sort.SliceStable(rows, func(i, j int) bool {
		if (rows[i].State == "open") != (rows[j].State == "open") {
			return rows[i].State == "open"
		}
		return rows[i].ID > rows[j].ID
	})
	openCount := 0
	for _, row := range rows {
		if row.State == "open" {
			openCount++
		}
	}
	w.render(rw, "issues", struct {
		Page
		Name      string
		Issues    []index.IssueRow
		OpenCount int
		Total     int
	}{w.base(m.Name + " · issues"), m.Name, rows, openCount, len(rows)}, 0)
}

// IssueView renders one issue and its thread. The issue is read from git rather
// than the index, so bodies are never stale relative to the branch.
func (w *Web) IssueView(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !issues.ValidULID(id) {
		http.NotFound(rw, r)
		return
	}
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	type rendered struct {
		issues.Comment
		Body template.HTML
	}
	comments := make([]rendered, 0, len(iss.Comments))
	for _, c := range iss.Comments {
		comments = append(comments, rendered{Comment: c, Body: renderMarkdown(c.Body)})
	}
	w.render(rw, "issue", struct {
		Page
		Name        string
		Issue       *issues.Issue
		Description template.HTML
		Comments    []rendered
		Labels      string
	}{w.base(m.Name + " · " + iss.Title), m.Name, iss, renderMarkdown(iss.Description), comments,
		strings.Join(iss.Labels, ", ")}, 0)
}

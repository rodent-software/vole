package web

import (
	"bytes"
	"html/template"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"

	"github.com/rodent-software/vole/core/git"
	voleid "github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

var (
	markdown  = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Typographer))
	sanitizer = bluemonday.UGCPolicy()
	xrefRE    = regexp.MustCompile(`#([0-9A-HJKMNP-TV-Z]{26})\b`)
)

// renderMarkdown converts untrusted commit content into HTML that is safe to put
// in a page. Issues are authored by pushes, so this is the boundary where a
// <script> tag stops being text.
//
// `#<ulid>` becomes a link to the issue. That is done on the markdown source
// rather than on the HTML, and fenced code blocks are skipped so a reference
// inside a code sample stays literal.
func (w *Web) renderMarkdown(repoName, src string) template.HTML {
	src = linkCrossReferences(repoName, src)
	var buf bytes.Buffer
	if err := markdown.Convert([]byte(src), &buf); err != nil {
		return template.HTML(template.HTMLEscapeString(src))
	}
	return template.HTML(sanitizer.SanitizeBytes(buf.Bytes()))
}

func linkCrossReferences(repoName, src string) string {
	var out strings.Builder
	inFence := false
	for _, line := range strings.SplitAfter(src, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			out.WriteString(line)
			continue
		}
		if inFence {
			out.WriteString(line)
			continue
		}
		out.WriteString(xrefRE.ReplaceAllStringFunc(line, func(m string) string {
			id := strings.TrimPrefix(m, "#")
			return "[#" + id + "](/r/" + repoName + "/issues/" + id + ")"
		}))
	}
	return out.String()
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
	filter := index.Filter{
		State:    strings.TrimSpace(r.URL.Query().Get("state")),
		Label:    strings.TrimSpace(r.URL.Query().Get("label")),
		Assignee: strings.TrimSpace(r.URL.Query().Get("assignee")),
		Query:    strings.TrimSpace(r.URL.Query().Get("q")),
	}
	rows, err := w.Index.Issues(m.ID, filter)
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
	labels, err := w.Index.Labels(m.ID)
	if err != nil {
		labels = nil
	}
	assignees, err := w.Index.Assignees(m.ID)
	if err != nil {
		assignees = nil
	}
	total, _ := w.Index.IssueCount(m.ID)
	open := 0
	for _, row := range rows {
		if row.State == "open" {
			open++
		}
	}
	acl, _ := m.ACL()
	w.render(rw, "issues", struct {
		Page
		Name       string
		Issues     []index.IssueRow
		Labels     []string
		Assignees  []string
		Filter     index.Filter
		Total      int
		Open       int
		Filtered   bool
		CanDiscuss bool
	}{
		Page:       w.page(r, m.Name+" · issues"),
		Name:       m.Name,
		Issues:     rows,
		Labels:     labels,
		Assignees:  assignees,
		Filter:     filter,
		Total:      total,
		Open:       open,
		Filtered:   filter.State != "" || filter.Label != "" || filter.Assignee != "" || filter.Query != "",
		CanDiscuss: acl != nil && w.canDiscuss(r, acl),
	}, 0)
}

// IssueView renders one issue and its thread. The issue is read from git rather
// than the index, so bodies are never stale relative to the branch.
func (w *Web) IssueView(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if !voleid.Valid(id) {
		http.NotFound(rw, r)
		return
	}
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	type rendered struct {
		metadata.Comment
		Body template.HTML
	}
	comments := make([]rendered, 0, len(iss.Comments))
	for _, c := range iss.Comments {
		comments = append(comments, rendered{Comment: c, Body: w.renderMarkdown(m.Name, c.Body)})
	}
	acl, _ := m.ACL()
	w.render(rw, "issue", struct {
		Page
		Name        string
		Issue       *metadata.Issue
		Description template.HTML
		Comments    []rendered
		Labels      string
		Backlinks   []git.Commit
		CanDiscuss  bool
	}{
		Page:        w.page(r, m.Name+" · "+iss.Title),
		Name:        m.Name,
		Issue:       iss,
		Description: w.renderMarkdown(m.Name, iss.Description),
		Comments:    comments,
		Labels:      strings.Join(iss.Labels, ", "),
		Backlinks:   w.backlinks(m, iss.ID),
		CanDiscuss:  acl != nil && w.canDiscuss(r, acl),
	}, 0)
}

// backlinks finds commits whose message mentions the issue. git does the search,
// so there is no second index to keep in sync.
func (w *Web) backlinks(m *repo.Meta, id string) []git.Commit {
	if m.DefaultBranch == "" {
		return nil
	}
	commits, err := m.Git().LogGrep(m.DefaultBranch, id, 10)
	if err != nil {
		return nil
	}
	return commits
}

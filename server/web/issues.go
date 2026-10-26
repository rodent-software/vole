package web

import (
	"bytes"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"

	"github.com/rodent-software/vole/core/git"
	voleid "github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/forge/access"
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
		w.serverError(rw, r, "issue index unavailable: "+err.Error())
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "closed" && state != "all" {
		state = "open"
	}
	filter := index.Filter{
		State:    state,
		Label:    strings.TrimSpace(r.URL.Query().Get("label")),
		Assignee: strings.TrimSpace(r.URL.Query().Get("assignee")),
		Query:    strings.TrimSpace(r.URL.Query().Get("q")),
	}
	// Counts describe the whole repository, not the filtered page: an "open"
	// badge that changes when you search would be a lie.
	all, err := w.Index.Issues(m.ID, index.Filter{})
	if err != nil {
		w.serverError(rw, r, "cannot read issues: "+err.Error())
		return
	}
	open := 0
	for _, row := range all {
		if row.State == "open" {
			open++
		}
	}
	rows, err := w.Index.Issues(m.ID, filter)
	if err != nil {
		w.serverError(rw, r, "cannot read issues: "+err.Error())
		return
	}
	// Open first, then newest first within each state.
	sort.SliceStable(rows, func(i, j int) bool {
		if (rows[i].State == "open") != (rows[j].State == "open") {
			return rows[i].State == "open"
		}
		return rows[i].ID > rows[j].ID
	})
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pg := newPager(len(rows), 25, page, func(n int) string {
		return issueListURL(m.Name, state, filter.Query, filter.Label, filter.Assignee, n)
	})
	if pg.Total > 0 {
		rows = rows[(pg.Page-1)*25 : pg.To]
	}
	labels, err := w.Index.Labels(m.ID)
	if err != nil {
		labels = nil
	}
	assignees, err := w.Index.Assignees(m.ID)
	if err != nil {
		assignees = nil
	}
	acl, _ := m.ACL()
	view := struct {
		Page
		Name       string
		Issues     []index.IssueRow
		Labels     []string
		Assignees  []string
		Filter     index.Filter
		State      string
		Total      int
		Open       int
		Closed     int
		Filtered   bool
		CanDiscuss bool
		Pager      pager
	}{
		Page:       w.page(r, m.Name+" · issues"),
		Name:       m.Name,
		Issues:     rows,
		Labels:     labels,
		Assignees:  assignees,
		Filter:     filter,
		State:      state,
		Total:      len(all),
		Open:       open,
		Closed:     len(all) - open,
		Filtered:   filter.Label != "" || filter.Assignee != "" || filter.Query != "" || (state != "open" && len(all) > 0),
		CanDiscuss: acl != nil && w.canDiscuss(r, acl),
		Pager:      pg,
	}
	if htmxRequest(r) {
		w.render(rw, "issue_list", view, 0)
		return
	}
	w.render(rw, "issues", view, 0)
}

func issueListURL(name, state, query, label, assignee string, page int) string {
	v := url.Values{}
	if state != "" {
		v.Set("state", state)
	}
	if query != "" {
		v.Set("q", query)
	}
	if label != "" {
		v.Set("label", label)
	}
	if assignee != "" {
		v.Set("assignee", assignee)
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	return "/r/" + name + "/issues?" + v.Encode()
}

// issueCommentView is a comment with its body already rendered through the
// markdown boundary.
type issueCommentView struct {
	metadata.Comment
	Body    template.HTML
	Replies []issueCommentView
	// ReplyToName names the account this comment answers. ReplyToDeleted marks a
	// parent that is a tombstone, so the UI can say so instead of showing no one.
	ReplyToName    string
	ReplyToDeleted bool
	CanReply       bool
	CanEdit        bool
	CanDelete      bool
	Source         string
	CSRF           string
	EditURL        string
	DeleteURL      string
}

// issueSidebarView is the data every sidebar fragment needs. Keeping it one
// type is what lets a fragment replace one section after an HTMX write without
// rebuilding the whole page.
type issueSidebarView struct {
	Page
	Name             string
	Issue            *metadata.Issue
	CanClose         bool
	CanDiscuss       bool
	CanEditLabels    bool
	CanEditAssignees bool
	AllLabels        []string
	Assignable       []string
	Error            string
}

// issuePageView is the full issue page: the sidebar plus the conversation.
type issuePageView struct {
	issueSidebarView
	Description template.HTML
	Comments    []issueCommentView
	Backlinks   []git.Commit
	ThreadError string
}

func (w *Web) issueSidebar(r *http.Request, m *repo.Meta, iss *metadata.Issue, title, errMsg string) issueSidebarView {
	acl, _ := m.ACL()
	pr := w.principal(r)
	canManage := pr != nil && acl != nil && (acl.CanTriage(pr.account.Name) || iss.Author == pr.account.Name)
	_ = w.Index.EnsureIssues(m)
	labels, _ := w.Index.Labels(m.ID)
	assignable := mergeNames(w.assignableAccounts(m), iss.Assignees)
	return issueSidebarView{
		Page:             w.page(r, title),
		Name:             m.Name,
		Issue:            iss,
		CanClose:         canManage,
		CanDiscuss:       acl != nil && w.canDiscuss(r, acl),
		CanEditLabels:    canManage,
		CanEditAssignees: canManage,
		AllLabels:        labels,
		Assignable:       assignable,
		Error:            errMsg,
	}
}

type issueThreadView struct {
	Page
	Name        string
	Issue       *metadata.Issue
	Comments    []issueCommentView
	CanDiscuss  bool
	ThreadError string
}

func (w *Web) issueComments(m *repo.Meta, iss *metadata.Issue) []issueCommentView {
	comments := make([]issueCommentView, 0, len(iss.Comments))
	for _, c := range iss.Comments {
		comments = append(comments, issueCommentView{Comment: c, Body: w.renderMarkdown(m.Name, c.Body), Source: c.Body})
	}
	return threadIssueComments(comments)
}

// threadIssueComments puts every descendant under its top-level root. The
// metadata allows a reply to any comment; the page still shows one level. Missing
// parents become tombstones, so replies to a deleted comment keep their thread.
func threadIssueComments(comments []issueCommentView) []issueCommentView {
	nodes := make(map[string]issueCommentView, len(comments))
	for _, c := range comments {
		nodes[c.ID] = c
	}
	for _, c := range comments {
		if c.ReplyTo != "" {
			if _, ok := nodes[c.ReplyTo]; !ok {
				nodes[c.ReplyTo] = issueCommentView{Comment: metadata.Comment{ID: c.ReplyTo, Deleted: true}}
			}
		}
	}
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	children := make(map[string][]string, len(nodes))
	var roots []string
	for _, id := range ids {
		c := nodes[id]
		if c.ReplyTo == "" || c.ReplyTo == id {
			roots = append(roots, id)
			continue
		}
		if _, ok := nodes[c.ReplyTo]; ok {
			children[c.ReplyTo] = append(children[c.ReplyTo], id)
		} else {
			roots = append(roots, id)
		}
	}
	out := make([]issueCommentView, 0, len(roots))
	for _, id := range roots {
		root := nodes[id]
		seen := map[string]bool{id: true}
		var replies []string
		var walk func(string)
		walk = func(parent string) {
			for _, child := range children[parent] {
				if seen[child] {
					continue
				}
				seen[child] = true
				replies = append(replies, child)
				walk(child)
			}
		}
		walk(id)
		sort.Strings(replies)
		for _, rid := range replies {
			reply := nodes[rid]
			if parent, ok := nodes[reply.ReplyTo]; ok {
				reply.ReplyToName = parent.Author
				reply.ReplyToDeleted = parent.Deleted
			}
			root.Replies = append(root.Replies, reply)
		}
		out = append(out, root)
	}
	return out
}

func (w *Web) issueThread(r *http.Request, m *repo.Meta, iss *metadata.Issue, errMsg string) issueThreadView {
	acl, _ := m.ACL()
	canDiscuss := acl != nil && w.canDiscuss(r, acl)
	comments := w.issueComments(m, iss)
	w.markIssueCommentActions(r, m, iss.ID, comments, canDiscuss)
	return issueThreadView{
		Page: w.page(r, ""), Name: m.Name, Issue: iss,
		Comments: comments, CanDiscuss: canDiscuss, ThreadError: errMsg,
	}
}

func (w *Web) markIssueCommentActions(r *http.Request, m *repo.Meta, issueID string, comments []issueCommentView, canDiscuss bool) {
	pr := w.principal(r)
	acl, _ := m.ACL()
	admin := pr != nil && acl != nil && acl.RoleFor(pr.account.Name).AtLeast(access.Admin)
	csrf := ""
	if pr != nil {
		csrf = pr.session.CSRF
	}
	for i := range comments {
		c := &comments[i]
		c.CSRF = csrf
		c.CanReply = canDiscuss && !c.Deleted
		c.CanEdit = !c.Deleted && pr != nil && (c.Author == pr.account.Name || admin)
		c.CanDelete = c.CanEdit
		if c.CanEdit {
			base := "/r/" + m.Name + "/issues/" + issueID + "/comments/" + c.ID
			c.EditURL = base + "/edit"
			c.DeleteURL = base + "/delete"
		}
		w.markIssueCommentActions(r, m, issueID, c.Replies, canDiscuss)
	}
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
		w.notFound(rw, r)
		return
	}
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	comments := w.issueComments(m, iss)
	sidebar := w.issueSidebar(r, m, iss, m.Name+" · "+iss.Title, "")
	w.markIssueCommentActions(r, m, iss.ID, comments, sidebar.CanDiscuss)
	w.render(rw, "issue", issuePageView{
		issueSidebarView: sidebar,
		Description:      w.renderMarkdown(m.Name, iss.Description),
		Comments:         comments,
		Backlinks:        w.backlinks(m, iss.ID),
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

// NewIssuePage serves the dedicated new-issue form. A form that creates a
// durable object belongs on its own page; a popover is for filters and menus.
func (w *Web) NewIssuePage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.CanDiscuss(pr.account.Name) {
		http.Error(rw, "you do not have permission to file issues here", http.StatusForbidden)
		return
	}
	_ = w.Index.EnsureIssues(m)
	labels, _ := w.Index.Labels(m.ID)
	w.render(rw, "issue_new", struct {
		Page
		Name      string
		Labels    []string
		Assignees []string
	}{w.page(r, m.Name+" · new issue"), m.Name, labels, w.assignableAccounts(m)}, 0)
}

// tokenPickerData is the small view model behind the token input. It is used for
// labels and assignees: Selected is the current set, All is what to suggest, and
// Field/Item name the form values the browser and the no-JS fallback submit.
type tokenPickerData struct {
	Selected    []string
	All         []string
	Field       string
	Item        string
	Placeholder string
}

func tokenPicker(selected, all []string, field, item, placeholder string) tokenPickerData {
	return tokenPickerData{Selected: selected, All: all, Field: field, Item: item, Placeholder: placeholder}
}

// assignableAccounts lists active accounts that can see this repository. A
// read-only account is still a valid assignee: the point is that they can read
// the issue they were given, even if they cannot comment on it.
func (w *Web) assignableAccounts(m *repo.Meta) []string {
	if w.Ident == nil {
		return nil
	}
	acl, err := m.ACL()
	if err != nil {
		return nil
	}
	snap := w.Ident.Snapshot()
	if snap == nil {
		return nil
	}
	var names []string
	for _, acct := range snap.ByName {
		if acct.Active() && acl.Can(acct.Name, access.Read) {
			names = append(names, acct.Name)
		}
	}
	sort.Strings(names)
	return names
}

// unknownNames reports names that are not in the allowed set. It keeps the
// browser from storing an assignee nobody can resolve.
func unknownNames(want, allowed []string) []string {
	set := map[string]bool{}
	for _, n := range allowed {
		set[n] = true
	}
	var bad []string
	for _, n := range want {
		if !set[n] {
			bad = append(bad, n)
		}
	}
	return bad
}

// mergeNames returns the union of two name lists, sorted, without duplicates.
func mergeNames(a, b []string) []string {
	set := map[string]bool{}
	for _, n := range a {
		set[n] = true
	}
	for _, n := range b {
		set[n] = true
	}
	return metadata.SortedNames(set)
}

// normalizeLabelSet is what the browser writes: NormalizeLabels plus dedupe, so
// checking two spellings of the same label cannot store it twice.
func normalizeLabelSet(in []string) []string {
	set := map[string]bool{}
	for _, v := range metadata.NormalizeLabels(in) {
		set[v] = true
	}
	return metadata.SortedNames(set)
}

// sameStrings compares the normalised label lists a writer would store.
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

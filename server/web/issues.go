package web

import (
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// Issues lists a repo's issues from the index, refreshing it if the issues branch
// moved since it was last read.
func (w *Web) Issues(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if err := w.ensureIndex(memoOf(r), m); err != nil {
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
	// Most recently updated first, so the list answers "what moved?" rather than
	// "what was filed last?". When both states are shown the open issues stay on
	// top: a closed issue somebody edited is not the queue the reader came for.
	sort.SliceStable(rows, func(i, j int) bool {
		if (rows[i].State == "open") != (rows[j].State == "open") {
			return rows[i].State == "open"
		}
		if !rows[i].Updated.Equal(rows[j].Updated) {
			return rows[i].Updated.After(rows[j].Updated)
		}
		return rows[i].ID > rows[j].ID
	})
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pg := newPager(len(rows), listPageSize, page, func(n int) string {
		return issueListURL(m.Name, state, filter.Query, filter.Label, filter.Assignee, n)
	}).forSwap("Issue pages", "#issue-list")
	from, to := pg.rows()
	rows = rows[from:to]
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
		CanDiscuss: w.canDiscuss(r, acl),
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
	return "/" + name + "/issues?" + v.Encode()
}

// issueSidebarView is the data every sidebar fragment needs. Keeping it one
// type is what lets a fragment replace one section after an HTMX write without
// rebuilding the whole page.
type issueSidebarView struct {
	Page
	Name  string
	Issue *metadata.Issue
	// Number is the `#42` alias. It is a display convenience: the issue's ID is
	// the identity, and the number is derived from the creation order in history.
	Number           int
	CanClose         bool
	CanDiscuss       bool
	CanEdit          bool
	CanEditLabels    bool
	CanEditAssignees bool
	AllLabels        []string
	Assignable       []string
	// Details is the in-place edit state. A full page leaves it zero; an HTMX
	// edit response fills it so the title and description come back in the mode
	// the reader left them in.
	Details detailsEdit
	Error   string
}

// issueChange is one change request linked to an issue. It carries what the
// sidebar row shows: the number that names it, the title that identifies it, and
// the state so a merged or closed change is not read as pending work.
type issueChange struct {
	ID      string
	Number  int
	Title   string
	State   string
	Author  string
	Created time.Time
}

// issuePageView is the full issue page: the sidebar plus the conversation.
type issuePageView struct {
	issueSidebarView
	Description   template.HTML
	Attachments   []attachmentView
	Thread        threadView
	Backlinks     []git.Commit
	LinkedChanges []issueChange
}

// issueSidebar is the data the issue page and its HTMX fragments share. The
// document title is built here because the number it leads with is read from the
// index beside the labels; a fragment that replaces one section keeps it.
func (w *Web) issueSidebar(r *http.Request, m *repo.Meta, iss *metadata.Issue, errMsg string) issueSidebarView {
	acl, _ := m.ACL()
	canManage := canTriage(acl, w.accountName(r), iss.Author)
	_ = w.ensureIndex(memoOf(r), m)
	labels, _ := w.Index.Labels(m.ID)
	assignable := mergeNames(w.assignableAccounts(m), iss.Assignees)
	number, _, _ := w.Index.Number(m.ID, iss.ID)
	return issueSidebarView{
		Page:             w.page(r, numberedTitle(number, iss.Title, "", m.Name)),
		Name:             m.Name,
		Issue:            iss,
		Number:           number,
		CanClose:         canManage,
		CanDiscuss:       w.canDiscuss(r, acl),
		CanEdit:          canManage,
		CanEditLabels:    canManage,
		CanEditAssignees: canManage,
		AllLabels:        labels,
		Assignable:       assignable,
		Error:            errMsg,
	}
}

// issueThread is the discussion section of an issue: the shared thread fragment
// with this surface's heading, composer and empty state.
func (w *Web) issueThread(r *http.Request, m *repo.Meta, iss *metadata.Issue, errMsg string) threadView {
	return w.thread(r, m, threadView{
		Name:        m.Name,
		Section:     "issue-thread",
		Composer:    "issue-comment-form",
		PostURL:     "/" + m.Name + "/issues/" + iss.ID + "/comments",
		BackURL:     "/" + m.Name + "/issues/" + iss.ID,
		Title:       "Comments",
		EmptyText:   "No comments yet.",
		Topic:       iss.ID,
		ThreadError: errMsg,
	}, w.commentViews(m, "issue", iss.ID, iss.Comments))
}

// IssueView renders one issue and its thread. The issue and its comments come
// from the index, which the request refreshed to the branch's current commit.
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
	iss, err := w.issueAt(memoOf(r), m, id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	sidebar := w.issueSidebar(r, m, iss, "")
	base := issueAttachmentBase(m.Name, iss.ID)
	w.render(rw, "issue", issuePageView{
		issueSidebarView: sidebar,
		Description:      w.renderMarkdownWithAttachments(m.Name, iss.Description, base),
		Attachments:      attachmentViews(iss.Attachments, base),
		Thread:           w.issueThread(r, m, iss, ""),
		Backlinks:        w.backlinks(m, iss.ID),
		LinkedChanges:    w.issueLinkedChanges(memoOf(r), m, iss.ID),
	}, 0)
}

// issueLinkedChanges finds the change requests whose closes list names the
// issue. The index stores the link in both directions, so this is one lookup
// rather than a read of every request on the metadata branch.
func (w *Web) issueLinkedChanges(memo *requestMemo, m *repo.Meta, id string) []issueChange {
	if w.Index == nil {
		return nil
	}
	if err := w.ensureIndex(memo, m); err != nil {
		return nil
	}
	ids, err := w.Index.Closes(m.ID, id)
	if err != nil || len(ids) == 0 {
		return nil
	}
	rows, err := w.Index.RequestsByID(m.ID, ids)
	if err != nil {
		return nil
	}
	out := make([]issueChange, 0, len(ids))
	for _, id := range ids {
		row, ok := rows[id]
		if !ok {
			continue
		}
		out = append(out, issueChange{
			ID: row.ID, Number: row.Number, Title: row.Title,
			State: row.State, Author: row.Author, Created: row.Created,
		})
	}
	return out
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
	_ = w.ensureIndex(memoOf(r), m)
	labels, _ := w.Index.Labels(m.ID)
	w.render(rw, "issue_new", struct {
		Page
		Name      string
		Labels    []string
		Assignees []string
	}{w.page(r, m.Name+" · new issue"), m.Name, labels, w.assignableAccounts(m)}, 0)
}

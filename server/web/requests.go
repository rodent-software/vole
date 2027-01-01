package web

// Change requests: the list, the filters, and the form that opens one. The
// conversation page is request_view.go and the Files tab is request_files.go;
// this file is the surface a reader arrives at.
//
// The list and the counts are read from the index, refreshed at the start of the
// request from the metadata branch. The conversation page still reads its one
// request from git: the index is for finding and listing, git is for rendering
// the record itself.

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// requestRow is one row of the change list: the indexed request plus the number
// of approvals that still name its current head and base. The count is per row
// because an approval of an older head is history, not a vote for what is being
// proposed now.
type requestRow struct {
	ID           string
	Title        string
	State        string
	Author       string
	Base         string
	Head         string
	HeadRef      string
	Created      time.Time
	Updated      time.Time
	CommentCount int
	Number       int
	Current      int
	Required     int
	Status       changeStatus
}

// requestFormData is shared by the list page's New change button and the
// dedicated form page: the same branch rules must decide what the picker offers.
type requestFormData struct {
	Base         string
	BaseBranches []string
	HeadBranches []string
	CanOpen      bool
}

func (w *Web) requestForm(r *http.Request, m *repo.Meta) requestFormData {
	branches := branchNames(m)
	accountID := w.accountName(r)
	acl, _ := m.ACL()
	canOpen := acl != nil && accountID != "" && acl.CanOpenRequest(accountID)
	return requestFormData{
		Base: m.DefaultBranch, BaseBranches: branches,
		HeadBranches: headBranches(branches, acl, accountID), CanOpen: canOpen,
	}
}

// branchNames lists the repository's normal branches, without the metadata branch.
// The new-request form and the control that moves a request's head draw their
// choices from the same list, so a branch is offered in both or in neither.
func branchNames(m *repo.Meta) []string {
	metadataBranch := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	var out []string
	if refs, err := m.Git().ListRefs("refs/heads/"); err == nil {
		for ref := range refs {
			name := strings.TrimPrefix(ref, "refs/heads/")
			if name == "" || name == metadataBranch {
				continue
			}
			out = append(out, name)
		}
		sort.Strings(out)
	}
	return out
}

// headBranches narrows the choices to the branches an account may propose as a
// change request's head: any normal branch for a maintainer, only its own
// contrib/ namespace for a contributor. That is the same rule the pre-receive hook
// applies to the account's pushes, so a control cannot offer a branch the hook
// would refuse.
func headBranches(all []string, acl *access.ACL, account string) []string {
	if acl == nil || account == "" || acl.RoleFor(account) != access.Contribute {
		return all
	}
	out := make([]string, 0, len(all))
	for _, branch := range all {
		if access.IsContributorRef(account, "refs/heads/"+branch) {
			out = append(out, branch)
		}
	}
	return out
}

// Requests lists a repo's change requests from the index. The rows are derived
// from the metadata branch and refreshed at the start of the request, so the
// list is as current as git without reading the branch on every view.
func (w *Web) Requests(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "merged" && state != "closed" && state != "all" {
		state = "open"
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	rows, counts, err := w.requestList(r, m, state, query)
	if err != nil {
		w.serverError(rw, r, "cannot read changes: "+err.Error())
		return
	}

	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pg := newPager(len(rows), listPageSize, page, func(n int) string {
		return requestListURL(m.Name, state, query, n)
	}).forSwap("Change pages", "#change-list")
	from, to := pg.rows()
	rows = rows[from:to]
	// Status is worked out for the page, not for everything the filter matched:
	// a ready row costs a merge, and a repository with hundreds of changes should
	// not pay for the ones nobody is looking at.
	w.decorateChangeStatuses(m, rows)
	form := w.requestForm(r, m)

	acl, _ := m.ACL()
	required := 0
	if acl != nil {
		required = acl.RequiredApprovals()
	}
	view := struct {
		Page
		Name         string
		Rows         []requestRow
		State        string
		Query        string
		Open         int
		Merged       int
		Total        int
		Closed       int
		Required     int
		Filtered     bool
		CanOpen      bool
		Base         string
		BaseBranches []string
		HeadBranches []string
		Pager        pager
	}{
		Page: w.page(r, m.Name+" · changes"), Name: m.Name, Rows: rows, State: state,
		Query: query, Open: counts[0], Merged: counts[1], Closed: counts[2], Total: counts[3],
		Required: required, Filtered: query != "" || (state != "open" && counts[3] > 0),
		CanOpen: form.CanOpen, Base: form.Base,
		BaseBranches: form.BaseBranches, HeadBranches: form.HeadBranches,
		Pager: pg,
	}
	if htmxRequest(r) {
		w.render(rw, "change_list", view, 0)
		return
	}
	w.render(rw, "requests", view, 0)
}

// requestList returns the rows the list page shows and the chip counts, which
// describe the whole repository rather than the filtered page. The index answers
// both; a test or a server without an index falls back to reading git.
func (w *Web) requestList(r *http.Request, m *repo.Meta, state, query string) ([]requestRow, [4]int, error) {
	var counts [4]int
	if w.Index == nil {
		list, err := w.requestsAt(memoOf(r), m)
		if err != nil {
			return nil, counts, err
		}
		rows := make([]requestRow, 0, len(list))
		acl, _ := m.ACL()
		required := 0
		if acl != nil {
			required = acl.RequiredApprovals()
		}
		for _, req := range list {
			switch req.State {
			case "open":
				counts[0]++
			case "merged":
				counts[1]++
			}
			if state != "all" && req.State != state {
				continue
			}
			if query != "" && !strings.Contains(strings.ToLower(req.Title+"\n"+req.Description+"\n"+req.Author), strings.ToLower(query)) {
				continue
			}
			current := 0
			for _, a := range req.Approvals {
				if a.Head == req.Head && a.Base == req.Base && acl != nil && acl.EligibleApprover(a.Principal) {
					current++
				}
			}
			rows = append(rows, requestRow{
				ID: req.ID, Title: req.Title, State: req.State, Author: req.Author,
				Base: req.Base, Head: req.Head, HeadRef: req.HeadRef, Created: req.Created,
				Updated: req.Created, CommentCount: len(req.Comments),
				Current: current, Required: required,
			})
		}
		counts[2] = len(list) - counts[0] - counts[1]
		counts[3] = len(list)
		sort.SliceStable(rows, func(i, j int) bool {
			if (rows[i].State == "open") != (rows[j].State == "open") {
				return rows[i].State == "open"
			}
			if !rows[i].Updated.Equal(rows[j].Updated) {
				return rows[i].Updated.After(rows[j].Updated)
			}
			return rows[i].ID > rows[j].ID
		})
		return rows, counts, nil
	}

	if err := w.ensureIndex(memoOf(r), m); err != nil {
		return nil, counts, err
	}
	list, err := w.Index.Requests(m.ID, index.RequestFilter{State: state, Query: query})
	if err != nil {
		return nil, counts, err
	}
	open, merged, closed, total, err := w.Index.RequestCounts(m.ID)
	if err != nil {
		return nil, counts, err
	}
	counts = [4]int{open, merged, closed, total}
	ids := make([]string, len(list))
	for i, row := range list {
		ids[i] = row.ID
	}
	approvals, err := w.Index.Approvals(m.ID, ids)
	if err != nil {
		return nil, counts, err
	}
	acl, _ := m.ACL()
	required := 0
	if acl != nil {
		required = acl.RequiredApprovals()
	}
	rows := make([]requestRow, 0, len(list))
	for _, row := range list {
		current := 0
		for _, a := range approvals[row.ID] {
			if a.Head == row.Head && a.Base == row.Base && acl != nil && acl.EligibleApprover(a.Principal) {
				current++
			}
		}
		rows = append(rows, requestRow{
			ID: row.ID, Title: row.Title, State: row.State, Author: row.Author,
			Base: row.Base, Head: row.Head, HeadRef: row.HeadRef, Created: row.Created,
			Updated: row.Updated, CommentCount: row.CommentCount, Number: row.Number,
			Current: current, Required: required,
		})
	}
	return rows, counts, nil
}

func requestListURL(name, state, query string, page int) string {
	v := url.Values{}
	if state != "" {
		v.Set("state", state)
	}
	if query != "" {
		v.Set("q", query)
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	return "/" + name + "/changes?" + v.Encode()
}

// NewChangePage serves the dedicated new-change form. The list page only links
// here when the viewer can open a request, and the handler checks again because
// a link is not an authorization.
func (w *Web) NewChangePage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.CanOpenRequest(pr.account.Name) {
		http.Error(rw, "you do not have permission to open changes here", http.StatusForbidden)
		return
	}
	form := w.requestForm(r, m)
	w.render(rw, "request_new", struct {
		Page
		Name                string
		Base                string
		BaseBranches        []string
		HeadBranches        []string
		RequiresLinkedIssue bool
	}{
		Page: w.page(r, m.Name+" · new change"), Name: m.Name,
		Base: form.Base, BaseBranches: form.BaseBranches, HeadBranches: form.HeadBranches,
		RequiresLinkedIssue: acl.RequiresLinkedIssue(),
	}, 0)
}

// requestComments renders the discussion-only comments on a change request.
func (w *Web) requestComments(m *repo.Meta, req *metadata.Request) []commentView {
	comments := w.commentViews(m, "request", req.ID, req.Comments)
	return threadComments(comments)
}

// requestReviewComments renders every review comment across all reviews with
// anchor snippets and resolution state. The Files tab uses the flat list to
// attach threads to diff lines; the Conversation page groups them by review.
func (w *Web) requestReviewComments(m *repo.Meta, req *metadata.Request) []commentView {
	head := req.Head
	baseTip := ""
	if req.Base != "" {
		if tip, err := m.Git().RevParse("refs/heads/" + req.Base); err == nil {
			baseTip = tip
		}
	}
	mergeBase := ""
	if baseTip != "" && head != "" {
		if mb, err := m.Git().MergeBase(baseTip, head); err == nil {
			mergeBase = mb
		}
	}
	blobs := map[string]string{}
	currentBlob := func(side, path string) string {
		key := side + "|" + path
		if blob, ok := blobs[key]; ok {
			return blob
		}
		commit := head
		if side == "old" {
			commit = mergeBase
		}
		blob := ""
		if commit != "" {
			blob, _ = m.Git().RevParseAny(commit + ":" + path)
		}
		blobs[key] = blob
		return blob
	}
	type reviewTarget struct{ head, base, state string }
	reviewTargets := map[string]reviewTarget{}
	for ri := range req.Reviews {
		rv := &req.Reviews[ri]
		for ci := range rv.Comments {
			reviewTargets[rv.Comments[ci].ID] = reviewTarget{head: rv.Head, base: rv.Base, state: rv.State}
		}
	}
	snippetBlobs := map[string][]string{}
	all := w.commentViews(m, "request", req.ID, req.AllReviewComments())
	for i := range all {
		c := &all[i]
		target := reviewTargets[c.ID]
		if c.Head == "" {
			c.Head = target.head
		}
		if c.Head != "" {
			c.HeadShort = shortCommit(c.Head)
		}
		if req.Head != "" && !reviewMatchesCurrentTarget(req, c.Head, target.base) {
			c.OlderRevision = true
		}
		c.Finding = metadata.ReviewCommentIsFinding(target.state, &c.Comment)
		if c.Finding {
			c.Resolvable = !c.Deleted
			if ts, ok := req.Threads[c.ID]; ok {
				t := ts
				c.Resolution = &t
				c.Resolved = ts.State == metadata.ThreadResolved
			}
		}
		if c.Anchor == nil || c.Deleted {
			continue
		}
		c.Current = currentBlob(c.Anchor.Side, c.Anchor.Path) == c.Anchor.Blob
		c.Snippet = buildCommentSnippet(m.Git(), c.Anchor, snippetBlobs)
		if c.Snippet != nil {
			anchor := "#inline-c-"
			if !c.Current {
				// An outdated thread lives in the file's outdated section, not on a
				// current line; its card keeps the shared #c-<id> anchor there.
				anchor = "#c-"
			}
			c.Snippet.FilesURL = "/" + m.Name + "/changes/" + req.ID +
				"/files/" + pathURL(c.Snippet.Path) + anchor + c.ID
		}
	}
	return all
}

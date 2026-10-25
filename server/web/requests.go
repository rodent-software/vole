package web

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// requestRow is a request plus the number of approvals that still name its
// current head and base. The count is per row because an approval of an older
// head is history, not a vote for what is being proposed now.
// requestFormData is shared by the list page's New change button and the
// dedicated form page: the same branch rules must decide what the picker offers.
type requestFormData struct {
	Base         string
	BaseBranches []string
	HeadBranches []string
	CanOpen      bool
}

func (w *Web) requestForm(r *http.Request, m *repo.Meta) requestFormData {
	var branches []string
	metadataBranch := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	if refs, err := m.Git().ListRefs("refs/heads/"); err == nil {
		for ref := range refs {
			name := strings.TrimPrefix(ref, "refs/heads/")
			if name == "" || name == metadataBranch {
				continue
			}
			branches = append(branches, name)
		}
		sort.Strings(branches)
	}
	baseBranches := branches
	headBranches := branches
	accountID := w.accountID(r)
	acl, _ := m.ACL()
	canOpen := acl != nil && accountID != "" && acl.CanOpenRequest(accountID)
	if acl != nil && acl.RoleFor(accountID) == access.Contributor {
		name := accountID
		if w.Ident != nil {
			name = w.Ident.Name(accountID)
		}
		headBranches = nil
		for _, branch := range branches {
			if access.IsContributorRef(name, "refs/heads/"+branch) {
				headBranches = append(headBranches, branch)
			}
		}
	}
	return requestFormData{
		Base: m.DefaultBranch, BaseBranches: baseBranches,
		HeadBranches: headBranches, CanOpen: canOpen,
	}
}

type requestRow struct {
	*metadata.Request
	Current int
}

// Requests lists a repo's change requests. They are read straight from git: the
// volume is small and the branch is authoritative, so there is no index to go
// stale here.
func (w *Web) Requests(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	list, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil {
		w.serverError(rw, r, "cannot read change requests: "+err.Error())
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "closed" && state != "all" {
		state = "open"
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	needle := strings.ToLower(query)
	rows := make([]requestRow, 0, len(list))
	open := 0
	for _, req := range list {
		if req.State == "open" {
			open++
		}
		if state != "all" && req.State != state {
			continue
		}
		if needle != "" {
			haystack := strings.ToLower(req.Title + "\n" + req.Description + "\n" + req.Author)
			if !strings.Contains(haystack, needle) {
				continue
			}
		}
		current := 0
		for _, a := range req.Approvals {
			if a.Head == req.Head && a.Base == req.Base {
				current++
			}
		}
		rows = append(rows, requestRow{Request: req, Current: current})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if (rows[i].State == "open") != (rows[j].State == "open") {
			return rows[i].State == "open"
		}
		return rows[i].ID > rows[j].ID
	})
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pg := newPager(len(rows), 25, page, func(n int) string {
		return requestListURL(m.Name, state, query, n)
	})
	if pg.Total > 0 {
		rows = rows[(pg.Page-1)*25 : pg.To]
	}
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
		Query: query, Open: open, Total: len(list), Closed: len(list) - open,
		Required: required, Filtered: query != "" || (state != "open" && len(list) > 0),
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
	return "/r/" + name + "/requests?" + v.Encode()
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
	if err != nil || !acl.CanOpenRequest(pr.account.ID) {
		http.Error(rw, "you do not have permission to open change requests here", http.StatusForbidden)
		return
	}
	form := w.requestForm(r, m)
	w.render(rw, "request_new", struct {
		Page
		Name         string
		Base         string
		BaseBranches []string
		HeadBranches []string
	}{
		Page: w.page(r, m.Name+" · new change"), Name: m.Name,
		Base: form.Base, BaseBranches: form.BaseBranches, HeadBranches: form.HeadBranches,
	}, 0)
}

// RequestView renders one change request: what it would land, what changed, and
// which approvals currently apply.
type requestApproval struct {
	metadata.Approval
	// Name is the approver's current name; the file itself is keyed by account id.
	Name string
	// Current is false when the approval names a commit or base that is no longer
	// what the request asks for, which is the normal state after a force-push.
	Current bool
}

type requestCheck struct {
	ID, Workflow, Job, Status string
	Exit                      int
}

// requestCI is the approval a contributor branch needs before its workflow may
// run. It belongs on the request because that is where a maintainer reviews the
// code the tip contains.
type requestCI struct {
	Ref      string
	CanAllow bool
}

type commentSnippetLine struct {
	No     int
	Text   string
	Anchor bool
}

// commentSnippet is a few lines around an anchored review comment. It comes
// from the blob the comment names, not the current file, so a stale comment
// still shows the code the reviewer actually saw.
type commentSnippet struct {
	Path     string
	Line     int
	Side     string
	Lines    []commentSnippetLine
	FilesURL string
}

type requestCommentView struct {
	metadata.Comment
	Body template.HTML
	// Current reports whether the file still holds the content this comment was
	// written about. A stale comment keeps its place in the thread and loses its
	// marker on the diff.
	Current bool
	Snippet *commentSnippet
	Replies []requestCommentView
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

// requestSidebarView is the data the change sidebar fragments need. One type for
// the full page and the HTMX replacements, so an approval or state change can
// refresh the whole sidebar without rebuilding the rest of the review.
type requestSidebarView struct {
	Page
	Name          string
	Request       *metadata.Request
	Approvals     []requestApproval
	Checks        []requestCheck
	Required      int
	Current       int
	CanApprove    bool
	CanClose      bool
	CanDiscuss    bool
	ContributorCI *requestCI
	Error         string
}

type commentTarget struct {
	Path string
	Line int
	Side string
}

// requestInlineCommentView is the row-shaped composer inserted under a diff
// line. It carries the anchor in hidden fields so the posted comment lands on
// the same line the reviewer clicked.
type requestInlineCommentView struct {
	Page
	Name    string
	Request *metadata.Request
	Target  *commentTarget
}

type requestPageView struct {
	requestSidebarView
	Tab            string
	Description    template.HTML
	CommentTarget  *commentTarget
	LineCommentURL string
	FileCount      int
	Added          int
	Removed        int
	AlreadyMerged  bool
	Comments       []requestCommentView
	Conflicts      []string
	MergeChecked   bool
	ThreadError    string
}

func (w *Web) requestSidebar(r *http.Request, m *repo.Meta, req *metadata.Request, title, errMsg string) requestSidebarView {
	acl, _ := m.ACL()
	approvals := make([]requestApproval, 0, len(req.Approvals))
	current := 0
	for _, a := range req.Approvals {
		name := a.Principal
		if w.Ident != nil {
			name = w.Ident.Label(a.Principal)
		}
		c := a.Head == req.Head && a.Base == req.Base
		if c {
			current++
		}
		approvals = append(approvals, requestApproval{Approval: a, Name: name, Current: c})
	}
	required := 0
	if acl != nil {
		required = acl.RequiredApprovals()
	}
	var checks []requestCheck
	if w.Runs != nil && req.Head != "" {
		if res, err := w.Runs.ForSHA(m.Name, req.Head); err == nil {
			for _, run := range res {
				checks = append(checks, requestCheck{
					ID: run.ID, Workflow: run.Workflow, Job: run.Job,
					Status: run.Status, Exit: run.ExitCode,
				})
			}
			sort.Slice(checks, func(i, j int) bool {
				if checks[i].Workflow != checks[j].Workflow {
					return checks[i].Workflow < checks[j].Workflow
				}
				return checks[i].Job < checks[j].Job
			})
		}
	}
	canApprove := acl != nil && req.Open() && w.canApprove(r, acl, req.AuthorID)
	canClose := false
	if pr := w.principal(r); pr != nil && acl != nil {
		canClose = acl.CanTriage(pr.account.ID) || req.AuthorID == pr.account.ID
	}
	var contributorCI *requestCI
	if req.Open() {
		if ref := w.pendingContributorCI(m, req.Head); ref != "" {
			canAllow := false
			if id := w.accountID(r); id != "" && acl != nil && acl.CanApprove(id) {
				canAllow = true
			}
			contributorCI = &requestCI{Ref: strings.TrimPrefix(ref, "refs/heads/"), CanAllow: canAllow}
		}
	}
	return requestSidebarView{
		Page: w.page(r, title), Name: m.Name, Request: req,
		Approvals: approvals, Checks: checks, Required: required, Current: current,
		CanApprove: canApprove, CanClose: canClose,
		CanDiscuss:    acl != nil && w.canDiscuss(r, acl),
		ContributorCI: contributorCI,
		Error:         errMsg,
	}
}

// pendingContributorCI finds the contributor branch whose tip is head and whose
// CI still waits for a maintainer. It is keyed by the commit: a branch that has
// moved past this request is not what is under review here.
func (w *Web) pendingContributorCI(m *repo.Meta, head string) string {
	if w.Runs == nil || head == "" {
		return ""
	}
	refs, err := m.Git().ListRefs("refs/heads/")
	if err != nil {
		return ""
	}
	var candidates []string
	for ref, tip := range refs {
		if tip != head {
			continue
		}
		if _, ok := access.ContributorRefName(ref); ok {
			candidates = append(candidates, ref)
		}
	}
	sort.Strings(candidates)
	for _, ref := range candidates {
		allowed, err := w.Runs.CIAllowed(m.Name, ref, head)
		if err == nil && !allowed {
			return ref
		}
	}
	return ""
}

func (w *Web) requestComments(m *repo.Meta, req *metadata.Request) []requestCommentView {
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
	snippetBlobs := map[string][]string{}
	comments := make([]requestCommentView, 0, len(req.Comments))
	for _, cm := range req.Comments {
		rc := requestCommentView{Comment: cm, Body: w.renderMarkdown(m.Name, cm.Body), Source: cm.Body}
		if cm.Anchor != nil && !cm.Deleted {
			rc.Current = currentBlob(cm.Anchor.Side, cm.Anchor.Path) == cm.Anchor.Blob
			rc.Snippet = buildCommentSnippet(m.Git(), cm.Anchor, snippetBlobs)
			if rc.Snippet != nil {
				rc.Snippet.FilesURL = "/r/" + m.Name + "/requests/" + req.ID +
					"/files/" + pathURL(rc.Snippet.Path) + "#inline-c-" + cm.ID
			}
		}
		comments = append(comments, rc)
	}
	return threadRequestComments(comments)
}

// threadRequestComments puts every descendant under its top-level root. Replies
// may answer any comment, but the page shows one level; a missing parent becomes
// a tombstone so replies to a deleted comment stay in their thread.
func threadRequestComments(comments []requestCommentView) []requestCommentView {
	nodes := make(map[string]requestCommentView, len(comments))
	for _, c := range comments {
		nodes[c.ID] = c
	}
	for _, c := range comments {
		if c.ReplyTo != "" {
			if _, ok := nodes[c.ReplyTo]; !ok {
				nodes[c.ReplyTo] = requestCommentView{Comment: metadata.Comment{ID: c.ReplyTo, Deleted: true}}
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
	out := make([]requestCommentView, 0, len(roots))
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

// commentSnippet reads the anchored blob and returns the lines around the
// comment, with the anchored line marked. The blob cache is per page, so many
// comments on one file cost one cat-file.
func buildCommentSnippet(g *git.Repo, a *metadata.Anchor, cache map[string][]string) *commentSnippet {
	const contextLines = 3
	if a == nil || a.Blob == "" || a.Line <= 0 {
		return nil
	}
	lines, ok := cache[a.Blob]
	if !ok {
		data, err := g.BlobBySHA(a.Blob)
		if err != nil || len(data) > 1<<20 {
			cache[a.Blob] = nil
			return nil
		}
		text := string(data)
		if strings.IndexByte(text, 0) >= 0 {
			cache[a.Blob] = nil
			return nil
		}
		lines = strings.Split(text, "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		cache[a.Blob] = lines
	}
	if a.Line > len(lines) {
		return nil
	}
	start := a.Line - contextLines
	if start < 1 {
		start = 1
	}
	end := a.Line + contextLines
	if end > len(lines) {
		end = len(lines)
	}
	out := &commentSnippet{Path: a.Path, Line: a.Line, Side: a.Side}
	for no := start; no <= end; no++ {
		out.Lines = append(out.Lines, commentSnippetLine{
			No: no, Text: lines[no-1], Anchor: no == a.Line,
		})
	}
	return out
}

// requestDiscussionView is the comment thread fragment, separate from the
// sidebar so posting a comment swaps only the conversation.
type requestDiscussionView struct {
	Page
	Name          string
	Request       *metadata.Request
	Comments      []requestCommentView
	CanDiscuss    bool
	CommentTarget *commentTarget
	ThreadError   string
}

func (w *Web) requestDiscussion(r *http.Request, m *repo.Meta, req *metadata.Request, target *commentTarget, errMsg string) requestDiscussionView {
	acl, _ := m.ACL()
	canDiscuss := acl != nil && w.canDiscuss(r, acl)
	comments := w.requestComments(m, req)
	w.markRequestCommentActions(r, m, req.ID, comments, canDiscuss)
	return requestDiscussionView{
		Page: w.page(r, ""), Name: m.Name, Request: req,
		Comments: comments, CommentTarget: target,
		CanDiscuss: canDiscuss, ThreadError: errMsg,
	}
}

func (w *Web) markRequestCommentActions(r *http.Request, m *repo.Meta, requestID string, comments []requestCommentView, canDiscuss bool) {
	pr := w.principal(r)
	acl, _ := m.ACL()
	admin := pr != nil && acl != nil && acl.RoleFor(pr.account.ID).AtLeast(access.Admin)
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
			base := "/r/" + m.Name + "/requests/" + requestID + "/comments/" + c.ID
			c.EditURL = base + "/edit"
			c.DeleteURL = base + "/delete"
		}
		w.markRequestCommentActions(r, m, requestID, c.Replies, canDiscuss)
	}
}

func commentTargetFromQuery(r *http.Request) *commentTarget {
	q := r.URL.Query()
	path := strings.TrimSpace(q.Get("path"))
	side := strings.TrimSpace(q.Get("side"))
	if side == "" {
		side = "new"
	}
	line, _ := strconv.Atoi(q.Get("line"))
	if path == "" || line <= 0 || (side != "new" && side != "old") || !safePath(path) {
		return nil
	}
	return &commentTarget{Path: path, Line: line, Side: side}
}

// RequestCommentForm returns the inline composer for one diff line. The link in
// the diff is a normal request fallback; with HTMX the row is inserted directly
// beneath the line instead of sending the reviewer to the bottom of the page.
func (w *Web) RequestCommentForm(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.CanDiscuss(pr.account.ID) {
		http.Error(rw, "you do not have permission to comment here", http.StatusForbidden)
		return
	}
	req, err := metadata.GetRequest(m.Git(), r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	target := commentTargetFromQuery(r)
	if target == nil {
		http.Error(rw, "choose a line to comment on", http.StatusBadRequest)
		return
	}
	if _, err := w.commentAnchor(m, req, target.Path, target.Line, target.Side); err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	w.render(rw, "request_inline_comment", requestInlineCommentView{
		Page: w.page(r, ""), Name: m.Name, Request: req, Target: target,
	}, 0)
}

// commentAnchor resolves a line anchor against the content the reviewer saw.
// The blob is what later answers "has this comment gone stale?"; storing only a
// path and line would make the comment slide to whatever now occupies that line.
func (w *Web) commentAnchor(m *repo.Meta, req *metadata.Request, path string, line int, side string) (*metadata.Anchor, error) {
	if !safePath(path) {
		return nil, fmt.Errorf("invalid anchor path")
	}
	if line <= 0 {
		return nil, fmt.Errorf("invalid anchor line")
	}
	commit := req.Head
	if side == "old" {
		baseTip, err := m.Git().RevParse("refs/heads/" + req.Base)
		if err != nil || baseTip == "" {
			return nil, fmt.Errorf("the base branch is not available")
		}
		mergeBase, err := m.Git().MergeBase(baseTip, req.Head)
		if err != nil || mergeBase == "" {
			return nil, fmt.Errorf("cannot find the merge base for this change")
		}
		commit = mergeBase
	} else if side != "new" {
		return nil, fmt.Errorf("anchor side must be new or old")
	}
	if commit == "" {
		return nil, fmt.Errorf("this change has no head commit to comment on")
	}
	blob, err := m.Git().RevParseAny(commit + ":" + path)
	if err != nil || blob == "" {
		return nil, fmt.Errorf("that file is not part of this change")
	}
	return &metadata.Anchor{Path: path, Line: line, Side: side, Blob: blob}, nil
}

func (w *Web) RequestView(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	req, err := metadata.GetRequest(m.Git(), r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}

	files, _, alreadyMerged := w.requestDiff(m, req)
	comments := w.requestComments(m, req)
	attachRequestComments(files, comments)
	added, removed := diffSummary(files)

	// Would it land? A diff says what changed; it cannot say whether the branch
	// still merges. merge-tree answers that in memory, so the reviewer sees "this
	// needs a rebase" before anybody approves — and the answer is only claimed
	// when the question could actually be asked (base branch present, head
	// reachable), because a page that says "clean" when it did not check is worse
	// than one that says nothing.
	var conflicts []string
	mergeChecked := false
	if req.Open() && req.Head != "" {
		if tip, err := m.Git().RevParse("refs/heads/" + req.Base); err == nil && tip != "" {
			if paths, err := m.Git().MergeConflicts(tip, req.Head); err == nil {
				conflicts, mergeChecked = paths, true
			}
		}
	}

	sidebar := w.requestSidebar(r, m, req, m.Name+" · "+req.Title, "")
	w.markRequestCommentActions(r, m, req.ID, comments, sidebar.CanDiscuss)
	w.render(rw, "request", requestPageView{
		requestSidebarView: sidebar,
		Tab:                "conversation",
		Description:        w.renderMarkdown(m.Name, req.Description),
		CommentTarget:      commentTargetFromQuery(r),
		LineCommentURL:     "/r/" + m.Name + "/requests/" + req.ID,
		FileCount:          len(files),
		Added:              added,
		Removed:            removed,
		AlreadyMerged:      alreadyMerged,
		Comments:           comments,
		Conflicts:          conflicts,
		MergeChecked:       mergeChecked,
	}, 0)
}

// requestDiff computes the three-dot patch for a change and answers whether it
// is already merged. The diff is cheap for one branch and always matches what
// the approver is being asked to approve.
func (w *Web) requestDiff(m *repo.Meta, req *metadata.Request) (files []diffFile, truncated, alreadyMerged bool) {
	if req.Head == "" {
		return nil, false, false
	}
	if patch, cut, err := m.Git().Diff(req.Base+"..."+req.Head, "", diffCap); err == nil {
		files = parseDiff(patch)
		truncated = cut
	}
	// An empty diff means one of two very different things, so say which.
	if in, err := m.Git().IsAncestor(req.Head, req.Base); err == nil && in {
		alreadyMerged = true
	}
	return files, truncated, alreadyMerged
}

// reviewPathFor maps an anchor's path to the file row a review URL should open.
// A comment on the old side of a rename names the old path, while the Files tree
// keys the change by its new path.
func (w *Web) reviewPathFor(m *repo.Meta, req *metadata.Request, path string) string {
	files, _, _ := w.requestDiff(m, req)
	for _, f := range files {
		if f.NewPath == path || f.OldPath == path {
			return reviewFilePath(f)
		}
	}
	return path
}

// attachRequestComments puts each current anchored comment beneath the line it
// names. A comment on a deleted line belongs to the file as it stood at the
// merge base; stale comments stay in the discussion and lose their line note.
func attachRequestComments(files []diffFile, comments []requestCommentView) {
	for i := range files {
		f := &files[i]
		for h := range f.Hunks {
			lines := f.Hunks[h].Lines
			for l := range lines {
				for _, rc := range comments {
					if rc.Anchor == nil || rc.Deleted || !rc.Current {
						continue
					}
					path, no := f.NewPath, lines[l].NewNo
					if rc.Anchor.Side == "old" {
						path, no = f.OldPath, lines[l].OldNo
					}
					if path == rc.Anchor.Path && no == rc.Anchor.Line {
						lines[l].Comments = append(lines[l].Comments, diffComment{
							ID: rc.ID, Author: rc.Author, Created: rc.Created, Body: rc.Body,
						})
					}
				}
			}
		}
	}
}

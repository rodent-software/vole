package web

import (
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strconv"
	"strings"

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
		http.Error(rw, "cannot read change requests: "+err.Error(), http.StatusInternalServerError)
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
	}{
		Page: w.page(r, m.Name+" · changes"), Name: m.Name, Rows: rows, State: state,
		Query: query, Open: open, Total: len(list), Closed: len(list) - open,
		Required: required, Filtered: query != "" || (state != "open" && len(list) > 0),
		CanOpen: form.CanOpen, Base: form.Base,
		BaseBranches: form.BaseBranches, HeadBranches: form.HeadBranches,
	}
	if htmxRequest(r) {
		w.render(rw, "change_list", view, 0)
		return
	}
	w.render(rw, "requests", view, 0)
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

type requestCommentView struct {
	metadata.Comment
	Body template.HTML
	// Current reports whether the file still holds the content this comment was
	// written about. A stale comment keeps its place in the thread and loses its
	// marker on the diff.
	Current bool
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

type requestPageView struct {
	requestSidebarView
	Description    template.HTML
	CommentTarget  *commentTarget
	LineCommentURL string
	Files          []diffFile
	Added          int
	Removed        int
	Truncated      bool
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
	comments := make([]requestCommentView, 0, len(req.Comments))
	for _, cm := range req.Comments {
		rc := requestCommentView{Comment: cm, Body: w.renderMarkdown(m.Name, cm.Body)}
		if cm.Anchor != nil {
			rc.Current = currentBlob(cm.Anchor.Side, cm.Anchor.Path) == cm.Anchor.Blob
		}
		comments = append(comments, rc)
	}
	return comments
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
	return requestDiscussionView{
		Page: w.page(r, ""), Name: m.Name, Request: req,
		Comments: w.requestComments(m, req), CommentTarget: target,
		CanDiscuss: acl != nil && w.canDiscuss(r, acl), ThreadError: errMsg,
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
		http.NotFound(rw, r)
		return
	}

	// The diff is computed from git on every view: it is cheap for one branch and
	// always matches what the approver is being asked to approve. Three-dot range:
	// a review is about what the branch adds since it diverged, not about every
	// commit main gained meanwhile.
	var files []diffFile
	truncated := false
	alreadyMerged := false
	if req.Head != "" {
		if patch, cut, err := m.Git().Diff(req.Base+"..."+req.Head, "", diffCap); err == nil {
			files = parseDiff(patch)
			truncated = cut
		}
		// An empty diff means one of two very different things, so say which.
		if in, err := m.Git().IsAncestor(req.Head, req.Base); err == nil && in {
			alreadyMerged = true
		}
	}

	// The review thread. Comments arrive by push, so they cross the same markdown
	// boundary every other pushed body does — sanitised, never rendered raw.
	//
	// An anchored comment names a line and the blob it saw. Whether it is still
	// about that content is answered here rather than trusted from the file: one
	// rev-parse per distinct (side, path) is a handful for a review thread, and it
	// is exact where the diff's abbreviated ids would need prefix matching.
	comments := w.requestComments(m, req)

	// A marker on the line each current anchored comment is about. The side decides
	// which path and which line number: a comment on a deleted line belongs to the
	// file as it stood at the merge base.
	for i := range files {
		f := &files[i]
		for h := range f.Hunks {
			lines := f.Hunks[h].Lines
			for l := range lines {
				for _, rc := range comments {
					if rc.Anchor == nil || !rc.Current {
						continue
					}
					path, no := f.NewPath, lines[l].NewNo
					if rc.Anchor.Side == "old" {
						path, no = f.OldPath, lines[l].OldNo
					}
					if path == rc.Anchor.Path && no == rc.Anchor.Line {
						lines[l].Comments = append(lines[l].Comments, diffComment{ID: rc.ID, Author: rc.Author})
					}
				}
			}
		}
	}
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

	w.render(rw, "request", requestPageView{
		requestSidebarView: w.requestSidebar(r, m, req, m.Name+" · "+req.Title, ""),
		Description:        w.renderMarkdown(m.Name, req.Description),
		CommentTarget:      commentTargetFromQuery(r),
		LineCommentURL:     "/r/" + m.Name + "/requests/" + req.ID,
		Files:              files,
		Added:              added,
		Removed:            removed,
		Truncated:          truncated,
		AlreadyMerged:      alreadyMerged,
		Comments:           comments,
		Conflicts:          conflicts,
		MergeChecked:       mergeChecked,
	}, 0)
}

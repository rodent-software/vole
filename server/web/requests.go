package web

import (
	"html/template"
	"net/http"
	"sort"
	"strings"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/metadata"
)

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
	want := r.URL.Query().Get("state")
	rows := make([]*metadata.Request, 0, len(list))
	open := 0
	for _, req := range list {
		if req.State == "open" {
			open++
		}
		if want == "" || req.State == want {
			rows = append(rows, req)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if (rows[i].State == "open") != (rows[j].State == "open") {
			return rows[i].State == "open"
		}
		return rows[i].ID > rows[j].ID
	})
	// The head picker is the interesting one: a contributor may only open a
	// request from their own namespace, so the branches they can choose are
	// filtered before the page is rendered. The handler checks again.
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
		// The namespace is named after the account name, which is fixed at
		// creation, so this filter can never disagree with what the hook allows.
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
	base := m.DefaultBranch
	w.render(rw, "requests", struct {
		Page
		Name         string
		Rows         []*metadata.Request
		State        string
		Open         int
		Total        int
		CanOpen      bool
		Base         string
		BaseBranches []string
		HeadBranches []string
	}{
		Page: w.page(r, m.Name+" · change requests"), Name: m.Name, Rows: rows, State: want,
		Open: open, Total: len(list), CanOpen: canOpen, Base: base,
		BaseBranches: baseBranches, HeadBranches: headBranches,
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

func (w *Web) RequestView(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	list, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil {
		http.Error(rw, "cannot read change requests: "+err.Error(), http.StatusInternalServerError)
		return
	}
	var req *metadata.Request
	for _, x := range list {
		if x.ID == id {
			req = x
			break
		}
	}
	if req == nil {
		http.NotFound(rw, r)
		return
	}
	approvals := make([]requestApproval, 0, len(req.Approvals))
	for _, a := range req.Approvals {
		name := a.Principal
		if w.Ident != nil {
			name = w.Ident.Label(a.Principal)
		}
		approvals = append(approvals, requestApproval{
			Approval: a,
			Name:     name,
			Current:  a.Head == req.Head && a.Base == req.Base,
		})
	}
	// CI state for the commit under review: the same question the gate asks.
	type checkRow struct {
		Workflow, Job, Status string
		Exit                  int
	}
	var checks []checkRow
	if w.Runs != nil && req.Head != "" {
		if res, err := w.Runs.ForSHA(m.Name, req.Head); err == nil {
			for _, run := range res {
				checks = append(checks, checkRow{run.Workflow, run.Job, run.Status, run.ExitCode})
			}
			sort.Slice(checks, func(i, j int) bool {
				if checks[i].Workflow != checks[j].Workflow {
					return checks[i].Workflow < checks[j].Workflow
				}
				return checks[i].Job < checks[j].Job
			})
		}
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
	type renderedComment struct {
		metadata.Comment
		Body template.HTML
		// Current reports whether the file still holds the content this comment was
		// written about. A stale comment keeps its place in the thread and loses its
		// marker on the diff, because a marker on a line that has changed points at
		// something the comment never saw.
		Current bool
	}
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
	comments := make([]renderedComment, 0, len(req.Comments))
	for _, cm := range req.Comments {
		rc := renderedComment{Comment: cm, Body: w.renderMarkdown(m.Name, cm.Body)}
		if cm.Anchor != nil {
			rc.Current = currentBlob(cm.Anchor.Side, cm.Anchor.Path) == cm.Anchor.Blob
		}
		comments = append(comments, rc)
	}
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
	// How many approvals the gate wants, and how many currently apply. The page
	// used to show the approvals and leave the requirement to memory.
	required := 0
	if a, err := m.ACL(); err == nil {
		required = a.RequiredApprovals()
	}
	current := 0
	for _, a := range approvals {
		if a.Current {
			current++
		}
	}
	acl, _ := m.ACL()
	canApprove := acl != nil && req.Open() && w.canApprove(r, acl, req.AuthorID)

	w.render(rw, "request", struct {
		Page
		Name          string
		Request       *metadata.Request
		Description   template.HTML
		Approvals     []requestApproval
		Checks        []checkRow
		Files         []diffFile
		Added         int
		Removed       int
		Truncated     bool
		AlreadyMerged bool
		Comments      []renderedComment
		Conflicts     []string
		MergeChecked  bool
		Required      int
		Current       int
		CanApprove    bool
	}{Page: w.page(r, m.Name+" · "+req.Title), Name: m.Name, Request: req,
		Description: w.renderMarkdown(m.Name, req.Description), Approvals: approvals, Checks: checks,
		Files: files, Added: added, Removed: removed, Truncated: truncated, AlreadyMerged: alreadyMerged,
		Comments:  comments,
		Conflicts: conflicts, MergeChecked: mergeChecked, Required: required, Current: current,
		CanApprove: canApprove}, 0)
}

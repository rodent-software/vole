package web

import (
	"html/template"
	"net/http"
	"sort"

	"github.com/rodent-software/vole/internal/requests"
)

// Requests lists a repo's change requests. They are read straight from git: the
// volume is small and the branch is authoritative, so there is no index to go
// stale here.
func (w *Web) Requests(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	list, err := requests.Load(m.Git(), requests.Ref)
	if err != nil {
		http.Error(rw, "cannot read change requests: "+err.Error(), http.StatusInternalServerError)
		return
	}
	want := r.URL.Query().Get("state")
	rows := make([]*requests.Request, 0, len(list))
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
	w.render(rw, "requests", struct {
		Page
		Name  string
		Rows  []*requests.Request
		State string
		Open  int
		Total int
	}{Page: w.base(m.Name + " · change requests"), Name: m.Name, Rows: rows, State: want, Open: open, Total: len(list)}, 0)
}

// RequestView renders one change request: what it would land, what changed, and
// which approvals currently apply.
type requestApproval struct {
	requests.Approval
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
	list, err := requests.Load(m.Git(), requests.Ref)
	if err != nil {
		http.Error(rw, "cannot read change requests: "+err.Error(), http.StatusInternalServerError)
		return
	}
	var req *requests.Request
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
			name = w.Ident.Name(a.Principal)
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
	type renderedComment struct {
		requests.Comment
		Body template.HTML
	}
	comments := make([]renderedComment, 0, len(req.Comments))
	for _, cm := range req.Comments {
		comments = append(comments, renderedComment{Comment: cm, Body: w.renderMarkdown(m.Name, cm.Body)})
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

	w.render(rw, "request", struct {
		Page
		Name          string
		Request       *requests.Request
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
	}{Page: w.base(m.Name + " · " + req.Title), Name: m.Name, Request: req,
		Description: w.renderMarkdown(m.Name, req.Description), Approvals: approvals, Checks: checks,
		Files: files, Added: added, Removed: removed, Truncated: truncated, AlreadyMerged: alreadyMerged,
		Comments:  comments,
		Conflicts: conflicts, MergeChecked: mergeChecked, Required: required, Current: current}, 0)
}

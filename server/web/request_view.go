package web

// The conversation page of a change request: the description, the discussion, and
// the sidebar that says whether it can land. The list and the new-change form are
// in requests.go; the Files tab is request_files.go.

import (
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/landing"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// RequestView renders one change request: what it would land, what changed, and
// which approvals currently apply.
type requestApproval struct {
	metadata.Approval
	// Name is the approver's account name; the file itself is keyed by that name.
	Name string
	// Current is false when the approval names a commit or base that is no longer
	// what the request asks for, which is the normal state after a force-push.
	Current bool
	// Counts is Current plus the approver still being an active account that
	// maintains the repository. The file stays on the branch after a retirement or
	// a demotion, so it can be current and still not count; the gate uses this same
	// rule, which is why the page cannot promise a merge the gate refuses.
	Counts bool
}

// branchOption is one choice in the request target picker. The selected flag is
// built here so the template does not have to compare strings, and so a branch that
// has gone missing can stay visible as the current value instead of silently
// selecting a different branch.
type branchOption struct {
	Name     string
	Selected bool
}

func branchOptions(names []string, selected string) []branchOption {
	out := make([]branchOption, 0, len(names)+1)
	found := false
	for _, name := range names {
		if name == selected {
			found = true
		}
		out = append(out, branchOption{Name: name, Selected: name == selected})
	}
	if selected != "" && !found {
		out = append([]branchOption{{Name: selected, Selected: true}}, out...)
	}
	return out
}

// requestCI is the approval a contributor branch needs before its workflow may
// run. It belongs on the request because that is where a maintainer reviews the
// code the tip contains.
type requestCI struct {
	Ref      string
	CanAllow bool
}

// requestLandingView holds the change size the sidebar's Changes section uses.
// A write that renders only the sidebar can leave it zero, and the next full or
// polling render fills it in.
type requestLandingView struct {
	FileCount     int
	Added         int
	Removed       int
	AlreadyMerged bool
}

// requestIssue is one issue linked to a change request. It carries the same facts
// the overview's recent-issue rows show, plus the id the remove control posts.
type requestIssue struct {
	ID      string
	Number  int
	Title   string
	Author  string
	Created time.Time
}

// requestSidebarView is the data the change sidebar fragments need. One type for
// the full page and the HTMX replacements, so an approval or state change can
// refresh the whole sidebar without rebuilding the rest of the review.
type requestSidebarView struct {
	Page
	requestLandingView
	Name    string
	Request *metadata.Request
	// Number is the `#42` alias, derived from creation order in history.
	Number int
	// LinkedIssues is the Issues section: the issues landing this change closes.
	LinkedIssues []requestIssue
	Approvals    []requestApproval
	Checks       []*runs.Run
	Required     int
	Current      int
	// Review debt in the conversation: open review threads, how many of them
	// name the current head, resolved threads, and the reviewers whose latest
	// decision on the current target requests changes.
	ReviewOpen              int
	ReviewOpenOnCurrentHead int
	ReviewResolved          int
	ChangesRequestedBy      []string
	// PathRules are the path-scoped merge rules that matched this landing and the
	// current base/head approvals that satisfy them. They are additive to Required.
	PathRules []landing.PathRequirement
	// CanApprove reports that this account may submit an approving review for
	// this request: an eligible approver who is not the author and is looking at
	// the current target.
	CanApprove bool
	// CanUnapprove reports that this account already approved this exact base
	// and head, so the page offers a control to withdraw that approval.
	CanUnapprove bool
	CanClose     bool
	// CanEdit is the title and description control. It is the author's or a
	// maintainer's, the same rule as the writer and the push boundary; unlike the
	// target it does not depend on the request still being open.
	CanEdit bool
	// CanEditIssues is the add and remove controls. Only an open request may be
	// relinked, and only by its author or a maintainer, matching `change update`.
	CanEditIssues bool
	// IssuesError is the reason a link change did not happen, shown beside the
	// controls. It is separate from Error because a link write replaces only the
	// Issues section.
	IssuesError string
	// HeadRefNote says when the branch the request follows no longer points at the
	// commit under review ("branch moved", "branch deleted"). A push normally moves
	// the head with the branch, so "branch moved" means that sync did not happen and
	// the approval control is withheld until the request catches up.
	HeadRefNote string
	// CanRetarget is the combined base/head control. It is offered to the author and
	// to maintainers, and only while the request is open: a merged request's target is
	// the record of what landed. A request opened from a branch follows it already;
	// this is for changing which branch, or attaching a request opened from a commit.
	CanRetarget bool
	// BaseOptions and HeadOptions are the branches the picker may name. HeadOptions
	// is narrowed to the viewer's own namespace for a contributor.
	BaseOptions []branchOption
	HeadOptions []branchOption
	// CanMerge is the merge control: true when the caller may merge and the gate
	// would accept the request's approvals. The button also covers "merge when
	// ready", so a combined result that is still running does not hide it.
	CanMerge bool
	// MergePending is true when the only thing between the request and a landing is
	// a combined result that is queued or running.
	MergePending bool
	// MergeArmed is true when a merger asked for the request to land as soon as the
	// combined result passes.
	MergeArmed bool
	// MergeBlocked is the gate's reason when the caller may merge in principle but
	// the request cannot land (missing approval, failing check, conflict).
	MergeBlocked string
	// CombinedNeeded is true when landing needs a merge commit, so there is a tree
	// that only exists as a combined result.
	CombinedNeeded bool
	// CombinedSHA is that commit and CombinedRuns are the newest runs recorded for
	// it. CombinedState is passed, testing, failed or conflict.
	CombinedSHA   string
	CombinedRuns  []*runs.Run
	CombinedState string
	// Status is the consolidated state at the top of the details panel. It uses
	// the change list's words, with merge conflicts shown as their own state.
	Status changeStatus
	// Notice is a non-error message a write wants beside the controls.
	Notice string
	// ReviewPanel is the visible review draft composer for this account, shared
	// by every change tab.
	ReviewPanel *reviewPanelView
	CanDiscuss  bool
	// Live says this render is an out-of-band update to the data-only regions,
	// not a page or a targeted section swap. Each live region adds hx-swap-oob so
	// one poll can update several places without replacing a form or a picker.
	Live          bool
	ContributorCI *requestCI
	// Details is the in-place edit state. A full page leaves it zero; an HTMX
	// edit response fills it so the title and description come back in the mode
	// the reader left them in.
	Details detailsEdit
	Error   string
}

// withLanding returns the same sidebar with the landing facts a full page or a
// poll has already computed. The write handlers do not compute them, so their
// fragment keeps the section's other state and the next render fills the rest.
func (v requestSidebarView) withLanding(l requestLandingView) requestSidebarView {
	v.requestLandingView = l
	return v
}

// requestLiveWrite is the status data marked so every region that belongs to the
// live group carries hx-swap-oob. The response is a set of targeted updates, not a
// replacement for the sidebar: a write can update the status regions without
// loading or throwing away an issue search or a target picker.
func (w *Web) requestLiveWrite(r *http.Request, m *repo.Meta, req *metadata.Request, errMsg string) requestSidebarView {
	v := w.requestStatus(r, m, req, errMsg).withLanding(w.requestLanding(m, req))
	v.Live = true
	return v
}

// requestPageView is the full change page: the sidebar plus the conversation.
type reviewView struct {
	ID         string
	Author     string
	Created    time.Time
	State      string
	StateLabel string
	Head       string
	HeadShort  string
	Base       string
	// HeadCurrent and BaseCurrent report the two halves of the target. Current
	// requires both, so a base retarget makes an otherwise same-head review no
	// longer apply. Current decisions still apply unless a later review by the
	// same reviewer superseded them.
	HeadCurrent     bool
	BaseCurrent     bool
	Current         bool
	DecisionApplies bool
	Superseded      bool
	Body            template.HTML
	// Source is the raw summary, for the inline edit form and "copy text".
	Source string
	// CanEdit, EditURL, and CSRF let the author (or an admin) edit the summary
	// in place after submission.
	CanEdit   bool
	EditURL   string
	CSRF      string
	Editing   bool
	EditValue string
	EditError string
	Threads   []commentView
	Open      int
	Resolved  int
	// TargetLabel and TargetTitle condense the review target into one badge and
	// its tooltip. Current only reports whether the review names the current
	// target; the badge says whether the decision still applies.
	TargetLabel string
	TargetTitle string
}

type requestPageView struct {
	requestSidebarView
	Tab            string
	Description    template.HTML
	Attachments    []attachmentView
	CommentTarget  *commentTarget
	LineCommentURL string
	Thread         threadView
}

// requestStatus computes the data the live regions and the page actions use:
// approvals, checks, landing facts, merge state, and the capabilities that decide
// which controls exist. It deliberately leaves out the stateful regions — the
// branch picker, the linked-issue list, and the issue numbering — so a poll does
// not load the data only an editor needs.
func (w *Web) requestStatus(r *http.Request, m *repo.Meta, req *metadata.Request, errMsg string) requestSidebarView {
	acl, _ := m.ACL()
	approvals := make([]requestApproval, 0, len(req.Approvals))
	current := 0
	for _, a := range req.Approvals {
		c := a.Head == req.Head && a.Base == req.Base
		counts := c && acl != nil && acl.EligibleApprover(a.Principal)
		if counts {
			current++
		}
		approvals = append(approvals, requestApproval{
			Approval: a, Name: w.who(a.Principal), Current: c, Counts: counts,
		})
	}
	required := 0
	if acl != nil {
		required = acl.RequiredApprovals()
	}
	var checks []*runs.Run
	if w.Runs != nil && req.Head != "" {
		if res, err := w.Runs.ForSHA(m.Name, req.Head); err == nil {
			for _, run := range res {
				checks = append(checks, run)
			}
			sort.Slice(checks, func(i, j int) bool {
				if checks[i].Workflow != checks[j].Workflow {
					return checks[i].Workflow < checks[j].Workflow
				}
				return checks[i].Job < checks[j].Job
			})
		}
	}
	who := w.accountName(r)
	canClose := canTriage(acl, who, req.Author)
	headRefNote := ""
	if req.HeadRef != "" {
		switch tip, err := m.Git().RevParse("refs/heads/" + req.HeadRef); {
		case err != nil || tip == "":
			headRefNote = "branch deleted"
		case tip != req.Head:
			headRefNote = "branch moved"
		}
	}
	// A sync that did not happen leaves the previous head in place. Do not offer to
	// approve it while the followed branch is known to be ahead: the page is showing
	// an older tip than the branch, and the head control is the way to catch up.
	mayApprove := req.Open() && canApproveRequest(acl, who, req.Author) && headRefNote != "branch moved"
	approvable := mayApprove
	canUnapprove := mayApprove && req.ApprovedBy(who)
	canRetarget := req.Open() && canTriage(acl, who, req.Author)
	// Preflight the landing rather than guessing from the approval count: the same
	// gate the handler calls is asked here, so the button and the write agree about
	// approvals, checks and conflicts.
	var mergeable, mergePending, mergeArmed bool
	var mergeBlocked string
	var pathRules []landing.PathRequirement
	var combinedNeeded bool
	var combinedSHA, combinedState string
	var combinedRuns []*runs.Run
	showPlan := canMerge(acl, who) ||
		(acl != nil && acl.RequiresChecks() && acl.IsProtected("refs/heads/"+req.Base))
	if req.Open() && showPlan {
		// Prepare publishes the combined result when one is needed. It is a derived
		// ref, not review state, so it is safe to make on a read; the reconciler
		// does the same work in the background.
		plan, err := landing.Prepare(w.landGate(m, acl, who), req.ID, who, time.Now().UTC())
		switch {
		case err != nil:
			if canMerge(acl, who) {
				mergeBlocked = err.Error()
			}
		case plan != nil:
			pathRules = plan.PathRules
			combinedNeeded = plan.MergeCommit && plan.Checks
			combinedSHA = plan.NewTip
			switch {
			case len(plan.Conflicts) > 0:
				combinedState = "conflict"
			case !plan.MergeCommit:
				combinedState = ""
			case !plan.Checks:
				combinedState = "passed"
			case len(plan.Gaps) == 0:
				combinedState = "passed"
			case plan.Pending:
				combinedState = "testing"
			default:
				combinedState = "failed"
			}
			if w.Runs != nil && plan.NewTip != "" && plan.MergeCommit {
				if res, err := w.Runs.ForSHA(m.Name, plan.NewTip); err == nil {
					for _, run := range res {
						combinedRuns = append(combinedRuns, run)
					}
					sort.Slice(combinedRuns, func(i, j int) bool {
						if combinedRuns[i].Workflow != combinedRuns[j].Workflow {
							return combinedRuns[i].Workflow < combinedRuns[j].Workflow
						}
						return combinedRuns[i].Job < combinedRuns[j].Job
					})
				}
			}
			if canMerge(acl, who) {
				switch {
				case plan.Blocked != "":
					mergeBlocked = plan.Blocked
				case len(plan.Conflicts) > 0:
					mergeBlocked = "" // the Review section already names the paths
				default:
					mergeable = true
					if !plan.Ready {
						if plan.Pending || len(plan.Gaps) == 0 {
							mergePending = true
						} else {
							mergeBlocked = "The combined result failed. " +
								"The runs below name the job; pushing a fix starts a new review."
						}
					}
				}
			}
			// Someone is looking at this request, so a missing combined result is
			// work worth queueing even before the first approval. This is the
			// "recently viewed" half of the base-move rule; the reconciler handles
			// the head push. Anonymous and read-only viewers do not get to spend
			// runner time by loading a page.
			if plan.MergeCommit && len(plan.Gaps) > 0 && w.EnsureCandidate != nil && w.canDiscuss(r, acl) {
				if err := w.EnsureCandidate(m.Name, req.ID); err != nil && w.Logger != nil {
					w.Logger("web: cannot prepare the combined result for %s: %v", req.ID, err)
				}
			}
		}
	}
	if req.Open() && canMerge(acl, who) && w.Runs != nil {
		if arm, err := w.Runs.AutoMerge(m.Name, req.ID); err == nil && arm != nil {
			mergeArmed = true
		}
	}
	var contributorCI *requestCI
	ciHeld := ""
	if req.Open() {
		if ref := w.pendingContributorCI(m, req.Head); ref != "" {
			contributorCI = &requestCI{
				Ref:      strings.TrimPrefix(ref, "refs/heads/"),
				CanAllow: canApprove(acl, who),
			}
			ciHeld = contributorCI.Ref
		}
	}
	conflictBase := ""
	if req.Open() {
		conflictBase = w.changeConflictBase(m, requestRow{Base: req.Base, Head: req.Head})
	}
	status := changeStatusFor(req.State, req.Base, current, required, changeChecksForRuns(checks), ciHeld, conflictBase)
	switch {
	case req.Open() && conflictBase != "":
		// The detail panel always names a branch that conflicts, even while
		// review or checks are still pending; a rebase is a next move of its own.
		status = conflictChangeStatus(req.Base)
	case req.Open() && acl != nil && (status.Key == "ready" || status.Key == "review"):
		status = w.refineChangeStatus(m, acl, status, requestRow{
			ID: req.ID, State: req.State, Base: req.Base, Head: req.Head,
			Author: req.Author, Current: current, Required: required,
		})
	}
	reviewOpen, reviewOpenCurrent, reviewResolved := reviewDebt(req)
	var changesRequested []string
	if req.Open() {
		for _, rv := range req.ActiveChangesRequested() {
			changesRequested = append(changesRequested, rv.Author)
		}
	}
	view := requestSidebarView{
		Page: w.page(r, ""), Name: m.Name, Request: req,
		Approvals: approvals, Checks: checks, Required: required, Current: current,
		ReviewOpen: reviewOpen, ReviewOpenOnCurrentHead: reviewOpenCurrent,
		ReviewResolved: reviewResolved, ChangesRequestedBy: changesRequested,
		PathRules:  pathRules,
		CanApprove: approvable, CanUnapprove: canUnapprove, CanClose: canClose, HeadRefNote: headRefNote,
		CanEdit:       canClose,
		CanEditIssues: req.Open() && canClose,
		CanRetarget:   canRetarget,
		CanMerge:      mergeable, MergePending: mergePending, MergeArmed: mergeArmed,
		MergeBlocked:   mergeBlocked,
		CombinedNeeded: combinedNeeded, CombinedSHA: combinedSHA,
		CombinedRuns: combinedRuns, CombinedState: combinedState,
		CanDiscuss:    w.canDiscuss(r, acl),
		ContributorCI: contributorCI,
		Status:        status,
		Error:         errMsg,
	}
	if view.CanDiscuss {
		view.ReviewPanel = w.newReviewPanel(r, m, req, approvable, r.URL.RequestURI())
	}
	return view
}

// requestSidebar adds the stateful regions to requestStatus: the branch picker's
// options, the change number, and the linked-issue rows. Only a full page or a
// write that belongs to one of those regions needs them. The section names the
// tab the page is showing, and is empty for the conversation, so the document
// title leads with the change and then names where the reader is.
func (w *Web) requestSidebar(r *http.Request, m *repo.Meta, req *metadata.Request, section, errMsg string) requestSidebarView {
	v := w.requestStatus(r, m, req, errMsg)
	if v.CanRetarget {
		acl, _ := m.ACL()
		who := w.accountName(r)
		branches := branchNames(m)
		v.BaseOptions = branchOptions(branches, req.Base)
		v.HeadOptions = branchOptions(headBranches(branches, acl, who), req.HeadRef)
	}
	nums := w.entityNumbers(memoOf(r), m)
	v.Number = nums[req.ID]
	v.Title = numberedTitle(v.Number, req.Title, section, m.Name)
	v.LinkedIssues = w.requestLinkedIssues(memoOf(r), m, req, nums)
	return v
}

// requestLinkedIssues reads the issues a request promises to close. The index
// supplies the rows the overview uses, and a row the index cannot name is read
// from the issue itself rather than dropped: the request still holds the link.
func (w *Web) requestLinkedIssues(memo *requestMemo, m *repo.Meta, req *metadata.Request, nums map[string]int) []requestIssue {
	if len(req.Closes) == 0 {
		return nil
	}
	rows := make(map[string]index.IssueRow, len(req.Closes))
	if w.Index != nil {
		if err := w.ensureIndex(memo, m); err == nil {
			if list, err := w.Index.Issues(m.ID, index.Filter{State: "all"}); err == nil {
				for _, row := range list {
					rows[row.ID] = row
				}
			}
		}
	}
	out := make([]requestIssue, 0, len(req.Closes))
	for _, id := range req.Closes {
		if row, ok := rows[id]; ok {
			out = append(out, requestIssue{
				ID: row.ID, Number: row.Number, Title: row.Title,
				Author: row.Author, Created: row.Created,
			})
			continue
		}
		iss, err := index.LoadIssue(m, id)
		if err != nil {
			out = append(out, requestIssue{ID: id, Number: nums[id], Title: "Linked issue unavailable"})
			continue
		}
		out = append(out, requestIssue{
			ID: id, Number: nums[id], Title: iss.Title,
			Author: iss.Author, Created: iss.Created,
		})
	}
	return out
}

// requestIssueSearchLimit is how many matches the link picker offers. It is a
// picker beside the linked list, not the issue list: more than a handful makes the
// sidebar something to scroll before it is something to choose from.
const requestIssueSearchLimit = 8

// requestIssueSearchView is the result fragment under the link search box. It is
// separate from the Issues section so typing replaces only the results.
type requestIssueSearchView struct {
	Page
	Name    string
	Request *metadata.Request
	Query   string
	Results []requestIssue
	Error   string
}

// SearchRequestIssues filters the issues the link picker may add. A term matches
// a title, a `#42` number, or a ULID prefix; the linked issues are left out
// because offering one again would only produce a refusal.
func (w *Web) SearchRequestIssues(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	req, err := w.requestAt(memoOf(r), m, r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	view := requestIssueSearchView{
		Page: w.page(r, ""), Name: m.Name, Request: req, Query: query,
	}
	if query == "" || !req.Open() {
		// An empty field closes the picker: an empty fragment removes the
		// popover instead of leaving a blank panel under the search box.
		return
	}
	if utf8.RuneCountInString(query) > 200 {
		view.Error = "Search is limited to 200 characters."
		w.render(rw, "request_issue_search", view, 0)
		return
	}
	if w.Index == nil {
		view.Error = "Issue search is unavailable right now."
		w.render(rw, "request_issue_search", view, 0)
		return
	}
	if err := w.ensureIndex(memoOf(r), m); err != nil {
		if w.Logger != nil {
			w.Logger("web: issue search index for %s: %v", m.Name, err)
		}
		view.Error = "Issue search is unavailable right now."
		w.render(rw, "request_issue_search", view, 0)
		return
	}
	linked := make(map[string]bool, len(req.Closes))
	for _, id := range req.Closes {
		linked[id] = true
	}
	// Ask for the linked issues too, then drop them: a title shared by a linked
	// issue must not fill the picker with rows that cannot be added.
	rows, err := w.Index.SearchIssues(m.ID, query, requestIssueSearchLimit+len(linked))
	if err != nil {
		if w.Logger != nil {
			w.Logger("web: issue search for %s: %v", m.Name, err)
		}
		view.Error = "Issue search is unavailable right now."
		w.render(rw, "request_issue_search", view, 0)
		return
	}
	for _, row := range rows {
		if linked[row.ID] {
			continue
		}
		view.Results = append(view.Results, requestIssue{
			ID: row.ID, Number: row.Number, Title: row.Title,
			Author: row.Author, Created: row.Created,
		})
		if len(view.Results) == requestIssueSearchLimit {
			break
		}
	}
	w.render(rw, "request_issue_search", view, 0)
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

// requestDiscussionView is the comment thread fragment, separate from the
// sidebar so posting a comment swaps only the conversation.
// requestThread is the discussion section of a change request. It is the same
// fragment an issue renders; the change adds a line anchor, and keeps its tab on
// the URL after a post.
func (w *Web) requestThread(r *http.Request, m *repo.Meta, req *metadata.Request, target *commentTarget, errMsg string) threadView {
	return w.requestThreadFrom(r, m, req, target, errMsg, w.requestComments(m, req))
}

// requestThreadFrom is requestThread for a caller that already has the comments:
// the page needs the same list to mark the diff lines they are anchored to.
func (w *Web) requestThreadFrom(r *http.Request, m *repo.Meta, req *metadata.Request, target *commentTarget, errMsg string, views []commentView) threadView {
	v := w.thread(r, m, threadView{
		Name:        m.Name,
		Section:     "request-discussion",
		Composer:    "request-comment-form",
		PostURL:     "/" + m.Name + "/changes/" + req.ID + "/comments",
		PushURL:     "/" + m.Name + "/changes/" + req.ID,
		BackURL:     "/" + m.Name + "/changes/" + req.ID,
		Title:       "Comments",
		EmptyText:   "No comments yet.",
		Topic:       req.ID,
		Target:      target,
		ThreadError: errMsg,
	}, views)
	v.Reviews = w.requestReviews(r, m, req)
	v = w.decorateReviewThread(r, m, req, v)
	applyReviewDraft(&v)
	return v
}

// reviewStateLabel turns a stored review state into the words a reader sees on
// the review card. The machine value stays in State for CSS hooks and tests.
func reviewStateLabel(state string) string {
	switch state {
	case metadata.ReviewStateApproved:
		return "Approved"
	case metadata.ReviewStateChangesRequested:
		return "Changes requested"
	case metadata.ReviewStateCommented:
		return "Commented"
	case metadata.ReviewStateDismissed:
		return "Dismissed"
	default:
		if state == "" {
			return "Review"
		}
		return strings.ToUpper(state[:1]) + strings.ReplaceAll(state[1:], "_", " ")
	}
}

// reviewMatchesCurrentTarget reports whether a review or comment pinned to head
// on base still names the request's current target. A review without a recorded
// base predates the field and matches on head alone.
func reviewMatchesCurrentTarget(req *metadata.Request, head, base string) bool {
	if req == nil || head == "" || head != req.Head {
		return false
	}
	return base == "" || base == req.Base
}

// reviewDebt counts the conversation's review threads: top-level findings that
// are still open, how many of those name the current target, and how many are
// resolved. Deleted comments and replies are not threads; the count matches
// Request.OpenReviewThreads so the sidebar and the merge gate cannot disagree.
func reviewDebt(req *metadata.Request) (open, openCurrent, resolved int) {
	if req == nil {
		return 0, 0, 0
	}
	for ri := range req.Reviews {
		rv := &req.Reviews[ri]
		for ci := range rv.Comments {
			c := &rv.Comments[ci]
			if !metadata.ReviewCommentIsFinding(rv.State, c) {
				continue
			}
			if ts, ok := req.Threads[c.ID]; ok && ts.State == metadata.ThreadResolved {
				resolved++
				continue
			}
			open++
			head := c.Head
			if head == "" {
				head = rv.Head
			}
			if reviewMatchesCurrentTarget(req, head, rv.Base) {
				openCurrent++
			}
		}
	}
	return open, openCurrent, resolved
}

// reviewThreadRank orders findings so unresolved threads on the current target
// come first, then unresolved threads from older revisions, then resolved threads.
// Sorting is stable and only touches top-level roots, so replies to a thread stay
// in chronological order.
func reviewThreadRank(c commentView, currentHead ...string) int {
	older := c.OlderRevision
	if len(currentHead) > 0 {
		older = currentHead[0] != "" && c.Head != currentHead[0]
	}
	switch {
	case c.Finding && !c.Resolved && !older:
		return 0
	case c.Finding && !c.Resolved:
		return 1
	case c.Finding && c.Resolved && !older:
		return 2
	case c.Finding && c.Resolved:
		return 3
	default:
		return 4
	}
}

// reviewViewRank is the best rank of any thread in a review card, so a card with
// an unresolved current-head finding surfaces before one with only older or
// resolved history. A summary-only review keeps chronology after review threads.
func reviewViewRank(rv reviewView) int {
	best := 4
	for _, t := range rv.Threads {
		if rank := reviewThreadRank(t); rank < best {
			best = rank
		}
	}
	return best
}

// sortReviewViews puts unresolved current-head work first and keeps review
// history chronological when two cards have the same urgency.
func sortReviewViews(reviews []reviewView) {
	sort.SliceStable(reviews, func(i, j int) bool {
		ri, rj := reviewViewRank(reviews[i]), reviewViewRank(reviews[j])
		if ri != rj {
			return ri < rj
		}
		if !reviews[i].Created.Equal(reviews[j].Created) {
			return reviews[i].Created.Before(reviews[j].Created)
		}
		return reviews[i].ID < reviews[j].ID
	})
}

// requestReviews groups each submitted review's comments under its review card
// and marks their reply/resolve actions with the same writer URLs as comments.
func (w *Web) requestReviews(r *http.Request, m *repo.Meta, req *metadata.Request) []reviewView {
	if len(req.Reviews) == 0 {
		return nil
	}
	acl, _ := m.ACL()
	canDiscuss := w.canDiscuss(r, acl)
	who := w.accountName(r)
	csrf := ""
	if pr := w.principal(r); pr != nil {
		csrf = pr.session.CSRF
	}
	base := "/" + m.Name + "/changes/" + req.ID + "/comments"
	all := w.requestReviewComments(m, req)
	byID := make(map[string]commentView, len(all))
	for _, c := range all {
		byID[c.ID] = c
	}
	// The latest decisive review by each author on the current target is the one
	// whose decision still applies; an earlier review on the same target is
	// superseded, and a review on an older head does not apply at all.
	latestDecision := map[string]string{}
	for _, rv := range req.Reviews {
		if rv.Head != req.Head || (rv.Base != "" && rv.Base != req.Base) {
			continue
		}
		switch rv.State {
		case metadata.ReviewStateApproved, metadata.ReviewStateChangesRequested, metadata.ReviewStateDismissed:
			latestDecision[rv.Author] = rv.ID
		}
	}
	out := make([]reviewView, 0, len(req.Reviews))
	for ri := range req.Reviews {
		rv := &req.Reviews[ri]
		headCurrent := rv.Head == req.Head
		baseCurrent := rv.Base == "" || rv.Base == req.Base
		current := headCurrent && baseCurrent
		view := reviewView{ID: rv.ID, Author: rv.Author, Created: rv.Created, State: rv.State,
			StateLabel: reviewStateLabel(rv.State), Head: rv.Head, HeadShort: shortCommit(rv.Head), Base: rv.Base,
			HeadCurrent: headCurrent, BaseCurrent: baseCurrent, Current: current,
			Body:   w.renderMarkdownWithAttachments(m.Name, rv.Body, requestAttachmentBase(m.Name, req.ID)),
			Source: rv.Body, CSRF: csrf}
		if canModerateComment(acl, who, rv.Author) {
			view.CanEdit = true
			view.EditURL = "/" + m.Name + "/changes/" + req.ID + "/reviews/" + rv.ID + "/edit"
		}
		if current {
			switch rv.State {
			case metadata.ReviewStateApproved, metadata.ReviewStateChangesRequested, metadata.ReviewStateDismissed:
				if latestDecision[rv.Author] == rv.ID {
					view.DecisionApplies = true
				} else {
					view.Superseded = true
				}
			}
		}
		reviewBase := rv.Base
		if reviewBase == "" {
			reviewBase = req.Base
		}
		switch {
		case !headCurrent:
			view.TargetLabel = "Older head"
			view.TargetTitle = fmt.Sprintf("Reviewed head %s against base %s. This review does not apply to the current head %s.", view.HeadShort, reviewBase, shortCommit(req.Head))
		case !baseCurrent:
			view.TargetLabel = "Older base"
			view.TargetTitle = fmt.Sprintf("Reviewed head %s against base %s. This review does not apply to the current base %s.", view.HeadShort, reviewBase, req.Base)
		case view.Superseded:
			view.TargetLabel = "Superseded"
			view.TargetTitle = fmt.Sprintf("Superseded by a later review from %s on the current head %s and base %s.", rv.Author, shortCommit(req.Head), req.Base)
		case rv.State != metadata.ReviewStateCommented:
			view.TargetLabel = "Current"
			view.TargetTitle = fmt.Sprintf("Decision applies to the current head %s and base %s.", shortCommit(req.Head), req.Base)
		}
		var mine []commentView
		syntheticSummary := false
		for _, rc := range rv.Comments {
			if rc.Synthetic && rc.ReplyTo == "" && strings.TrimSpace(rc.Body) == strings.TrimSpace(rv.Body) {
				syntheticSummary = true
			}
			if c, ok := byID[rc.ID]; ok {
				if c.Head == "" {
					c.Head = rv.Head
					c.HeadShort = shortCommit(rv.Head)
				}
				if req.Head != "" && !reviewMatchesCurrentTarget(req, c.Head, rv.Base) {
					c.OlderRevision = true
				}
				mine = append(mine, c)
			}
		}
		if syntheticSummary {
			// The synthetic thread already renders the summary; do not repeat it
			// directly above the thread inside the same review card.
			view.Body = ""
		}
		threaded := threadComments(mine)
		sort.SliceStable(threaded, func(i, j int) bool {
			ri, rj := reviewThreadRank(threaded[i]), reviewThreadRank(threaded[j])
			if ri != rj {
				return ri < rj
			}
			return commentBefore(threaded[i].Comment, threaded[j].Comment)
		})
		w.markCommentActions(r, m, discussion{base: base, target: "#request-discussion"}, threaded, canDiscuss)
		for _, t := range threaded {
			if t.Finding {
				if t.Resolved {
					view.Resolved++
				} else {
					view.Open++
				}
			}
		}
		view.Threads = threaded
		out = append(out, view)
	}
	sortReviewViews(out)
	return out
}

// decorateReviewThread adds the review filters to a change-request discussion.
// The chips filter review threads/findings only; ordinary discussion comments
// stay in the conversation, and every chip counts the threads in the rendered
// set. Comments from older heads stay in the same list: a request for changes may
// still apply even when the file or head has moved on. Issues keep the plain
// comment thread.
func (w *Web) decorateReviewThread(r *http.Request, m *repo.Meta, req *metadata.Request, v threadView) threadView {
	v.Review = true
	allCount, open, resolved := 0, 0, 0
	for _, rv := range v.Reviews {
		for _, t := range rv.Threads {
			if !t.Finding {
				continue
			}
			allCount++
			if t.Resolved {
				resolved++
			} else {
				open++
			}
		}
	}
	filter := strings.TrimSpace(r.URL.Query().Get("threads"))
	switch filter {
	case "open", "resolved", "all":
	default:
		filter = "all"
	}
	v.Filter = filter
	base := "/" + m.Name + "/changes/" + req.ID
	counts := map[string]int{
		"all":      allCount,
		"open":     open,
		"resolved": resolved,
	}
	if allCount > 0 {
		for _, item := range []struct{ key, label string }{
			{"all", "All"},
			{"open", "Open"},
			{"resolved", "Resolved"},
		} {
			u := base + "#request-discussion"
			if item.key != "all" {
				u = base + "?threads=" + item.key + "#request-discussion"
			}
			v.Filters = append(v.Filters, threadFilter{
				Key: item.key, Label: item.label, URL: u, Active: filter == item.key, Count: counts[item.key],
			})
		}
	}
	if filter == "all" {
		return v
	}
	filteredReviews := make([]reviewView, 0, len(v.Reviews))
	for _, rv := range v.Reviews {
		var keep []commentView
		rvOpen, rvResolved := 0, 0
		for _, c := range rv.Threads {
			if !c.Finding {
				continue
			}
			if filter == "open" && c.Resolved {
				continue
			}
			if filter == "resolved" && !c.Resolved {
				continue
			}
			keep = append(keep, c)
			if c.Resolved {
				rvResolved++
			} else {
				rvOpen++
			}
		}
		if len(keep) > 0 {
			rv.Threads = keep
			rv.Open, rv.Resolved = rvOpen, rvResolved
			filteredReviews = append(filteredReviews, rv)
		}
	}
	sortReviewViews(filteredReviews)
	v.Reviews = filteredReviews
	return v
}

func (w *Web) RequestView(rw http.ResponseWriter, r *http.Request) {
	if htmxRequest(r) && r.Header.Get("HX-History-Restore-Request") != "true" {
		m, ok := w.open(rw, r)
		if !ok {
			return
		}
		req, err := w.requestAt(memoOf(r), m, r.PathValue("id"))
		if err != nil {
			w.notFound(rw, r)
			return
		}
		w.render(rw, "comment_thread", w.requestThread(r, m, req, commentTargetFromQuery(r), ""), 0)
		return
	}
	w.renderRequestPage(rw, r, "", http.StatusOK)
}

// RequestLive serves the out-of-band updates for the change's data-only regions.
// The poll element keeps its own DOM (and every form, search, and picker inside
// it); the response only names the regions that can change behind the reader's
// back.
func (w *Web) RequestLive(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	req, err := w.requestAt(memoOf(r), m, r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	view := w.requestStatus(r, m, req, "").withLanding(w.requestLanding(m, req))
	view.Live = true
	w.render(rw, "request_live", view, 0)
}

// requestLanding summarises how much the branch changes. Whether it still merges
// is the consolidated status's question, asked once by requestStatus rather than
// repeated here.
func (w *Web) requestLanding(m *repo.Meta, req *metadata.Request) requestLandingView {
	return w.landingFrom(w.reviewDiff(m, req))
}

// landingFrom is requestLanding for a caller that already has the inventory: the
// full page needs the same file list for its tab count, so it must not read it
// twice.
func (w *Web) landingFrom(change reviewChange) requestLandingView {
	added, removed := diffSummary(change.Files)
	return requestLandingView{
		FileCount: len(change.Files), Added: added, Removed: removed,
		AlreadyMerged: change.Merged,
	}
}

// renderRequestPage is the request page, optionally with a message at the top and a
// status of its own. A write that is refused for a reason the page can explain
// re-renders here rather than answering with bare text: the reader keeps the review,
// the conflict block and the controls, and the message sits beside them.
func (w *Web) renderRequestPage(rw http.ResponseWriter, r *http.Request, errMsg string, status int) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	req, err := w.requestAt(memoOf(r), m, r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}

	comments := w.requestComments(m, req)
	sidebar := w.requestSidebar(r, m, req, "", errMsg).
		withLanding(w.landingFrom(w.reviewDiff(m, req)))
	sidebar.Details.Inline = true
	if r.URL.Query().Get("merging") == "1" {
		sidebar.Notice = "Merging when the combined result passes. Use Cancel merge to stop waiting."
	}
	base := requestAttachmentBase(m.Name, req.ID)
	w.render(rw, "request", requestPageView{
		requestSidebarView: sidebar,
		Tab:                "conversation",
		Description:        w.renderMarkdownWithAttachments(m.Name, req.Description, base),
		Attachments:        attachmentViews(req.Attachments, base),
		CommentTarget:      commentTargetFromQuery(r),
		LineCommentURL:     "/" + m.Name + "/changes/" + req.ID,
		Thread:             w.requestThreadFrom(r, m, req, commentTargetFromQuery(r), "", comments),
	}, status)
}

// reviewChange is the inventory of what a change request changes: the range git
// is asked about, every file it touches with its status and counts, and whether
// the head has already landed. It is not a patch. The Files tab asks for the
// hunks of the one file it shows, so listing a change costs a walk of the trees
// and nothing is cut to fit a page.
type reviewChange struct {
	From, To string
	Files    []diffFile
	Merged   bool
}

// sides names the two commits a changed file's bytes can be read at. From is a
// range while the request is open and a commit once it has landed, so the range
// is resolved to its merge base; that is the commit the patch's old side is.
func (c reviewChange) sides(g *git.Repo) (oldRef, newRef string) {
	if c.To != "" {
		return c.From, c.To
	}
	if base, head, ok := strings.Cut(c.From, "..."); ok {
		if mb, err := g.MergeBase(base, head); err == nil {
			return mb, head
		}
	}
	return "", ""
}

// reviewDiff lists what a change request changes and says whether it has already
// been merged, which is what the changed-file tree, the line counts and the
// landing summary read.
//
// While the request is open that is the three-dot range against the branch it
// targets. Once the head is in the base, though, that diff is empty by definition
// — the merge base of the two is the head itself — so the landing record is used
// instead: merged_base is the tip the request landed on, which is the "before"
// side of the change that landed.
func (w *Web) reviewDiff(m *repo.Meta, req *metadata.Request) reviewChange {
	change := reviewChange{}
	if req.Head == "" {
		return change
	}
	change.From = req.Base + "..." + req.Head
	landed := req.State == "merged"
	if !landed {
		landed, _ = m.Git().IsAncestor(req.Head, req.Base)
	}
	if landed {
		change.Merged = true
		change.From, change.To = mergedDiffRange(m.Git(), req)
	}
	if change.From == "" {
		return change
	}
	changes, err := m.Git().DiffInventory(change.From, change.To)
	if err != nil {
		// A change whose files cannot be listed is shown without them rather than
		// as an error page: the discussion, the landing and the merge controls
		// still work, and the count says nothing instead of something wrong.
		w.Logger("request %s: inventory: %v", req.ID, err)
		return change
	}
	change.Files = changedFiles(changes)
	return change
}

// mergedDiffRange is the "before" and "after" of a landing, or two empty strings
// when the record cannot say. merged_base is exactly the old side of the change. A
// request merged before that field existed names no base, but a landing that was a
// merge commit still has one in its first parent; a fast-forward landing's head is
// the branch's own commit, so its first parent is the branch history and not the
// base.
func mergedDiffRange(g *git.Repo, req *metadata.Request) (from, to string) {
	landing := req.Head
	if req.MergedHead != "" {
		landing = req.MergedHead
	}
	if req.MergedBase != "" {
		return req.MergedBase, landing
	}
	if landing == req.Head {
		return "", ""
	}
	if parents, err := g.CommitParents(landing); err == nil && len(parents) > 1 {
		return parents[0], landing
	}
	return "", ""
}

// reviewPathFor maps an anchor's path to the file row a review URL should open.
// A comment on the old side of a rename names the old path, while the Files tree
// keys the change by its new path.
func (w *Web) reviewPathFor(m *repo.Meta, req *metadata.Request, path string) string {
	for _, f := range w.reviewDiff(m, req).Files {
		if f.NewPath == path || f.OldPath == path {
			return diffFilePath(f)
		}
	}
	return path
}

// attachRequestComments puts each current anchored thread beneath the line it
// names, with its replies together on that line. A comment on a deleted line or
// one whose blob has moved on belongs to the conversation, not the diff; stale
// threads only increment the file's outdated count for the header.
func attachRequestComments(files []diffFile, comments []commentView) {
	for _, rc := range comments {
		if rc.Anchor == nil || rc.Deleted {
			continue
		}
		if !rc.Current {
			for i := range files {
				f := &files[i]
				if f.OldPath == rc.Anchor.Path || f.NewPath == rc.Anchor.Path {
					f.OutdatedCount++
					break
				}
			}
			continue
		}
		for i := range files {
			f := &files[i]
			for h := range f.Hunks {
				lines := f.Hunks[h].Lines
				for l := range lines {
					path, no := f.NewPath, lines[l].NewNo
					if rc.Anchor.Side == "old" {
						path, no = f.OldPath, lines[l].OldNo
					}
					if path == rc.Anchor.Path && no == rc.Anchor.Line {
						lines[l].Comments = append(lines[l].Comments, rc)
					}
				}
			}
		}
	}
}

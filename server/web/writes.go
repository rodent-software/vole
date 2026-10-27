package web

// The browser's issue and change-request writes: filing, triaging, commenting,
// approving, and closing. Each one is built by the same metadata writer the CLI
// uses, so the file format and its validation cannot drift. The pre-receive hook
// still governs pushes; these handlers check the same ACL capability before they
// call a writer (capabilities.go).
//
// Every author and approval is taken from the session account, never from a form
// field. That is the whole point of making the browser authenticate. The gate that
// establishes it — session, body bound, CSRF, repository, rules — is beginWrite.

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/landing"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

func (w *Web) CreateIssue(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxFormBody)
	if !ok {
		return
	}
	m := ctx.Repo
	if !ctx.canDiscuss() {
		w.refuse(rw, r, "you do not have permission to file issues here")
		return
	}
	title := strings.TrimSpace(r.PostFormValue("title"))
	body := strings.TrimSpace(r.PostFormValue("body"))
	if title == "" {
		http.Error(rw, "an issue needs a title", http.StatusBadRequest)
		return
	}
	labels := normalizeLabelSet(append([]string{r.PostFormValue("labels")}, r.PostForm["label"]...))
	assignees := metadata.NormalizeAssignees(append([]string{r.PostFormValue("assignees")}, r.PostForm["assignee"]...))
	if bad := unknownNames(assignees, w.assignableAccounts(m)); len(bad) > 0 {
		http.Error(rw, "unknown or unavailable assignee: "+strings.Join(bad, ", "), http.StatusBadRequest)
		return
	}
	now := time.Now().UTC()
	iss, err := metadata.NewIssue(title, body, ctx.Name, labels, assignees, now)
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	if err := metadata.CreateIssue(m.Git(), iss, ctx.Name); err != nil {
		w.serverError(rw, r, "cannot create the issue: "+err.Error())
		return
	}
	w.audit("web.issue.create", ctx.Name, m.Name+" "+iss.ID)
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: issue %s left the metadata tree invalid: %v", iss.ID, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+iss.ID, http.StatusSeeOther)
}

// SetIssueLabels replaces an issue's labels. Labels are shared state, but the
// author may label their own issue; a maintainer may label any issue as triage.
// The form sends existing labels as checkboxes and new ones as free text.
func (w *Web) SetIssueLabels(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	id := r.PathValue("id")
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !ctx.canTriage(iss.Author) {
		w.refuse(rw, r, "you do not have permission to edit these labels")
		return
	}
	// A rejected write re-renders the sidebar section the control belongs to, so
	// the reason appears beside it instead of replacing the page with text.
	labelsView := func(msg string) (string, any) {
		return "issue_labels", w.issueSidebar(r, m, iss, "", msg)
	}
	labels := normalizeLabelSet(append([]string{r.PostFormValue("labels")}, r.PostForm["label"]...))
	updated, err := metadata.UpdateIssue(m.Git(), id, func(iss *metadata.Issue) error {
		if sameStrings(metadata.NormalizeLabels(iss.Labels), labels) {
			return metadata.ErrNoChange
		}
		iss.Labels = labels
		return nil
	}, ctx.Name)
	if err != nil && !errors.Is(err, metadata.ErrNoChange) {
		w.fail(rw, r, http.StatusBadRequest, "cannot update the labels: "+err.Error(), labelsView)
		return
	}
	w.audit("web.issue.labels", ctx.Name, m.Name+" "+id+" "+strings.Join(labels, ","))
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: issue labels %s left the metadata tree invalid: %v", id, problems)
	}
	if htmxRequest(r) {
		if updated == nil {
			updated = iss
		}
		w.render(rw, "issue_labels", w.issueSidebar(r, m, updated, "", ""), 0)
		return
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+id, http.StatusSeeOther)
}

// SetIssueAssignees replaces an issue's assignees. Same rule as labels: the
// author may manage their own issue, a maintainer may triage any issue.
func (w *Web) SetIssueAssignees(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	id := r.PathValue("id")
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !ctx.canTriage(iss.Author) {
		w.refuse(rw, r, "you do not have permission to edit these assignees")
		return
	}
	assigneesView := func(msg string) (string, any) {
		return "issue_assignees", w.issueSidebar(r, m, iss, "", msg)
	}
	assignees := metadata.NormalizeAssignees(append([]string{r.PostFormValue("assignees")}, r.PostForm["assignee"]...))
	// A current assignee may have lost access since being assigned. Keep them in
	// the allowed set so an edit can remove the others without silently dropping
	// that name.
	if bad := unknownNames(assignees, mergeNames(w.assignableAccounts(m), iss.Assignees)); len(bad) > 0 {
		w.fail(rw, r, http.StatusBadRequest,
			"unknown or unavailable assignee: "+strings.Join(bad, ", "), assigneesView)
		return
	}
	updated, err := metadata.UpdateIssue(m.Git(), id, func(iss *metadata.Issue) error {
		if sameStrings(metadata.NormalizeAssignees(iss.Assignees), assignees) {
			return metadata.ErrNoChange
		}
		iss.Assignees = assignees
		return nil
	}, ctx.Name)
	if err != nil && !errors.Is(err, metadata.ErrNoChange) {
		w.fail(rw, r, http.StatusBadRequest, "cannot update the assignees: "+err.Error(), assigneesView)
		return
	}
	w.audit("web.issue.assignees", ctx.Name, m.Name+" "+id+" "+strings.Join(assignees, ","))
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: issue assignees %s left the metadata tree invalid: %v", id, problems)
	}
	if htmxRequest(r) {
		if updated == nil {
			updated = iss
		}
		w.render(rw, "issue_assignees", w.issueSidebar(r, m, updated, "", ""), 0)
		return
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+id, http.StatusSeeOther)
}

func (w *Web) ApproveRequest(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxFormBody)
	if !ok {
		return
	}
	m := ctx.Repo
	if !ctx.canApproveChange() {
		w.refuse(rw, r, "you do not have permission to approve here")
		return
	}
	id := r.PathValue("id")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !req.Open() {
		http.Error(rw, "this change request is not open", http.StatusBadRequest)
		return
	}
	if req.Author == ctx.Name {
		http.Error(rw, "you cannot approve your own change request", http.StatusForbidden)
		return
	}
	sidebar := func(msg string) (string, any) {
		return "request_sidebar", w.requestSidebar(r, m, req, "", msg)
	}
	// The form carries the base and head the page displayed. If a push moved the
	// followed branch, or the request was retargeted, the writer refuses rather than
	// approving a target the approver never saw.
	expectedBase := strings.TrimSpace(r.PostFormValue("base"))
	expectedHead := strings.TrimSpace(r.PostFormValue("head"))
	if expectedBase == "" || expectedHead == "" {
		w.fail(rw, r, http.StatusBadRequest,
			"reload the request before approving: the form did not name the base and head you reviewed", sidebar)
		return
	}
	if _, err := metadata.ApproveRequest(m.Git(), id, ctx.Name, expectedBase, expectedHead, time.Now().UTC(), ctx.Name); err != nil {
		w.fail(rw, r, http.StatusBadRequest, "cannot approve: "+err.Error(), sidebar)
		return
	}
	w.audit("web.request.approve", ctx.Name, m.Name+" "+id+" "+req.Head)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: approval left the request tree invalid: %v", problems)
	}
	if htmxRequest(r) {
		updated, err := metadata.GetRequest(m.Git(), id)
		if err != nil {
			w.render(rw, "request_sidebar", w.requestSidebar(r, m, req, "", err.Error()), 0)
			return
		}
		w.render(rw, "request_sidebar", w.requestSidebar(r, m, updated, "", ""), 0)
		return
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+id, http.StatusSeeOther)
}

// CreateChangeRequest is the browser counterpart of `vole change new`. The head
// is a branch, not a free-form SHA, so a contributor cannot name a commit they
// did not push. For a contributor the branch must be inside their own namespace;
// for write and admin it may be any normal branch.
func (w *Web) CreateChangeRequest(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxFormBody)
	if !ok {
		return
	}
	m := ctx.Repo
	if !ctx.canOpenChangeRequest() {
		w.refuse(rw, r, "you do not have permission to open change requests here")
		return
	}
	title := strings.TrimSpace(r.PostFormValue("title"))
	body := strings.TrimSpace(r.PostFormValue("body"))
	base := strings.TrimPrefix(strings.TrimSpace(r.PostFormValue("base")), "refs/heads/")
	head := strings.TrimPrefix(strings.TrimSpace(r.PostFormValue("head")), "refs/heads/")
	metadataBranch := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	if title == "" {
		http.Error(rw, "a change request needs a title", http.StatusBadRequest)
		return
	}
	if base == "" || base == metadataBranch || head == "" || head == metadataBranch {
		http.Error(rw, "choose a base and a head branch", http.StatusBadRequest)
		return
	}
	// The head starts at the branch tip and the request follows that branch afterwards.
	// It has to be a real branch name, or a hand-edited form could store something the
	// metadata reader would refuse.
	if !m.Git().ValidBranch(head) {
		http.Error(rw, "that head branch does not exist yet; push it first", http.StatusBadRequest)
		return
	}
	headRef := "refs/heads/" + head
	if contributorOnly(ctx.ACL, ctx.Name) {
		// A contributor's head must be a branch the hook would let them push. The
		// namespace is the account name, which cannot change, so this agrees with
		// the gate without a roster lookup.
		if !access.IsContributorRef(ctx.Name, headRef) {
			http.Error(rw, "contributors may only open requests from their own branch namespace", http.StatusForbidden)
			return
		}
	}
	headCommit, err := m.Git().RevParse(headRef)
	if err != nil || headCommit == "" {
		http.Error(rw, "that head branch does not exist yet; push it first", http.StatusBadRequest)
		return
	}
	if tip, err := m.Git().RevParse("refs/heads/" + base); err != nil || tip == "" {
		http.Error(rw, "that base branch does not exist", http.StatusBadRequest)
		return
	}
	req, err := metadata.NewRequest(title, body, ctx.Name, base, headCommit, time.Now().UTC())
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	req.HeadRef = head
	// Issues this request promises to close. They are checked when the request is
	// written, so a typo fails here rather than at the landing.
	req.Closes = closesField(r.PostFormValue("closes"))
	if err := metadata.CreateRequest(m.Git(), req, ctx.Name); err != nil {
		w.serverError(rw, r, "cannot open the change request: "+err.Error())
		return
	}
	w.audit("web.request.create", ctx.Name, m.Name+" "+req.ID+" "+headCommit)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: request %s left the request tree invalid: %v", req.ID, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+req.ID, http.StatusSeeOther)
}

// ChangeIssueState closes or reopens an issue. The author can do this without a
// maintainer, and a maintainer can do it to anybody's issue: closing your own
// mistake should not need a second person, but triage is a maintainer's job.
func (w *Web) ChangeIssueState(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	id := r.PathValue("id")
	state := strings.TrimSpace(r.PostFormValue("state"))
	if state != "open" && state != "closed" {
		http.Error(rw, "state must be open or closed", http.StatusBadRequest)
		return
	}
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !ctx.canTriage(iss.Author) {
		w.refuse(rw, r, "you do not have permission to change this issue")
		return
	}
	_, err = metadata.SetIssueState(m.Git(), id, state, ctx.Name)
	if err != nil && !errors.Is(err, metadata.ErrNoChange) {
		w.serverError(rw, r, "cannot change the issue: "+err.Error())
		return
	}
	w.audit("web.issue.state", ctx.Name, m.Name+" "+id+" "+state)
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: issue state %s left the metadata tree invalid: %v", id, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+id, http.StatusSeeOther)
}

// ChangeRequestState closes or reopens a change request. Closing is not merging:
// it records that the proposal was withdrawn, and a closed request can be
// reopened without losing its discussion or approvals.
func (w *Web) ChangeRequestState(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	id := r.PathValue("id")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !ctx.canTriage(req.Author) {
		w.refuse(rw, r, "you do not have permission to change this change request")
		return
	}
	state := strings.TrimSpace(r.PostFormValue("state"))
	if state != "open" && state != "closed" {
		http.Error(rw, "state must be open or closed", http.StatusBadRequest)
		return
	}
	if _, err := metadata.SetRequestState(m.Git(), id, state, ctx.Name); err != nil {
		w.serverError(rw, r, "cannot change the change request: "+err.Error())
		return
	}
	w.audit("web.request.state", ctx.Name, m.Name+" "+id+" "+state)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: request state %s left the request tree invalid: %v", id, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+id, http.StatusSeeOther)
}

// UpdateRequestHead repoints an open change request at another branch. The request
// already follows the branch it was opened from, so this is only for changing which
// branch it follows, or for attaching a request that was opened from a bare commit.
// Pushes move the head from then on.
//
// The head must be a branch tip, and a contributor may only name a branch in their
// own namespace — the same rule the browser applies when opening a request, so the
// control offers nothing the gate would refuse.
func (w *Web) UpdateRequestHead(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	id := r.PathValue("id")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !ctx.canTriage(req.Author) {
		w.refuse(rw, r, "you do not have permission to move this change request's head")
		return
	}
	if !req.Open() {
		w.refuse(rw, r, "only an open change request can move its head")
		return
	}
	branch := strings.TrimPrefix(strings.TrimSpace(r.PostFormValue("head")), "refs/heads/")
	metadataBranch := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	if branch == "" || branch == metadataBranch || !m.Git().ValidBranch(branch) {
		http.Error(rw, "choose the branch whose tip should be reviewed", http.StatusBadRequest)
		return
	}
	headRef := "refs/heads/" + branch
	if contributorOnly(ctx.ACL, ctx.Name) && !access.IsContributorRef(ctx.Name, headRef) {
		w.refuse(rw, r, "contributors may only propose a branch in their own namespace")
		return
	}
	tip, err := m.Git().RevParse(headRef)
	if err != nil || tip == "" {
		http.Error(rw, "that branch does not exist; push it first", http.StatusBadRequest)
		return
	}
	if tip != req.Head || branch != req.HeadRef {
		if _, err := metadata.SetRequestHead(m.Git(), id, tip, branch, ctx.Name); err != nil {
			w.serverError(rw, r, "cannot move the change request's head: "+err.Error())
			return
		}
		w.audit("web.request.head", ctx.Name, m.Name+" "+id+" "+req.Head+"->"+tip+" following "+branch)
		if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
			w.Logger("web: request head %s left the request tree invalid: %v", id, problems)
		}
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+id, http.StatusSeeOther)
}

// UpdateRequestBase retargets an open change request at another base branch. This is
// how a stacked request is repointed when the branch below it lands, or when it
// should land somewhere else. A new base changes the diff, so the approvals that
// named the old base stop counting.
func (w *Web) UpdateRequestBase(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	id := r.PathValue("id")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !ctx.canTriage(req.Author) {
		w.refuse(rw, r, "you do not have permission to change this change request's base")
		return
	}
	if !req.Open() {
		w.refuse(rw, r, "only an open change request can change its base")
		return
	}
	base := strings.TrimPrefix(strings.TrimSpace(r.PostFormValue("base")), "refs/heads/")
	metadataBranch := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	if base == "" || base == metadataBranch || !m.Git().ValidBranch(base) {
		http.Error(rw, "choose the branch this change should land on", http.StatusBadRequest)
		return
	}
	if tip, err := m.Git().RevParse("refs/heads/" + base); err != nil || tip == "" {
		http.Error(rw, "that base branch does not exist", http.StatusBadRequest)
		return
	}
	if base != req.Base {
		if _, err := metadata.SetRequestBase(m.Git(), id, base, ctx.Name); err != nil {
			w.serverError(rw, r, "cannot change the change request's base: "+err.Error())
			return
		}
		w.audit("web.request.base", ctx.Name, m.Name+" "+id+" "+req.Base+"->"+base)
		if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
			w.Logger("web: request base %s left the request tree invalid: %v", id, problems)
		}
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+id, http.StatusSeeOther)
}

// landGate is the landing gate wired to the stores this process already holds. The
// run queue is the web's own open handle, not a path: the server is long-lived and
// the gate must not close it.
func (w *Web) landGate(m *repo.Meta, acl *access.ACL, actor string) landing.Gate {
	return landing.Gate{
		Repo: m.Git(), Name: m.Name, ACL: acl, Actor: actor, Role: acl.RoleFor(actor),
		Runs: func() (*runs.Store, error) { return w.Runs, nil },
		Audit: func(line string) {
			w.audit("web.request.merge", actor, m.Name+" "+line)
		},
	}
}

// MergeRequest lands a change request in the browser: the same operation
// `vole change merge` runs, through the same gate the pre-receive hook applies to a
// push. The branch moves here, so without that call this handler would be the
// easiest way to land an unapproved change.
func (w *Web) MergeRequest(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	if !ctx.canMergeChange() {
		w.refuse(rw, r, "you do not have permission to merge here")
		return
	}
	id := r.PathValue("id")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !req.Open() {
		http.Error(rw, "this change request is not open", http.StatusBadRequest)
		return
	}
	_, err = landing.Land(w.landGate(m, ctx.ACL, ctx.Name), id, ctx.Name, time.Now().UTC())
	if err != nil {
		// The refusal is the answer, so it is shown as written: it names the missing
		// approval, the failing check, or the conflicting path. It is shown *on the
		// page* rather than as bare text, so the reader keeps the conflict block and
		// the diff that explain it.
		if htmxRequest(r) {
			w.render(rw, "request_sidebar", w.requestSidebar(r, m, req, "", err.Error()), 0)
			return
		}
		w.renderRequestPage(rw, r, err.Error(), http.StatusConflict)
		return
	}
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: merge left the request tree invalid: %v", problems)
	}
	// The parameter is how the page knows a landing just happened rather than a
	// reader arriving: it is what makes a one-off celebration possible without
	// replaying it on every visit, reload or shared link.
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+id+"?merged=1", http.StatusSeeOther)
}

// closesField splits the closes input: spaces, commas and newlines all work, because
// the field is one line somebody pasted issue ids into.
func closesField(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

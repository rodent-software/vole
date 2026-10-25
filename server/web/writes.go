package web

// The first browser write path. It is deliberately narrow: an issue, an issue
// comment and a review approval. Each one is built by the same metadata writer
// the CLI uses, so the file format and its validation cannot drift. The
// pre-receive hook still governs pushes; these handlers check the same ACL
// capability before they call a writer.
//
// Every author and approval is taken from the session account, never from a form
// field. That is the whole point of making the browser authenticate.

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/metadata"
)

func (w *Web) CreateIssue(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 2<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.CanDiscuss(pr.account.ID) {
		http.Error(rw, "you do not have permission to file issues here", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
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
	iss, err := metadata.NewIssue(title, body, pr.account.Name, labels, assignees, now)
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	if err := metadata.CreateIssue(m.Git(), iss, pr.account.Name); err != nil {
		http.Error(rw, "cannot create the issue: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.audit("web.issue.create", pr.account.ID, m.Name+" "+iss.ID)
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: issue %s left the metadata tree invalid: %v", iss.ID, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+iss.ID, http.StatusSeeOther)
}

// SetIssueLabels replaces an issue's labels. Labels are shared state, but the
// author may label their own issue; a maintainer may label any issue as triage.
// The form sends existing labels as checkboxes and new ones as free text.
func (w *Web) SetIssueLabels(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	acl, err := m.ACL()
	if err != nil || (!acl.CanTriage(pr.account.ID) && iss.Author != pr.account.Name) {
		http.Error(rw, "you do not have permission to edit these labels", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	labels := normalizeLabelSet(append([]string{r.PostFormValue("labels")}, r.PostForm["label"]...))
	updated, err := metadata.UpdateIssue(m.Git(), id, func(iss *metadata.Issue) error {
		if sameStrings(metadata.NormalizeLabels(iss.Labels), labels) {
			return metadata.ErrNoChange
		}
		iss.Labels = labels
		return nil
	}, pr.account.Name)
	if err != nil && !errors.Is(err, metadata.ErrNoChange) {
		if htmxRequest(r) {
			w.render(rw, "issue_labels", w.issueSidebar(r, m, iss, "", err.Error()), 0)
			return
		}
		http.Error(rw, "cannot update the labels: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.issue.labels", pr.account.ID, m.Name+" "+id+" "+strings.Join(labels, ","))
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
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	acl, err := m.ACL()
	if err != nil || (!acl.CanTriage(pr.account.ID) && iss.Author != pr.account.Name) {
		http.Error(rw, "you do not have permission to edit these assignees", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	assignees := metadata.NormalizeAssignees(append([]string{r.PostFormValue("assignees")}, r.PostForm["assignee"]...))
	// A current assignee may have lost access since being assigned. Keep them in
	// the allowed set so an edit can remove the others without silently dropping
	// that name.
	if bad := unknownNames(assignees, mergeNames(w.assignableAccounts(m), iss.Assignees)); len(bad) > 0 {
		if htmxRequest(r) {
			w.render(rw, "issue_assignees", w.issueSidebar(r, m, iss, "", "unknown or unavailable assignee: "+strings.Join(bad, ", ")), 0)
			return
		}
		http.Error(rw, "unknown or unavailable assignee: "+strings.Join(bad, ", "), http.StatusBadRequest)
		return
	}
	updated, err := metadata.UpdateIssue(m.Git(), id, func(iss *metadata.Issue) error {
		if sameStrings(metadata.NormalizeAssignees(iss.Assignees), assignees) {
			return metadata.ErrNoChange
		}
		iss.Assignees = assignees
		return nil
	}, pr.account.Name)
	if err != nil && !errors.Is(err, metadata.ErrNoChange) {
		if htmxRequest(r) {
			w.render(rw, "issue_assignees", w.issueSidebar(r, m, iss, "", err.Error()), 0)
			return
		}
		http.Error(rw, "cannot update the assignees: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.issue.assignees", pr.account.ID, m.Name+" "+id+" "+strings.Join(assignees, ","))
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

func (w *Web) AddIssueComment(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 2<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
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
	id := r.PathValue("id")
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	body := strings.TrimSpace(r.PostFormValue("body"))
	replyTo := strings.TrimSpace(r.PostFormValue("reply_to"))
	if body == "" {
		if htmxRequest(r) {
			w.render(rw, "issue_thread", w.issueThread(r, m, iss, "a comment needs a body"), 0)
			return
		}
		http.Error(rw, "a comment needs a body", http.StatusBadRequest)
		return
	}
	now := time.Now().UTC()
	c, err := metadata.NewIssueComment(body, pr.account.Name, now)
	if err != nil {
		if htmxRequest(r) {
			w.render(rw, "issue_thread", w.issueThread(r, m, iss, err.Error()), 0)
			return
		}
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	c.ReplyTo = replyTo
	if err := metadata.AddIssueComment(m.Git(), id, c, pr.account.Name); err != nil {
		if htmxRequest(r) {
			w.render(rw, "issue_thread", w.issueThread(r, m, iss, "cannot add the comment: "+err.Error()), 0)
			return
		}
		http.Error(rw, "cannot add the comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.issue.comment", pr.account.ID, m.Name+" "+id+" "+c.ID)
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: comment %s left the metadata tree invalid: %v", c.ID, problems)
	}
	if htmxRequest(r) {
		updated, err := index.LoadIssue(m, id)
		if err != nil {
			w.render(rw, "issue_thread", w.issueThread(r, m, iss, err.Error()), 0)
			return
		}
		w.render(rw, "issue_thread", w.issueThread(r, m, updated, ""), 0)
		return
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+id+"#c-"+c.ID, http.StatusSeeOther)
}

func canManageComment(pr *principal, acl *access.ACL, author string) bool {
	if pr == nil {
		return false
	}
	if pr.account.Name == author {
		return true
	}
	return acl != nil && acl.RoleFor(pr.account.ID).AtLeast(access.Admin)
}

func issueCommentByID(iss *metadata.Issue, id string) *metadata.Comment {
	for i := range iss.Comments {
		if iss.Comments[i].ID == id {
			return &iss.Comments[i]
		}
	}
	return nil
}

func requestCommentByID(req *metadata.Request, id string) *metadata.Comment {
	for i := range req.Comments {
		if req.Comments[i].ID == id {
			return &req.Comments[i]
		}
	}
	return nil
}

// EditIssueComment rewrites one comment. Only its author, or an admin repairing
// a thread, may do so.
func (w *Web) EditIssueComment(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 2<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id, commentID := r.PathValue("id"), r.PathValue("comment")
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	c := issueCommentByID(iss, commentID)
	if c == nil {
		http.NotFound(rw, r)
		return
	}
	acl, _ := m.ACL()
	if !canManageComment(pr, acl, c.Author) {
		http.Error(rw, "only the author or an admin may edit this comment", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	body := strings.TrimSpace(r.PostFormValue("body"))
	if body == "" {
		if htmxRequest(r) {
			w.render(rw, "issue_thread", w.issueThread(r, m, iss, "a comment needs a body"), 0)
			return
		}
		http.Error(rw, "a comment needs a body", http.StatusBadRequest)
		return
	}
	if _, err := metadata.EditIssueComment(m.Git(), id, commentID, body, pr.account.Name); err != nil {
		if htmxRequest(r) {
			w.render(rw, "issue_thread", w.issueThread(r, m, iss, "cannot edit the comment: "+err.Error()), 0)
			return
		}
		http.Error(rw, "cannot edit the comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	detail := m.Name + " " + id + " " + commentID
	if pr.account.Name != c.Author {
		detail += " (author " + c.Author + ", admin override)"
	}
	w.audit("web.issue.comment.edit", pr.account.ID, detail)
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: edit comment %s left the metadata tree invalid: %v", commentID, problems)
	}
	if htmxRequest(r) {
		updated, err := index.LoadIssue(m, id)
		if err != nil {
			w.render(rw, "issue_thread", w.issueThread(r, m, iss, err.Error()), 0)
			return
		}
		w.render(rw, "issue_thread", w.issueThread(r, m, updated, ""), 0)
		return
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+id+"#c-"+commentID, http.StatusSeeOther)
}

// DeleteIssueComment replaces a comment with its tombstone.
func (w *Web) DeleteIssueComment(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id, commentID := r.PathValue("id"), r.PathValue("comment")
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	c := issueCommentByID(iss, commentID)
	if c == nil {
		http.NotFound(rw, r)
		return
	}
	acl, _ := m.ACL()
	if !canManageComment(pr, acl, c.Author) {
		http.Error(rw, "only the author or an admin may delete this comment", http.StatusForbidden)
		return
	}
	if _, err := metadata.DeleteIssueComment(m.Git(), id, commentID, pr.account.Name); err != nil {
		if htmxRequest(r) {
			w.render(rw, "issue_thread", w.issueThread(r, m, iss, "cannot delete the comment: "+err.Error()), 0)
			return
		}
		http.Error(rw, "cannot delete the comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	detail := m.Name + " " + id + " " + commentID
	if pr.account.Name != c.Author {
		detail += " (author " + c.Author + ", admin override)"
	}
	w.audit("web.issue.comment.delete", pr.account.ID, detail)
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: delete comment %s left the metadata tree invalid: %v", commentID, problems)
	}
	if htmxRequest(r) {
		updated, err := index.LoadIssue(m, id)
		if err != nil {
			w.render(rw, "issue_thread", w.issueThread(r, m, iss, err.Error()), 0)
			return
		}
		w.render(rw, "issue_thread", w.issueThread(r, m, updated, ""), 0)
		return
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+id+"#c-"+commentID, http.StatusSeeOther)
}

func (w *Web) ApproveRequest(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 2<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.CanApprove(pr.account.ID) {
		http.Error(rw, "you do not have permission to approve here", http.StatusForbidden)
		return
	}
	id := r.PathValue("id")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	if !req.Open() {
		http.Error(rw, "this change request is not open", http.StatusBadRequest)
		return
	}
	if req.AuthorID == pr.account.ID {
		http.Error(rw, "you cannot approve your own change request", http.StatusForbidden)
		return
	}
	if _, err := metadata.ApproveRequest(m.Git(), id, pr.account.ID, time.Now().UTC(), pr.account.Name); err != nil {
		if htmxRequest(r) {
			w.render(rw, "request_sidebar", w.requestSidebar(r, m, req, "", err.Error()), 0)
			return
		}
		http.Error(rw, "cannot approve: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.approve", pr.account.ID, m.Name+" "+id+" "+req.Head)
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

// audit writes the same tab-separated shape the SSH hook and identity store use.
func (w *Web) audit(action, accountID, detail string) {
	if w.Cfg == nil || w.Cfg.AuditLog() == "" {
		return
	}
	f, err := os.OpenFile(w.Cfg.AuditLog(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	detail = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ").Replace(detail)
	fmt.Fprintf(f, "%s\t%s\t%s\t%s\n", time.Now().UTC().Format(time.RFC3339), action, accountID, detail)
}

// CreateChangeRequest is the browser counterpart of `vole change new`. The head
// is a branch, not a free-form SHA, so a contributor cannot name a commit they
// did not push. For a contributor the branch must be inside their own namespace;
// for write and admin it may be any normal branch.
func (w *Web) CreateChangeRequest(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 2<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.CanOpenRequest(pr.account.ID) {
		http.Error(rw, "you do not have permission to open change requests here", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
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
	headRef := "refs/heads/" + head
	if acl.RoleFor(pr.account.ID) == access.Contributor {
		// A contributor's head must be a branch the hook would let them push. The
		// namespace is the account name, which cannot change, so this agrees with
		// the gate without a roster lookup.
		if !access.IsContributorRef(pr.account.Name, headRef) {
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
	req, err := metadata.NewRequest(title, body, pr.account.Name, pr.account.ID, base, headCommit, time.Now().UTC())
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	if err := metadata.CreateRequest(m.Git(), req, pr.account.Name); err != nil {
		http.Error(rw, "cannot open the change request: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.audit("web.request.create", pr.account.ID, m.Name+" "+req.ID+" "+headCommit)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: request %s left the request tree invalid: %v", req.ID, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+req.ID, http.StatusSeeOther)
}

// ChangeIssueState closes or reopens an issue. The author can do this without a
// maintainer, and a maintainer can do it to anybody's issue: closing your own
// mistake should not need a second person, but triage is a maintainer's job.
func (w *Web) ChangeIssueState(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	state := strings.TrimSpace(r.PostFormValue("state"))
	if state != "open" && state != "closed" {
		http.Error(rw, "state must be open or closed", http.StatusBadRequest)
		return
	}
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	acl, err := m.ACL()
	if err != nil || (!acl.CanTriage(pr.account.ID) && iss.Author != pr.account.Name) {
		http.Error(rw, "you do not have permission to change this issue", http.StatusForbidden)
		return
	}
	_, err = metadata.UpdateIssue(m.Git(), id, func(iss *metadata.Issue) error {
		if iss.State == state {
			return metadata.ErrNoChange
		}
		iss.State = state
		return nil
	}, pr.account.Name)
	if err != nil && !errors.Is(err, metadata.ErrNoChange) {
		http.Error(rw, "cannot change the issue: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.audit("web.issue.state", pr.account.ID, m.Name+" "+id+" "+state)
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: issue state %s left the metadata tree invalid: %v", id, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+id, http.StatusSeeOther)
}

// AddRequestComment is the browser counterpart of `vole change comment`. It uses
// the same writer, so a comment from the web and a comment from a clone are the
// same file with the same ownership rule.
func (w *Web) AddRequestComment(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 2<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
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
	id := r.PathValue("id")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	body := strings.TrimSpace(r.PostFormValue("body"))
	replyTo := strings.TrimSpace(r.PostFormValue("reply_to"))
	path := strings.TrimSpace(r.PostFormValue("path"))
	line, _ := strconv.Atoi(r.PostFormValue("line"))
	side := strings.TrimSpace(r.PostFormValue("side"))
	if side == "" {
		side = "new"
	}
	if replyTo != "" && path != "" {
		if htmxRequest(r) {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, nil,
				"a reply belongs to its parent thread, not a line"), 0)
			return
		}
		http.Error(rw, "a reply belongs to its parent thread, not a line", http.StatusBadRequest)
		return
	}
	var target *commentTarget
	var anchor *metadata.Anchor
	if path != "" {
		target = &commentTarget{Path: path, Line: line, Side: side}
		anchor, err = w.commentAnchor(m, req, path, line, side)
		if err != nil {
			if htmxRequest(r) {
				w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, target, err.Error()), 0)
				return
			}
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if body == "" {
		if htmxRequest(r) {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, target, "a comment needs a body"), 0)
			return
		}
		http.Error(rw, "a comment needs a body", http.StatusBadRequest)
		return
	}
	c, err := metadata.NewRequestComment(body, pr.account.Name, time.Now().UTC())
	if err != nil {
		if htmxRequest(r) {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, target, err.Error()), 0)
			return
		}
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	c.Anchor = anchor
	c.ReplyTo = replyTo
	if err := metadata.AddRequestComment(m.Git(), id, c, pr.account.Name); err != nil {
		if htmxRequest(r) {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, nil, "cannot add the comment: "+err.Error()), 0)
			return
		}
		http.Error(rw, "cannot add the comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.comment", pr.account.ID, m.Name+" "+id+" "+c.ID)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: request comment %s left the request tree invalid: %v", c.ID, problems)
	}
	if htmxRequest(r) {
		updated, err := metadata.GetRequest(m.Git(), id)
		if err != nil {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, nil, err.Error()), 0)
			return
		}
		w.render(rw, "request_discussion", w.requestDiscussion(r, m, updated, nil, ""), 0)
		return
	}
	// An anchored comment belongs to the Files tab, so return to the note beneath
	// its line. A general comment still lands in the conversation thread.
	next := "/r/" + m.Name + "/requests/" + id + "#c-" + c.ID
	if c.Anchor != nil {
		path := w.reviewPathFor(m, req, c.Anchor.Path)
		next = "/r/" + m.Name + "/requests/" + id + "/files/" + pathURL(path) + "#inline-c-" + c.ID
	}
	http.Redirect(rw, r, next, http.StatusSeeOther)
}

// EditRequestComment rewrites one discussion comment. Only its author, or an
// admin repairing a thread, may do so.
func (w *Web) EditRequestComment(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 2<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id, commentID := r.PathValue("id"), r.PathValue("comment")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	c := requestCommentByID(req, commentID)
	if c == nil {
		http.NotFound(rw, r)
		return
	}
	acl, _ := m.ACL()
	if !canManageComment(pr, acl, c.Author) {
		http.Error(rw, "only the author or an admin may edit this comment", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	body := strings.TrimSpace(r.PostFormValue("body"))
	if body == "" {
		if htmxRequest(r) {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, nil, "a comment needs a body"), 0)
			return
		}
		http.Error(rw, "a comment needs a body", http.StatusBadRequest)
		return
	}
	if _, err := metadata.EditRequestComment(m.Git(), id, commentID, body, pr.account.Name); err != nil {
		if htmxRequest(r) {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, nil, "cannot edit the comment: "+err.Error()), 0)
			return
		}
		http.Error(rw, "cannot edit the comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	detail := m.Name + " " + id + " " + commentID
	if pr.account.Name != c.Author {
		detail += " (author " + c.Author + ", admin override)"
	}
	w.audit("web.request.comment.edit", pr.account.ID, detail)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: edit comment %s left the metadata tree invalid: %v", commentID, problems)
	}
	if htmxRequest(r) {
		updated, err := metadata.GetRequest(m.Git(), id)
		if err != nil {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, nil, err.Error()), 0)
			return
		}
		w.render(rw, "request_discussion", w.requestDiscussion(r, m, updated, nil, ""), 0)
		return
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+id+"#c-"+commentID, http.StatusSeeOther)
}

// DeleteRequestComment replaces a discussion comment with its tombstone.
func (w *Web) DeleteRequestComment(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id, commentID := r.PathValue("id"), r.PathValue("comment")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	c := requestCommentByID(req, commentID)
	if c == nil {
		http.NotFound(rw, r)
		return
	}
	acl, _ := m.ACL()
	if !canManageComment(pr, acl, c.Author) {
		http.Error(rw, "only the author or an admin may delete this comment", http.StatusForbidden)
		return
	}
	if _, err := metadata.DeleteRequestComment(m.Git(), id, commentID, pr.account.Name); err != nil {
		if htmxRequest(r) {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, nil, "cannot delete the comment: "+err.Error()), 0)
			return
		}
		http.Error(rw, "cannot delete the comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	detail := m.Name + " " + id + " " + commentID
	if pr.account.Name != c.Author {
		detail += " (author " + c.Author + ", admin override)"
	}
	w.audit("web.request.comment.delete", pr.account.ID, detail)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: delete comment %s left the metadata tree invalid: %v", commentID, problems)
	}
	if htmxRequest(r) {
		updated, err := metadata.GetRequest(m.Git(), id)
		if err != nil {
			w.render(rw, "request_discussion", w.requestDiscussion(r, m, req, nil, err.Error()), 0)
			return
		}
		w.render(rw, "request_discussion", w.requestDiscussion(r, m, updated, nil, ""), 0)
		return
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+id+"#c-"+commentID, http.StatusSeeOther)
}

// ChangeRequestState closes or reopens a change request. Closing is not merging:
// it records that the proposal was withdrawn, and a closed request can be
// reopened without losing its discussion or approvals.
func (w *Web) ChangeRequestState(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(rw, r.Body, 1<<20)
	if !w.checkCSRF(r) {
		http.Error(rw, "bad request", http.StatusForbidden)
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	req, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	acl, err := m.ACL()
	if err != nil || (!acl.CanTriage(pr.account.ID) && req.AuthorID != pr.account.ID) {
		http.Error(rw, "you do not have permission to change this change request", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	state := strings.TrimSpace(r.PostFormValue("state"))
	if state != "open" && state != "closed" {
		http.Error(rw, "state must be open or closed", http.StatusBadRequest)
		return
	}
	if _, err := metadata.SetRequestState(m.Git(), id, state, pr.account.Name); err != nil {
		http.Error(rw, "cannot change the change request: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.audit("web.request.state", pr.account.ID, m.Name+" "+id+" "+state)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: request state %s left the request tree invalid: %v", id, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+id, http.StatusSeeOther)
}

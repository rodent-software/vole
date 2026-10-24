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
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/access"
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
	now := time.Now().UTC()
	iss, err := metadata.NewIssue(title, body, pr.account.Name, nil, nil, now)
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
	if err := r.ParseForm(); err != nil {
		http.Error(rw, "cannot read the form", http.StatusBadRequest)
		return
	}
	body := strings.TrimSpace(r.PostFormValue("body"))
	if body == "" {
		http.Error(rw, "a comment needs a body", http.StatusBadRequest)
		return
	}
	now := time.Now().UTC()
	c, err := metadata.NewIssueComment(body, pr.account.Name, now)
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	if err := metadata.AddIssueComment(m.Git(), id, c, pr.account.Name); err != nil {
		http.Error(rw, "cannot add the comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.issue.comment", pr.account.ID, m.Name+" "+id+" "+c.ID)
	if problems := metadata.ValidateIssues(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: comment %s left the metadata tree invalid: %v", c.ID, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+id+"#c-"+c.ID, http.StatusSeeOther)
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
		http.Error(rw, "cannot approve: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.approve", pr.account.ID, m.Name+" "+id+" "+req.Head)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: approval left the request tree invalid: %v", problems)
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

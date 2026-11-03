package web

// Editing what an issue or a change says.
//
// The operation is the same on both surfaces: replace the title and the
// description through the metadata writer, leaving the discussion, labels,
// assignees, and review state alone. The two surfaces differ only in which writer
// runs and where the page lives, so they share one form and one refusal shape.

import (
	"errors"
	"net/http"
	"strings"

	voleid "github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// detailsForm is the data the edit page and a refused write share: the prose to
// put back in the fields, the record it belongs to, and the reason it did not
// save. Keeping the typed values here is what lets a correction keep its work.
type detailsForm struct {
	Page
	Name        string
	ID          string
	Title       string
	Description string
	Error       string
}

// detailsData builds the form and names the page the same way the item's own
// page does: the number and current title first, then Edit, then the repository.
func (w *Web) detailsData(r *http.Request, m *repo.Meta, id, title, description, errMsg string) detailsForm {
	number := 0
	if w.Index != nil {
		if err := w.ensureIndex(memoOf(r), m); err == nil {
			number, _, _ = w.Index.Number(m.ID, id)
		}
	}
	return detailsForm{
		Page:        w.page(r, numberedTitle(number, title, "edit", m.Name)),
		Name:        m.Name,
		ID:          id,
		Title:       title,
		Description: description,
		Error:       errMsg,
	}
}

// IssueEditPage serves the form that rewrites an issue's title and description.
// Only its author and a maintainer may open it, which is the same rule the write
// handler and the push boundary apply.
func (w *Web) IssueEditPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if _, ok := w.requireHTMLUser(rw, r); !ok {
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
	acl, _ := m.ACL()
	if !canTriage(acl, w.accountName(r), iss.Author) {
		http.Error(rw, "only the author or a maintainer may edit this issue", http.StatusForbidden)
		return
	}
	w.render(rw, "issue_edit", w.detailsData(r, m, id, iss.Title, iss.Description, ""), 0)
}

// UpdateIssueDetails saves the issue edit page. A blank title is refused before
// the writer runs, so the reader gets the form's own words rather than a
// validation error from the file format.
func (w *Web) UpdateIssueDetails(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxFormBody)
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
		w.refuse(rw, r, "you do not have permission to edit this issue")
		return
	}
	title := strings.TrimSpace(r.PostFormValue("title"))
	description := strings.TrimSpace(r.PostFormValue("body"))
	form := func(msg string) (string, any) {
		return "issue_edit", w.detailsData(r, m, id, title, description, msg)
	}
	if title == "" {
		w.fail(rw, r, http.StatusBadRequest, "an issue needs a title", form)
		return
	}
	_, err = metadata.UpdateIssue(m.Git(), id, func(cur *metadata.Issue) error {
		if cur.Title == title && cur.Description == description {
			return metadata.ErrNoChange
		}
		cur.Title, cur.Description = title, description
		return nil
	}, ctx.Name)
	if err != nil && !errors.Is(err, metadata.ErrNoChange) {
		w.fail(rw, r, http.StatusBadRequest, "cannot update the issue: "+err.Error(), form)
		return
	}
	w.audit("web.issue.edit", ctx.Name, m.Name, id)
	http.Redirect(rw, r, "/r/"+m.Name+"/issues/"+id, http.StatusSeeOther)
}

// RequestEditPage serves the form that rewrites a change's title and description.
// The prose is not part of what an approval names, so an open, closed, or merged
// change may all be corrected by its author or a maintainer.
func (w *Web) RequestEditPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if _, ok := w.requireHTMLUser(rw, r); !ok {
		return
	}
	id := r.PathValue("id")
	if !voleid.Valid(id) {
		w.notFound(rw, r)
		return
	}
	req, err := w.requestAt(memoOf(r), m, id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	acl, _ := m.ACL()
	if !canTriage(acl, w.accountName(r), req.Author) {
		http.Error(rw, "only the author or a maintainer may edit this change", http.StatusForbidden)
		return
	}
	w.render(rw, "request_edit", w.detailsData(r, m, id, req.Title, req.Description, ""), 0)
}

// UpdateRequestDetails saves the change edit page. The writer validates the whole
// record, and the page checks the metadata tree afterwards like every other write
// that touches a change.
func (w *Web) UpdateRequestDetails(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, maxFormBody)
	if !ok {
		return
	}
	m := ctx.Repo
	id := r.PathValue("id")
	req, err := w.requestAt(memoOf(r), m, id)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	if !ctx.canTriage(req.Author) {
		w.refuse(rw, r, "you do not have permission to edit this change")
		return
	}
	title := strings.TrimSpace(r.PostFormValue("title"))
	description := strings.TrimSpace(r.PostFormValue("body"))
	form := func(msg string) (string, any) {
		return "request_edit", w.detailsData(r, m, id, title, description, msg)
	}
	if title == "" {
		w.fail(rw, r, http.StatusBadRequest, "a change needs a title", form)
		return
	}
	if _, err := metadata.SetRequestDetails(m.Git(), id, title, description, ctx.Name); err != nil {
		w.fail(rw, r, http.StatusBadRequest, "cannot update the change: "+err.Error(), form)
		return
	}
	w.audit("web.request.edit", ctx.Name, m.Name, id)
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: request edit %s left the request tree invalid: %v", id, problems)
	}
	http.Redirect(rw, r, "/r/"+m.Name+"/requests/"+id, http.StatusSeeOther)
}

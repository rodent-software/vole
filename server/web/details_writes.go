package web

// Editing what an issue or a change says.
//
// The operation is the same on both surfaces: replace the title or the
// description through the metadata writer, leaving the discussion, labels,
// assignees, and review state alone. The two surfaces share the in-place forms
// and their refusal shapes; the standalone /edit page stays as the no-script
// fallback.

import (
	"errors"
	"net/http"
	"strings"

	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// fieldEdit is one in-place field: whether it is open, what the reader typed, and
// why a write was refused. The title and description carry one each because they
// are separate controls now; saving one must not replace or reopen the other.
type fieldEdit struct {
	Active bool
	Value  string
	Error  string
}

// detailsEdit is the in-place state of the heading and description card on an
// issue or change page. A full page leaves it zero.
type detailsEdit struct {
	Title       fieldEdit
	Description fieldEdit
	// Inline says this page carries the title and description forms. The change
	// head is also used on the Files and Runs tabs, which do not, so their title
	// pencil stays an ordinary link to the standalone page.
	Inline bool
}

// issueDetailsView is the data for an issue page fragment: the heading or the
// description card, depending on which template renders it.
func (w *Web) issueDetailsView(r *http.Request, m *repo.Meta, iss *metadata.Issue, edit detailsEdit) issuePageView {
	sidebar := w.issueSidebar(r, m, iss, "")
	sidebar.Details = edit
	base := issueAttachmentBase(m.Name, iss.ID)
	return issuePageView{
		issueSidebarView: sidebar,
		Description:      w.renderMarkdownWithAttachments(m.Name, iss.Description, base),
		Attachments:      attachmentViews(iss.Attachments, base),
	}
}

// requestDetailsView is the change page's counterpart to issueDetailsView.
func (w *Web) requestDetailsView(r *http.Request, m *repo.Meta, req *metadata.Request, edit detailsEdit) requestPageView {
	edit.Inline = true
	sidebar := w.requestSidebar(r, m, req, "", "")
	sidebar.Details = edit
	base := requestAttachmentBase(m.Name, req.ID)
	return requestPageView{
		requestSidebarView: sidebar,
		Tab:                "conversation",
		Description:        w.renderMarkdownWithAttachments(m.Name, req.Description, base),
		Attachments:        attachmentViews(req.Attachments, base),
	}
}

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

// UpdateIssueDetails walks the two in-place forms on the issue page and the
// combined form on the standalone page. A title-only or description-only write
// leaves the other field as the file has it now, so a draft in the other editor
// is not overwritten by a save the reader did not make.
func (w *Web) UpdateIssueDetails(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, w.formBodyLimit(r, maxFormBody))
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
	field := strings.TrimSpace(r.PostFormValue("field"))
	title := strings.TrimSpace(r.PostFormValue("title"))
	description := strings.TrimSpace(r.PostFormValue("body"))
	titleFragment := func(msg string) (string, any) {
		return "issue_head", w.issueDetailsView(r, m, iss, detailsEdit{
			Title: fieldEdit{Active: true, Value: title, Error: msg},
		})
	}
	bodyFragment := func(msg string) (string, any) {
		return "issue_description", w.issueDetailsView(r, m, iss, detailsEdit{
			Description: fieldEdit{Active: true, Value: description, Error: msg},
		})
	}
	fullFragment := func(msg string) (string, any) {
		return "issue_edit", w.detailsData(r, m, id, title, description, msg)
	}
	switch field {
	case "title":
		if title == "" {
			w.fail(rw, r, http.StatusBadRequest, "an issue needs a title", titleFragment)
			return
		}
		updated, err := metadata.UpdateIssue(m.Git(), id, func(cur *metadata.Issue) error {
			if cur.Title == title {
				return metadata.ErrNoChange
			}
			cur.Title = title
			return nil
		}, ctx.Name)
		if err != nil && !errors.Is(err, metadata.ErrNoChange) {
			w.fail(rw, r, http.StatusBadRequest, "cannot update the issue: "+err.Error(), titleFragment)
			return
		}
		w.audit("web.issue.edit", ctx.Name, m.Name, id)
		if !htmxRequest(r) {
			http.Redirect(rw, r, "/"+m.Name+"/issues/"+id, http.StatusSeeOther)
			return
		}
		if updated == nil {
			updated = iss
		}
		w.render(rw, "issue_head", w.issueDetailsView(r, m, updated, detailsEdit{}), 0)
	case "body":
		updated, err := metadata.UpdateIssue(m.Git(), id, func(cur *metadata.Issue) error {
			if cur.Description == description {
				return metadata.ErrNoChange
			}
			cur.Description = description
			return nil
		}, ctx.Name)
		if err != nil && !errors.Is(err, metadata.ErrNoChange) {
			w.fail(rw, r, http.StatusBadRequest, "cannot update the issue: "+err.Error(), bodyFragment)
			return
		}
		w.audit("web.issue.edit", ctx.Name, m.Name, id)
		if arts, aerr := w.readUploadedAttachments(r, m); aerr != nil {
			w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+aerr.Error(), bodyFragment)
			return
		} else if len(arts) > 0 {
			if aerr := metadata.WriteIssueAttachments(m.Git(), id, "", arts,
				"issue: attach files (web)", ctx.Name); aerr != nil {
				w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+aerr.Error(), bodyFragment)
				return
			}
			if fresh, ferr := index.LoadIssue(m, id); ferr == nil {
				updated = fresh
			}
		}
		if !htmxRequest(r) {
			http.Redirect(rw, r, "/"+m.Name+"/issues/"+id, http.StatusSeeOther)
			return
		}
		if updated == nil {
			updated = iss
		}
		w.render(rw, "issue_description", w.issueDetailsView(r, m, updated, detailsEdit{}), 0)
	default:
		if field != "" {
			w.fail(rw, r, http.StatusBadRequest, "unknown part of the issue to edit", nil)
			return
		}
		if title == "" {
			w.fail(rw, r, http.StatusBadRequest, "an issue needs a title", fullFragment)
			return
		}
		_, err := metadata.UpdateIssue(m.Git(), id, func(cur *metadata.Issue) error {
			if cur.Title == title && cur.Description == description {
				return metadata.ErrNoChange
			}
			cur.Title, cur.Description = title, description
			return nil
		}, ctx.Name)
		if err != nil && !errors.Is(err, metadata.ErrNoChange) {
			w.fail(rw, r, http.StatusBadRequest, "cannot update the issue: "+err.Error(), fullFragment)
			return
		}
		w.audit("web.issue.edit", ctx.Name, m.Name, id)
		if arts, aerr := w.readUploadedAttachments(r, m); aerr != nil {
			w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+aerr.Error(), fullFragment)
			return
		} else if len(arts) > 0 {
			if aerr := metadata.WriteIssueAttachments(m.Git(), id, "", arts,
				"issue: attach files (web)", ctx.Name); aerr != nil {
				w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+aerr.Error(), fullFragment)
				return
			}
		}
		http.Redirect(rw, r, "/"+m.Name+"/issues/"+id, http.StatusSeeOther)
	}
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

// UpdateRequestDetails walks the two in-place forms on the change page and the
// combined form on the standalone page. The writer validates the whole record,
// and the tree is checked afterwards like every other write that touches a
// change.
func (w *Web) UpdateRequestDetails(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, w.formBodyLimit(r, maxFormBody))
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
	field := strings.TrimSpace(r.PostFormValue("field"))
	title := strings.TrimSpace(r.PostFormValue("title"))
	description := strings.TrimSpace(r.PostFormValue("body"))
	titleFragment := func(msg string) (string, any) {
		return "request_title_head", w.requestDetailsView(r, m, req, detailsEdit{
			Title: fieldEdit{Active: true, Value: title, Error: msg},
		})
	}
	bodyFragment := func(msg string) (string, any) {
		return "request_description", w.requestDetailsView(r, m, req, detailsEdit{
			Description: fieldEdit{Active: true, Value: description, Error: msg},
		})
	}
	fullFragment := func(msg string) (string, any) {
		return "request_edit", w.detailsData(r, m, id, title, description, msg)
	}
	switch field {
	case "title":
		if title == "" {
			w.fail(rw, r, http.StatusBadRequest, "a change needs a title", titleFragment)
			return
		}
		updated, err := metadata.SetRequestDetails(m.Git(), id, title, req.Description, ctx.Name)
		if err != nil {
			w.fail(rw, r, http.StatusBadRequest, "cannot update the change: "+err.Error(), titleFragment)
			return
		}
		w.audit("web.request.edit", ctx.Name, m.Name, id)
		w.checkRequestsAfterEdit(m, id)
		if !htmxRequest(r) {
			http.Redirect(rw, r, "/"+m.Name+"/changes/"+id, http.StatusSeeOther)
			return
		}
		if updated == nil {
			updated = req
		}
		w.render(rw, "request_title_head", w.requestDetailsView(r, m, updated, detailsEdit{}), 0)
	case "body":
		updated, err := metadata.SetRequestDetails(m.Git(), id, req.Title, description, ctx.Name)
		if err != nil {
			w.fail(rw, r, http.StatusBadRequest, "cannot update the change: "+err.Error(), bodyFragment)
			return
		}
		w.audit("web.request.edit", ctx.Name, m.Name, id)
		if arts, aerr := w.readUploadedAttachments(r, m); aerr != nil {
			w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+aerr.Error(), bodyFragment)
			return
		} else if len(arts) > 0 {
			if aerr := metadata.WriteRequestAttachments(m.Git(), id, "", arts,
				"request: attach files (web)", ctx.Name); aerr != nil {
				w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+aerr.Error(), bodyFragment)
				return
			}
			if fresh, ferr := w.requestAt(nil, m, id); ferr == nil {
				updated = fresh
			}
		}
		w.checkRequestsAfterEdit(m, id)
		if !htmxRequest(r) {
			http.Redirect(rw, r, "/"+m.Name+"/changes/"+id, http.StatusSeeOther)
			return
		}
		if updated == nil {
			updated = req
		}
		w.render(rw, "request_description", w.requestDetailsView(r, m, updated, detailsEdit{}), 0)
	default:
		if field != "" {
			w.fail(rw, r, http.StatusBadRequest, "unknown part of the change to edit", nil)
			return
		}
		if title == "" {
			w.fail(rw, r, http.StatusBadRequest, "a change needs a title", fullFragment)
			return
		}
		if _, err := metadata.SetRequestDetails(m.Git(), id, title, description, ctx.Name); err != nil {
			w.fail(rw, r, http.StatusBadRequest, "cannot update the change: "+err.Error(), fullFragment)
			return
		}
		w.audit("web.request.edit", ctx.Name, m.Name, id)
		if arts, aerr := w.readUploadedAttachments(r, m); aerr != nil {
			w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+aerr.Error(), fullFragment)
			return
		} else if len(arts) > 0 {
			if aerr := metadata.WriteRequestAttachments(m.Git(), id, "", arts,
				"request: attach files (web)", ctx.Name); aerr != nil {
				w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+aerr.Error(), fullFragment)
				return
			}
		}
		w.checkRequestsAfterEdit(m, id)
		http.Redirect(rw, r, "/"+m.Name+"/changes/"+id, http.StatusSeeOther)
	}
}

// checkRequestsAfterEdit logs a request tree the writer left invalid. It is a
// report, not a refusal: the edit committed, and the next write will say what is
// wrong.
func (w *Web) checkRequestsAfterEdit(m *repo.Meta, id string) {
	if problems := metadata.ValidateRequests(m.Git(), metadata.Ref); len(problems) > 0 {
		w.Logger("web: request edit %s left the request tree invalid: %v", id, problems)
	}
}

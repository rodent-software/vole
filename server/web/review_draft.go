package web

// Server-side review drafts.
//
// The review composer is one workflow on every tab: the summary and decision
// are saved to the account's draft, inline comments on the Files tab are staged
// into the same draft with their attachments, and submission turns the whole
// draft into one review. There is no browser-only staging keyed by head, so a
// reload, another tab, or another browser sees the same pending review.

import (
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

const draftFetchHeader = "X-Vole-Draft"

type reviewDraftCommentView struct {
	ID             string
	Path           string
	Line           int
	Side           string
	Body           string
	BodyHTML       template.HTML
	AttachmentBase string
	Attachments    []attachmentView
}

type reviewDraftView struct {
	Exists    bool
	Base      string
	Head      string
	HeadShort string
	State     string
	Summary   string
	Updated   time.Time
	Stale     bool
	Comments  []reviewDraftCommentView
	Count     int
}

type reviewPanelView struct {
	Name        string
	AccountName string
	Request     *metadata.Request
	CSRF        string
	CanApprove  bool
	Next        string
	Draft       *reviewDraftView
}

func draftCommentAttachmentBase(repoName, requestID, commentID string) string {
	return "/" + repoName + "/changes/" + requestID + "/draft/comments/" + commentID + "/attachments"
}

// newReviewPanel builds the visible review staging panel for the current account.
func (w *Web) newReviewPanel(r *http.Request, m *repo.Meta, req *metadata.Request, canApprove bool, next string) *reviewPanelView {
	panel := &reviewPanelView{
		Name:        m.Name,
		AccountName: w.accountName(r),
		Request:     req,
		CSRF:        w.page(r, "").CSRF,
		CanApprove:  canApprove,
		Next:        next,
		Draft: &reviewDraftView{
			Base: req.Base, Head: req.Head, HeadShort: shortCommit(req.Head),
			State: metadata.ReviewStateCommented,
		},
	}
	who := w.accountName(r)
	if who == "" {
		return panel
	}
	head, err := w.metadataHead(memoOf(r), m)
	if err != nil || head == "" {
		return panel
	}
	draft, found, err := metadata.LoadReviewDraftAt(m.Git(), head, req.ID, who)
	if err != nil {
		if w.Logger != nil {
			w.Logger("review draft %s/%s: %v", m.Name, req.ID, err)
		}
		return panel
	}
	if !found || draft == nil {
		return panel
	}
	v := &reviewDraftView{
		Exists:    true,
		Base:      draft.Base,
		Head:      draft.Head,
		HeadShort: shortCommit(draft.Head),
		State:     draft.State,
		Summary:   draft.Summary,
		Updated:   draft.Updated,
		Stale:     draft.Head != req.Head || (draft.Base != "" && draft.Base != req.Base),
		Count:     len(draft.Comments),
	}
	for _, c := range draft.Comments {
		base := draftCommentAttachmentBase(m.Name, req.ID, c.ID)
		v.Comments = append(v.Comments, reviewDraftCommentView{
			ID: c.ID, Path: c.Path, Line: c.Line, Side: c.Side, Body: c.Body,
			BodyHTML:       w.renderMarkdownWithAttachments(m.Name, c.Body, base),
			AttachmentBase: base,
			Attachments:    attachmentViews(c.Attachments, base),
		})
	}
	panel.Draft = v
	return panel
}

func (w *Web) draftContext(rw http.ResponseWriter, r *http.Request, maxBody int64) (*writeContext, *metadata.Request, bool) {
	ctx, ok := w.beginWrite(rw, r, maxBody)
	if !ok {
		return nil, nil, false
	}
	if !ctx.canDiscuss() {
		w.refuse(rw, r, "you do not have permission to review here")
		return nil, nil, false
	}
	req, err := w.requestAt(memoOf(r), ctx.Repo, r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return nil, nil, false
	}
	return ctx, req, true
}

func draftReturnURL(r *http.Request, m *repo.Meta, requestID, fallback string) string {
	if next, ok := safeDraftNext(r.PostFormValue("next"), m.Name, requestID); ok {
		return next
	}
	if ref := r.Header.Get("Referer"); ref != "" {
		if u, err := url.Parse(ref); err == nil {
			if next, ok := safeDraftNext(u.RequestURI(), m.Name, requestID); ok {
				return next
			}
		}
	}
	if next, ok := safeDraftNext(fallback, m.Name, requestID); ok {
		return next
	}
	return "/" + m.Name + "/changes/" + requestID
}

func safeDraftNext(next, repoName, requestID string) (string, bool) {
	next = strings.TrimSpace(next)
	if next == "" || strings.ContainsAny(next, "\\\r\n") {
		return "", false
	}
	prefix := "/" + repoName + "/changes/" + requestID
	if !strings.HasPrefix(next, prefix) {
		return "", false
	}
	if len(next) > len(prefix) {
		switch next[len(prefix)] {
		case '/', '?', '#':
		default:
			return "", false
		}
	}
	return next, true
}

// SaveReviewDraft persists the decision and Markdown summary on the draft.
// It is the action of the Save draft button and the debounced autosave target.
func (w *Web) SaveReviewDraft(rw http.ResponseWriter, r *http.Request) {
	ctx, req, ok := w.draftContext(rw, r, maxFormBody)
	if !ok {
		return
	}
	m := ctx.Repo
	state := strings.TrimSpace(r.PostFormValue("state"))
	if state == "" {
		state = metadata.ReviewStateCommented
	}
	if !metadata.ValidReviewState(state) {
		http.Error(rw, "review state must be commented, changes_requested, approved, or dismissed", http.StatusBadRequest)
		return
	}
	if state == metadata.ReviewStateApproved {
		if !ctx.canApproveChange() {
			w.refuse(rw, r, "you do not have permission to approve here")
			return
		}
		if ctx.Name == req.Author {
			http.Error(rw, "you cannot approve your own change", http.StatusForbidden)
			return
		}
	}
	if state == metadata.ReviewStateDismissed && !ctx.canApproveChange() {
		w.refuse(rw, r, "you do not have permission to withdraw an approval here")
		return
	}
	summary := r.PostFormValue("summary")
	base := strings.TrimSpace(r.PostFormValue("base"))
	head := strings.TrimSpace(r.PostFormValue("head"))
	if base == "" {
		base = req.Base
	}
	if head == "" {
		head = req.Head
	}
	if err := metadata.SaveReviewDraft(m.Git(), req.ID, ctx.Name, base, head, state, summary, ctx.Name, time.Now().UTC()); err != nil {
		http.Error(rw, "cannot save the review draft: "+err.Error(), http.StatusBadRequest)
		return
	}
	if r.Header.Get(draftFetchHeader) == "autosave" {
		rw.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(rw, r, draftReturnURL(r, m, req.ID, ""), http.StatusSeeOther)
}

// RequestReviewDraftPanel answers the review panel fragment so the browser can
// swap it after staging, editing, or removing a draft comment.
func (w *Web) RequestReviewDraftPanel(rw http.ResponseWriter, r *http.Request) {
	if _, ok := w.requireHTMLUser(rw, r); !ok {
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	req, err := w.requestAt(memoOf(r), m, r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	acl, err := m.ACL()
	if err != nil {
		w.serverError(rw, r, "cannot read the access rules: "+err.Error())
		return
	}
	who := w.accountName(r)
	if !canDiscuss(acl, who) {
		http.Error(rw, "you do not have permission to review here", http.StatusForbidden)
		return
	}
	next, ok := safeDraftNext(r.URL.Query().Get("next"), m.Name, req.ID)
	if !ok {
		next = "/" + m.Name + "/changes/" + req.ID
	}
	canApprove := req.Open() && canApproveRequest(acl, who, req.Author)
	w.render(rw, "review_submit", w.newReviewPanel(r, m, req, canApprove, next), 0)
}

// StageRequestReviewComment appends an inline comment to the account's draft.
// It works from a normal multipart form post (the no-script path) and from the
// browser's fetch path, which asks for an empty response and refreshes the panel.
func (w *Web) StageRequestReviewComment(rw http.ResponseWriter, r *http.Request) {
	ctx, req, ok := w.draftContext(rw, r, w.formBodyLimit(r, maxFormBody))
	if !ok {
		return
	}
	m := ctx.Repo
	path := strings.TrimSpace(r.PostFormValue("path"))
	side := strings.TrimSpace(r.PostFormValue("side"))
	if side == "" {
		side = "new"
	}
	line, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("line")))
	if err != nil || path == "" || line <= 0 || (side != "new" && side != "old") {
		http.Error(rw, "choose a line to comment on", http.StatusBadRequest)
		return
	}
	if _, err := w.commentAnchor(m, req, path, line, side); err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	draft, found, err := metadata.LoadReviewDraft(m.Git(), req.ID, ctx.Name)
	if err != nil {
		http.Error(rw, "cannot read the review draft: "+err.Error(), http.StatusBadRequest)
		return
	}
	if found && (draft.Head != req.Head || (draft.Base != "" && draft.Base != req.Base)) {
		http.Error(rw, "this review draft targets an older base or head; move it to the current head or discard it before adding comments", http.StatusConflict)
		return
	}
	body := strings.TrimSpace(r.PostFormValue("body"))
	if body == "" {
		http.Error(rw, "a review comment needs a body", http.StatusBadRequest)
		return
	}
	comment, err := metadata.NewReviewDraftComment(body, ctx.Name, path, line, side, time.Now().UTC())
	if err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	arts, err := w.readUploadedAttachments(r, m)
	if err != nil {
		http.Error(rw, "cannot attach files: "+err.Error(), http.StatusBadRequest)
		return
	}
	comment.Attachments = arts
	if err := metadata.StageReviewDraftComment(m.Git(), req.ID, ctx.Name, req.Base, req.Head, comment, ctx.Name, time.Now().UTC()); err != nil {
		http.Error(rw, "cannot stage the review comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.review.draft.comment", ctx.Name, m.Name, req.ID+" "+comment.ID+" "+path+":"+strconv.Itoa(line))
	if r.Header.Get(draftFetchHeader) == "fetch" {
		rw.WriteHeader(http.StatusNoContent)
		return
	}
	fallback := "/" + m.Name + "/changes/" + req.ID + "/files/" + pathURL(path)
	http.Redirect(rw, r, draftReturnURL(r, m, req.ID, fallback), http.StatusSeeOther)
}

// EditRequestReviewDraftComment replaces a staged comment's body and adds any
// newly selected attachments, keeping the ones already staged.
func (w *Web) EditRequestReviewDraftComment(rw http.ResponseWriter, r *http.Request) {
	ctx, req, ok := w.draftContext(rw, r, w.formBodyLimit(r, maxFormBody))
	if !ok {
		return
	}
	m := ctx.Repo
	commentID := r.PathValue("comment")
	if !validID(commentID) {
		w.notFound(rw, r)
		return
	}
	draft, found, err := metadata.LoadReviewDraft(m.Git(), req.ID, ctx.Name)
	if err != nil {
		http.Error(rw, "cannot read the review draft: "+err.Error(), http.StatusBadRequest)
		return
	}
	if found && (draft.Head != req.Head || (draft.Base != "" && draft.Base != req.Base)) {
		http.Error(rw, "this review draft targets an older base or head; move it to the current head or discard it before changing comments", http.StatusConflict)
		return
	}
	body := strings.TrimSpace(r.PostFormValue("body"))
	if body == "" {
		http.Error(rw, "a review comment needs a body", http.StatusBadRequest)
		return
	}
	arts, err := w.readUploadedAttachments(r, m)
	if err != nil {
		http.Error(rw, "cannot attach files: "+err.Error(), http.StatusBadRequest)
		return
	}
	if err := metadata.UpdateReviewDraftComment(m.Git(), req.ID, ctx.Name, commentID, body, arts, ctx.Name, time.Now().UTC()); err != nil {
		http.Error(rw, "cannot update the staged review comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.review.draft.comment.edit", ctx.Name, m.Name, req.ID+" "+commentID)
	if r.Header.Get(draftFetchHeader) == "fetch" {
		rw.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(rw, r, draftReturnURL(r, m, req.ID, ""), http.StatusSeeOther)
}

// DeleteRequestReviewDraftComment removes one staged comment and its attachments.
func (w *Web) DeleteRequestReviewDraftComment(rw http.ResponseWriter, r *http.Request) {
	ctx, req, ok := w.draftContext(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	commentID := r.PathValue("comment")
	if !validID(commentID) {
		w.notFound(rw, r)
		return
	}
	if err := metadata.DeleteReviewDraftComment(m.Git(), req.ID, ctx.Name, commentID, ctx.Name, time.Now().UTC()); err != nil {
		http.Error(rw, "cannot remove the staged review comment: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.review.draft.comment.delete", ctx.Name, m.Name, req.ID+" "+commentID)
	http.Redirect(rw, r, draftReturnURL(r, m, req.ID, ""), http.StatusSeeOther)
}

// DeleteRequestReviewDraftAttachment removes one attachment from a staged comment.
func (w *Web) DeleteRequestReviewDraftAttachment(rw http.ResponseWriter, r *http.Request) {
	ctx, req, ok := w.draftContext(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	commentID := r.PathValue("comment")
	if !validID(commentID) {
		w.notFound(rw, r)
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" {
		http.Error(rw, "choose an attachment to remove", http.StatusBadRequest)
		return
	}
	if err := metadata.RemoveReviewDraftAttachment(m.Git(), req.ID, ctx.Name, commentID, name, ctx.Name, time.Now().UTC()); err != nil {
		http.Error(rw, "cannot remove the attachment: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.review.draft.attachment.delete", ctx.Name, m.Name, req.ID+" "+commentID+" "+name)
	http.Redirect(rw, r, draftReturnURL(r, m, req.ID, ""), http.StatusSeeOther)
}

// RetargetRequestReviewDraft explicitly moves a stale draft to the request's
// current base and head.
func (w *Web) RetargetRequestReviewDraft(rw http.ResponseWriter, r *http.Request) {
	ctx, req, ok := w.draftContext(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	if err := metadata.RetargetReviewDraft(m.Git(), req.ID, ctx.Name, req.Base, req.Head, ctx.Name, time.Now().UTC()); err != nil {
		http.Error(rw, "cannot move the review draft: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.review.draft.retarget", ctx.Name, m.Name, req.ID+" "+req.Base+" "+req.Head)
	http.Redirect(rw, r, draftReturnURL(r, m, req.ID, ""), http.StatusSeeOther)
}

// DiscardRequestReviewDraft deletes the account's pending review draft.
func (w *Web) DiscardRequestReviewDraft(rw http.ResponseWriter, r *http.Request) {
	ctx, req, ok := w.draftContext(rw, r, maxSmallForm)
	if !ok {
		return
	}
	m := ctx.Repo
	if err := metadata.DeleteReviewDraft(m.Git(), req.ID, ctx.Name, ctx.Name); err != nil {
		http.Error(rw, "cannot discard the review draft: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.review.draft.discard", ctx.Name, m.Name, req.ID)
	http.Redirect(rw, r, draftReturnURL(r, m, req.ID, ""), http.StatusSeeOther)
}

// RequestDraftAttachment serves an attachment staged on the current account's
// review draft. Drafts are private to the account writing them, so only that
// account can download the preview.
func (w *Web) RequestDraftAttachment(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	who := w.accountName(r)
	if who == "" {
		w.notFound(rw, r)
		return
	}
	id := r.PathValue("id")
	commentID := r.PathValue("comment")
	if !validID(id) || !validID(commentID) {
		w.notFound(rw, r)
		return
	}
	name := r.PathValue("path")
	if err := metadata.ValidArtifactPath(name); err != nil {
		w.notFound(rw, r)
		return
	}
	draft, found, err := metadata.LoadReviewDraft(m.Git(), id, who)
	if err != nil || !found || draft == nil {
		w.notFound(rw, r)
		return
	}
	var list []metadata.Attachment
	for _, c := range draft.Comments {
		if c.ID == commentID {
			list = c.Attachments
			break
		}
	}
	// Draft previews belong to one account, never to a shared cache even when
	// the repository itself is public.
	w.serveAttachmentCached(rw, r, m, list, name, "private, no-store")
}

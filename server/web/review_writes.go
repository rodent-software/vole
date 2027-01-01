package web

import (
	"net/http"
	"strings"
	"time"

	"rodent.software/vole/metadata"
)

// SubmitRequestReview writes one review atomically: the draft summary, decision,
// and staged inline comments. Comments are staged in the account's server-side
// draft from the Files tab, so this handler has one input path rather than
// preserving older browser-only and single-comment submissions.
func (w *Web) SubmitRequestReview(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, w.formBodyLimit(r, maxFormBody))
	if !ok {
		return
	}
	m := ctx.Repo
	if !ctx.canDiscuss() {
		w.refuse(rw, r, "you do not have permission to review here")
		return
	}
	req, err := w.requestAt(memoOf(r), m, r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	state := strings.TrimSpace(r.PostFormValue("state"))
	summary := r.PostFormValue("summary")
	var draft *metadata.ReviewDraft
	if state != metadata.ReviewStateDismissed {
		d, found, derr := metadata.LoadReviewDraft(m.Git(), req.ID, ctx.Name)
		if derr != nil {
			http.Error(rw, "cannot read the review draft: "+derr.Error(), http.StatusBadRequest)
			return
		}
		if found {
			draft = d
		}
	}
	if state == "" {
		if draft != nil && draft.State != "" {
			state = draft.State
		} else {
			state = metadata.ReviewStateCommented
		}
	}
	if !metadata.ValidReviewState(state) {
		http.Error(rw, "review state must be commented, changes_requested, approved, or dismissed", http.StatusBadRequest)
		return
	}
	expectedBase := strings.TrimSpace(r.PostFormValue("base"))
	expectedHead := strings.TrimSpace(r.PostFormValue("head"))
	switch state {
	case metadata.ReviewStateApproved:
		if !ctx.canApproveChange() {
			w.refuse(rw, r, "you do not have permission to approve here")
			return
		}
		if ctx.Name == req.Author {
			http.Error(rw, "you cannot approve your own change", http.StatusForbidden)
			return
		}
		if expectedBase == "" || expectedHead == "" {
			http.Error(rw, "reload the change before approving: the form did not name the base and head you reviewed", http.StatusBadRequest)
			return
		}
	case metadata.ReviewStateDismissed:
		if !ctx.canApproveChange() {
			w.refuse(rw, r, "you do not have permission to withdraw an approval here")
			return
		}
		if expectedBase == "" || expectedHead == "" {
			http.Error(rw, "reload the change before withdrawing an approval: the form did not name the base and head you reviewed", http.StatusBadRequest)
			return
		}
	}

	// Persist the summary/decision before validation so a refused submission
	// still leaves the written review in the draft. The form sends draft=1; a
	// draft that already exists is updated even when an older client posts the
	// form without that marker.
	if state != metadata.ReviewStateDismissed && (r.PostFormValue("draft") == "1" || draft != nil) {
		saveBase, saveHead := expectedBase, expectedHead
		if draft != nil {
			saveBase, saveHead = draft.Base, draft.Head
		}
		if err := metadata.SaveReviewDraft(m.Git(), req.ID, ctx.Name, saveBase, saveHead, state, summary, ctx.Name, time.Now().UTC()); err != nil {
			http.Error(rw, "cannot save the review draft: "+err.Error(), http.StatusBadRequest)
			return
		}
		d, found, derr := metadata.LoadReviewDraft(m.Git(), req.ID, ctx.Name)
		if derr != nil {
			http.Error(rw, "cannot read the review draft: "+derr.Error(), http.StatusBadRequest)
			return
		}
		if found {
			draft = d
		}
	}
	if state != metadata.ReviewStateDismissed && draft != nil &&
		(draft.Head != req.Head || (draft.Base != "" && draft.Base != req.Base)) {
		http.Error(rw,
			"this review draft targets an older base or head; move it to the current head or discard it before submitting",
			http.StatusConflict)
		return
	}
	var staged []metadata.ReviewDraftComment
	if state != metadata.ReviewStateDismissed && draft != nil {
		staged = draft.Comments
	}
	if len(staged) == 0 && summary == "" && state == metadata.ReviewStateCommented {
		http.Error(rw, "a review needs a summary, a decision, or at least one review comment", http.StatusBadRequest)
		return
	}
	if len(staged) > 100 {
		http.Error(rw, "too many review comments in one review (limit 100)", http.StatusBadRequest)
		return
	}
	now := time.Now().UTC()
	seq := 0
	nextTime := func() time.Time {
		t := now.Add(time.Duration(seq) * time.Millisecond)
		seq++
		return t
	}
	batch := metadata.RequestReviewBatch{
		Review:       &metadata.Review{State: state, Body: summary},
		ExpectedBase: expectedBase,
		ExpectedHead: expectedHead,
		DropDraft:    draft != nil,
	}
	for _, in := range staged {
		body := strings.TrimSpace(in.Body)
		if body == "" {
			http.Error(rw, "every review comment needs a body", http.StatusBadRequest)
			return
		}
		cm, err := metadata.NewReviewComment(body, ctx.Name, nextTime())
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
		if in.Path != "" {
			side := in.Side
			if side == "" {
				side = "new"
			}
			anchor, err := w.commentAnchor(m, req, in.Path, in.Line, side)
			if err != nil {
				http.Error(rw, err.Error(), http.StatusBadRequest)
				return
			}
			cm.Anchor = anchor
		}
		cm.Head = req.Head
		if len(in.Attachments) > 0 {
			cm.Attachments = append([]metadata.Attachment(nil), in.Attachments...)
		}
		batch.Comments = append(batch.Comments, cm)
	}
	res, err := metadata.WriteRequestReview(m.Git(), req.ID, batch, ctx.Name, now)
	if err != nil {
		http.Error(rw, "cannot submit review: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.audit("web.request.review", ctx.Name, m.Name, req.ID+" "+res.Review.ID+" "+state)
	target := "/" + m.Name + "/changes/" + req.ID + "#review-" + res.Review.ID
	http.Redirect(rw, r, target, http.StatusSeeOther)
}

// EditRequestReview rewrites one submitted review's summary in place. The
// author or an admin may correct it; the decision and reviewed target are not
// editable here, so a prose fix cannot move an approval. The form swaps the
// conversation section with HTMX or returns to the review card on a plain post.
func (w *Web) EditRequestReview(rw http.ResponseWriter, r *http.Request) {
	ctx, ok := w.beginWrite(rw, r, w.formBodyLimit(r, maxFormBody))
	if !ok {
		return
	}
	m := ctx.Repo
	req, err := w.requestAt(memoOf(r), m, r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	reviewID := strings.ToUpper(strings.TrimSpace(r.PathValue("review")))
	rv := req.Review(reviewID)
	if rv == nil {
		w.notFound(rw, r)
		return
	}
	if !canModerateComment(ctx.ACL, ctx.Name, rv.Author) {
		w.refuse(rw, r, "only the author or an admin may edit this review")
		return
	}
	summary := r.PostFormValue("summary")
	threadFragment := func(msg string) (string, any) {
		v := w.requestThread(r, m, req, nil, "")
		v.ReviewDraft = reviewEditDraft{ReviewID: rv.ID, Body: summary, Error: msg}
		applyReviewDraft(&v)
		return "comment_thread", v
	}
	if _, err := metadata.EditRequestReview(m.Git(), req.ID, rv.ID, summary, ctx.Name); err != nil {
		w.fail(rw, r, http.StatusBadRequest, "cannot edit the review: "+err.Error(), threadFragment)
		return
	}
	w.audit("web.request.review.edit", ctx.Name, m.Name, commentAuditDetail(req.ID, rv.ID, rv.Author, ctx.Name))
	w.checkRequestsAfterEdit(m, req.ID)
	if !htmxRequest(r) {
		http.Redirect(rw, r, "/"+m.Name+"/changes/"+req.ID+"#review-"+rv.ID, http.StatusSeeOther)
		return
	}
	updated, err := w.requestAt(nil, m, req.ID)
	if err != nil {
		w.Logger("web: review edit %s on %s was saved, but the discussion could not be re-read: %v", rv.ID, req.ID, err)
		updated = req
	}
	w.render(rw, "comment_thread", w.requestThread(r, m, updated, nil, ""), 0)
}

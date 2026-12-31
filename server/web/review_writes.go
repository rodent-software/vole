package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"rodent.software/vole/metadata"
)

type stagedReviewComment struct {
	Body string `json:"body"`
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side"`
}

// SubmitRequestReview writes one review atomically: summary, decision, inline
// review comments, and any replies/resolutions. The browser stages inline
// comments client-side and posts them as JSON in the comments field; without
// JavaScript, an inline form posts one comment directly as a commented review.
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
	if state == "" {
		state = metadata.ReviewStateCommented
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
	summary := strings.TrimSpace(r.PostFormValue("summary"))
	var inputs []stagedReviewComment
	if raw := strings.TrimSpace(r.PostFormValue("comments")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &inputs); err != nil {
			http.Error(rw, "cannot read staged review comments: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	// Single-comment fallback from an inline form (no JavaScript).
	if path := strings.TrimSpace(r.PostFormValue("path")); path != "" {
		line := 0
		if v := strings.TrimSpace(r.PostFormValue("line")); v != "" {
			for _, ch := range v {
				if ch < '0' || ch > '9' {
					line = 0
					break
				}
				line = line*10 + int(ch-'0')
			}
		}
		side := strings.TrimSpace(r.PostFormValue("side"))
		if side == "" {
			side = "new"
		}
		inputs = append(inputs, stagedReviewComment{Body: r.PostFormValue("body"), Path: path, Line: line, Side: side})
	}
	if len(inputs) == 0 && summary == "" && state == metadata.ReviewStateCommented {
		http.Error(rw, "a review needs a summary, a decision, or at least one review comment", http.StatusBadRequest)
		return
	}
	if len(inputs) > 100 {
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
	}
	var singleAttachments []metadata.Attachment
	if strings.TrimSpace(r.PostFormValue("path")) != "" {
		if arts, err := w.readUploadedAttachments(r, m); err != nil {
			http.Error(rw, "cannot attach files: "+err.Error(), http.StatusBadRequest)
			return
		} else {
			singleAttachments = arts
		}
	}
	for i, in := range inputs {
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
		if i == len(inputs)-1 && len(singleAttachments) > 0 {
			cm.Attachments = singleAttachments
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

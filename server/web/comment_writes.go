package web

// Comment writes: add, edit, delete.
//
// The operation is the same on an issue and on a change request, so there is one
// implementation of each and a commentTopic says what the two surfaces do
// differently: which metadata writer runs, which section is re-rendered, and
// where a plain form post lands afterwards. Adding a surface is a new topic, not a
// third copy of the validation.

import (
	"net/http"
	"strings"
	"time"

	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// commentTopic is one issue or one change request as a comment write sees it.
// Everything here closes over the entity that was loaded for the request, so a
// handler never passes one around.
type commentTopic struct {
	// id is the issue or change request the comments belong to.
	id string
	// view re-renders the discussion section with a message for the reader.
	view fragmentFor
	// reload re-reads the entity after a successful write, so the section shows
	// the comment that was just stored rather than the state the request began in.
	reload func() (string, any)
	// lookup finds one comment for the moderation check.
	lookup func(commentID string) *metadata.Comment
	// The writers. Each one is the same metadata function the CLI uses.
	newComment func(body, author string, now time.Time) (*metadata.Comment, error)
	add        func(c *metadata.Comment, author string) error
	edit       func(commentID, body, author string) error
	attach     func(commentID string, arts []metadata.Attachment, author string) error
	remove     func(commentID, author string) error
	// head is the change-request head new comments are stamped with; empty on an
	// issue.
	head    string
	resolve func(commentID, state, author string) error
	// validate re-checks the metadata branch after a write. Problems are logged,
	// never shown to the browser. It is nil on a surface whose writer already
	// validated everything it wrote.
	validate func() []string
	// The audit actions, one per write.
	auditAdd, auditEdit, auditRemove string
	// afterAdd and afterComment are where a plain form post lands. A new comment
	// may be anchored into the Files tab, so it is not always "#c-<id>".
	afterAdd     func(c *metadata.Comment) string
	afterComment func(commentID string) string
	// target is the diff line the composer was opened from, when it was opened from
	// a line. The view renders the "Commenting on ..." note from it.
	target *commentTarget
	// draft is the refused comment form, and posted is the comment just added,
	// passed to the next render so the page keeps the draft or moves to the new
	// comment.
	draft  commentDraft
	posted string
}

// issueTopic loads the issue named in the path and describes its discussion.
func (w *Web) issueTopic(rw http.ResponseWriter, r *http.Request, m *repo.Meta) (*commentTopic, bool) {
	id := r.PathValue("id")
	iss, err := index.LoadIssue(m, id)
	if err != nil {
		w.notFound(rw, r)
		return nil, false
	}
	t := &commentTopic{
		id: id,
		lookup: func(commentID string) *metadata.Comment {
			for i := range iss.Comments {
				if iss.Comments[i].ID == commentID {
					return &iss.Comments[i]
				}
			}
			return nil
		},
		newComment: metadata.NewIssueComment,
		add: func(c *metadata.Comment, author string) error {
			return metadata.AddIssueComment(m.Git(), id, c, author)
		},
		edit: func(commentID, body, author string) error {
			_, err := metadata.EditIssueComment(m.Git(), id, commentID, body, author)
			return err
		},
		attach: func(commentID string, arts []metadata.Attachment, author string) error {
			return metadata.WriteIssueAttachments(m.Git(), id, commentID, arts,
				"issue: attach files to comment "+commentID, author)
		},
		remove: func(commentID, author string) error {
			_, err := metadata.DeleteIssueComment(m.Git(), id, commentID, author)
			return err
		},
		auditAdd:    "web.issue.comment",
		auditEdit:   "web.issue.comment.edit",
		auditRemove: "web.issue.comment.delete",
		afterAdd: func(c *metadata.Comment) string {
			return "/" + m.Name + "/issues/" + id + "#c-" + c.ID
		},
		afterComment: func(commentID string) string {
			return "/" + m.Name + "/issues/" + id + "#c-" + commentID
		},
	}
	t.view = func(msg string) (string, any) {
		v := w.issueThread(r, m, iss, msg)
		v.Draft = t.draft
		applyCommentDraft(&v)
		return "comment_thread", v
	}
	t.reload = func() (string, any) {
		updated, err := index.LoadIssue(m, id)
		if err != nil {
			// The comment was written; only the re-read failed. Say so in the
			// section instead of falling back to an empty response.
			v := w.issueThread(r, m, iss, "the comment was saved, but the thread could not be re-read: "+err.Error())
			v.PostedComment = t.posted
			return "comment_thread", v
		}
		v := w.issueThread(r, m, updated, "")
		v.PostedComment = t.posted
		return "comment_thread", v
	}
	return t, true
}

// requestTopic loads the change request named in the path and describes its
// discussion. Unlike an issue, a comment here may be anchored to a diff line.
func (w *Web) requestTopic(rw http.ResponseWriter, r *http.Request, m *repo.Meta) (*commentTopic, bool) {
	id := r.PathValue("id")
	req, err := w.requestAt(memoOf(r), m, id)
	if err != nil {
		w.notFound(rw, r)
		return nil, false
	}
	page := "/" + m.Name + "/changes/" + id
	filesFile, filesSurface := requestFilesSurface(r)
	filesTarget := func(rootID, commentID string) string {
		path := filesFile
		domID := ""
		if rootID != "" {
			// Find the root's live view so a stale thread returns to its
			// outdated anchor rather than the current-line one.
			for _, c := range w.requestReviewComments(m, req) {
				if c.ID != rootID {
					continue
				}
				if path == "" && c.Anchor != nil {
					path = w.reviewPathFor(m, req, c.Anchor.Path)
				}
				domID = reviewThreadDOMID(&c)
				break
			}
			if domID == "" {
				domID = "inline-c-" + rootID
			}
		}
		url := "/" + m.Name + "/changes/" + id + "/files"
		if path != "" {
			url += "/" + pathURL(path)
		}
		if rootID != "" {
			return url + "#" + domID
		}
		if commentID != "" {
			return url + "#c-" + commentID
		}
		return url
	}
	t := &commentTopic{
		id: id,
		lookup: func(commentID string) *metadata.Comment {
			for i := range req.Comments {
				if req.Comments[i].ID == commentID {
					return &req.Comments[i]
				}
			}
			for ri := range req.Reviews {
				for ci := range req.Reviews[ri].Comments {
					if req.Reviews[ri].Comments[ci].ID == commentID {
						return &req.Reviews[ri].Comments[ci]
					}
				}
			}
			return nil
		},
		newComment: metadata.NewRequestComment,
		add: func(c *metadata.Comment, author string) error {
			if c.ReplyTo != "" {
				for ri := range req.Reviews {
					for ci := range req.Reviews[ri].Comments {
						if req.Reviews[ri].Comments[ci].ID == c.ReplyTo {
							return metadata.AddReviewReply(m.Git(), id, c.ReplyTo, c, author)
						}
					}
				}
			}
			return metadata.AddRequestComment(m.Git(), id, c, author)
		},
		edit: func(commentID, body, author string) error {
			_, err := metadata.EditRequestComment(m.Git(), id, commentID, body, author)
			return err
		},
		attach: func(commentID string, arts []metadata.Attachment, author string) error {
			return metadata.WriteRequestAttachments(m.Git(), id, commentID, arts,
				"request: attach files to comment "+commentID, author)
		},
		remove: func(commentID, author string) error {
			_, err := metadata.DeleteRequestComment(m.Git(), id, commentID, author)
			return err
		},
		head: req.Head,
		resolve: func(commentID, state, author string) error {
			_, err := metadata.SetRequestThreadState(m.Git(), id, commentID, state, author, time.Now().UTC())
			return err
		},
		validate:    func() []string { return metadata.ValidateRequests(m.Git(), metadata.Ref) },
		auditAdd:    "web.request.comment",
		auditEdit:   "web.request.comment.edit",
		auditRemove: "web.request.comment.delete",
		afterAdd: func(c *metadata.Comment) string {
			if filesSurface {
				url, _, _ := strings.Cut(filesTarget(reviewThreadRootID(req, c.ReplyTo), ""), "#")
				return url + "#c-" + c.ID
			}
			return page + "#c-" + c.ID
		},
		afterComment: func(commentID string) string {
			if filesSurface {
				return filesTarget(reviewThreadRootID(req, commentID), commentID)
			}
			return page + "#c-" + commentID
		},
	}
	// A rejected anchored comment re-renders the note it was written from, so the
	// reader keeps the line they chose; the success path drops it, because the
	// comment is no longer waiting to be written.
	t.view = func(msg string) (string, any) {
		if filesSurface {
			targetID := strings.TrimSpace(r.PathValue("comment"))
			if targetID == "" {
				targetID = strings.TrimSpace(r.PostFormValue("reply_to"))
			}
			if name, data, ok := w.fileThreadFragment(r, m, req, targetID, "", t.draft.Body, t.draft.ReplyTo, msg); ok {
				return name, data
			}
		}
		v := w.requestThread(r, m, req, t.target, msg)
		v.Draft = t.draft
		applyCommentDraft(&v)
		return "comment_thread", v
	}
	t.reload = func() (string, any) {
		updated, err := w.requestAt(memoOf(r), m, id)
		if err != nil {
			if filesSurface {
				if name, data, ok := w.fileThreadFragment(r, m, req, strings.TrimSpace(r.PathValue("comment")), "", "", "", ""); ok {
					return name, data
				}
			}
			v := w.requestThread(r, m, req, nil,
				"the comment was saved, but the discussion could not be re-read: "+err.Error())
			v.PostedComment = t.posted
			return "comment_thread", v
		}
		if filesSurface {
			targetID := strings.TrimSpace(r.PathValue("comment"))
			if targetID == "" {
				targetID = t.posted
			}
			if targetID == "" {
				targetID = strings.TrimSpace(r.PostFormValue("reply_to"))
			}
			if name, data, ok := w.fileThreadFragment(r, m, updated, targetID, t.posted, "", "", ""); ok {
				return name, data
			}
		}
		v := w.requestThread(r, m, updated, nil, "")
		v.PostedComment = t.posted
		return "comment_thread", v
	}
	return t, true
}

// requestFilesSurface reports whether a comment write came from the Files tab and
// which changed file it was showing, so the response can stay on that file.
func requestFilesSurface(r *http.Request) (file string, ok bool) {
	if strings.TrimSpace(r.PostFormValue("surface")) != "files" {
		return "", false
	}
	file = strings.TrimSpace(r.PostFormValue("file"))
	if !safePath(file) {
		file = ""
	}
	return file, true
}

// fileThreadFragment renders the updated inline thread for an HTMX write on the
// Files tab. It replaces only that thread wrapper, so resolving, replying,
// editing or deleting leaves the diff scroll position and file selection alone.
func (w *Web) fileThreadFragment(r *http.Request, m *repo.Meta, req *metadata.Request, commentID, posted, draftBody, replyTo, errMsg string) (string, any, bool) {
	rootID := reviewThreadRootID(req, commentID)
	if rootID == "" {
		rootID = commentID
	}
	if rootID == "" {
		return "", nil, false
	}
	filePath, _ := requestFilesSurface(r)
	if filePath == "" {
		for _, c := range req.AllReviewComments() {
			if c.ID == rootID && c.Anchor != nil {
				filePath = w.reviewPathFor(m, req, c.Anchor.Path)
				break
			}
		}
	}
	threads := w.reviewFileThreads(r, m, req, filePath, w.requestReviewComments(m, req))
	for i := range threads {
		if threads[i].ID != rootID {
			continue
		}
		root := &threads[i]
		if root.Deleted || root.Anchor == nil {
			// A deleted root loses its anchor, so a full Files render omits it
			// and its replies. Return an empty fragment to remove the wrapper
			// instead of swapping in a thread the next load would not show.
			return "empty_fragment", nil, true
		}
		root.Posted = posted
		if errMsg != "" && replyTo != "" {
			applyThreadReplyDraft(root, replyTo, draftBody, errMsg)
		}
		return "diff_thread", root, true
	}
	return "", nil, false
}

// applyThreadReplyDraft restores a refused reply into its card on the Files tab.
func applyThreadReplyDraft(root *commentView, replyTo, body, errMsg string) {
	if root == nil {
		return
	}
	if root.ID == replyTo {
		root.ReplyOpen = true
		root.ReplyBody = body
		root.ReplyError = errMsg
	}
	for i := range root.Replies {
		applyThreadReplyDraft(&root.Replies[i], replyTo, body, errMsg)
	}
}

func (w *Web) AddIssueComment(rw http.ResponseWriter, r *http.Request) {
	w.addComment(rw, r, w.issueTopic)
}

func (w *Web) AddRequestComment(rw http.ResponseWriter, r *http.Request) {
	w.addComment(rw, r, w.requestTopic)
}

func (w *Web) EditIssueComment(rw http.ResponseWriter, r *http.Request) {
	w.editComment(rw, r, w.issueTopic)
}

func (w *Web) EditRequestComment(rw http.ResponseWriter, r *http.Request) {
	w.editComment(rw, r, w.requestTopic)
}

func (w *Web) DeleteIssueComment(rw http.ResponseWriter, r *http.Request) {
	w.deleteComment(rw, r, w.issueTopic)
}

func (w *Web) DeleteRequestComment(rw http.ResponseWriter, r *http.Request) {
	w.deleteComment(rw, r, w.requestTopic)
}

// ResolveRequestThread marks one requested change resolved at the current head.
func (w *Web) ResolveRequestThread(rw http.ResponseWriter, r *http.Request) {
	w.setThreadState(rw, r, metadata.ThreadResolved)
}

// UnresolveRequestThread reopens a resolved request for changes.
func (w *Web) UnresolveRequestThread(rw http.ResponseWriter, r *http.Request) {
	w.setThreadState(rw, r, metadata.ThreadOpen)
}

func (w *Web) setThreadState(rw http.ResponseWriter, r *http.Request, state string) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	if !ctx.canDiscuss() {
		w.refuse(rw, r, "you do not have permission to resolve review threads here")
		return
	}
	t, ok := w.requestTopic(rw, r, ctx.Repo)
	if !ok {
		return
	}
	commentID := r.PathValue("comment")
	c := t.lookup(commentID)
	if c == nil {
		w.notFound(rw, r)
		return
	}
	if c.ReplyTo != "" {
		w.fail(rw, r, http.StatusBadRequest, "only a top-level review comment can be resolved or reopened", t.view)
		return
	}
	if t.resolve == nil {
		w.notFound(rw, r)
		return
	}
	if err := t.resolve(commentID, state, ctx.Name); err != nil {
		w.fail(rw, r, http.StatusBadRequest, "cannot change the review thread state: "+err.Error(), t.view)
		return
	}
	action := "web.request.thread.resolve"
	if state == metadata.ThreadOpen {
		action = "web.request.thread.reopen"
	}
	next := "/" + ctx.Repo.Name + "/changes/" + t.id + "#c-" + commentID
	if t.afterComment != nil {
		next = t.afterComment(commentID)
	}
	w.finishComment(rw, r, ctx, t, action, ctx.Repo.Name, t.id+" "+commentID, next)
}

// topicLoader is how a handler names which surface's comments it writes.
type topicLoader func(rw http.ResponseWriter, r *http.Request, m *repo.Meta) (*commentTopic, bool)

// addComment is one implementation of "add a comment": what a comment is, where a
// reply and an anchor point, and what the response looks like afterwards.
func (w *Web) addComment(rw http.ResponseWriter, r *http.Request, load topicLoader) {
	ctx, ok := w.beginWrite(rw, r, w.formBodyLimit(r, maxFormBody))
	if !ok {
		return
	}
	if !ctx.canDiscuss() {
		w.refuse(rw, r, "you do not have permission to comment here")
		return
	}
	t, ok := load(rw, r, ctx.Repo)
	if !ok {
		return
	}
	rawBody := r.PostFormValue("body")
	body := strings.TrimSpace(rawBody)
	replyTo := strings.TrimSpace(r.PostFormValue("reply_to"))
	t.draft = commentDraft{Body: rawBody, ReplyTo: replyTo}
	if body == "" {
		w.fail(rw, r, http.StatusBadRequest, "a comment needs a body", t.view)
		return
	}
	c, err := t.newComment(body, ctx.Name, time.Now().UTC())
	if err != nil {
		w.fail(rw, r, http.StatusBadRequest, err.Error(), t.view)
		return
	}
	if arts, err := w.readUploadedAttachments(r, ctx.Repo); err != nil {
		w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+err.Error(), t.view)
		return
	} else {
		c.Attachments = arts
	}
	c.ReplyTo = replyTo
	if err := t.add(c, ctx.Name); err != nil {
		// Nothing was written, so the anchor the reader was shown is not where the
		// comment went; drop it before re-rendering.
		t.target = nil
		w.fail(rw, r, http.StatusBadRequest, "cannot add the comment: "+err.Error(), t.view)
		return
	}
	t.posted = c.ID
	w.finishComment(rw, r, ctx, t, t.auditAdd, ctx.Repo.Name, t.id+" "+c.ID, t.afterAdd(c))
}

// editComment rewrites one comment. Only its author, or an admin repairing a
// thread, may do so.
func (w *Web) editComment(rw http.ResponseWriter, r *http.Request, load topicLoader) {
	ctx, ok := w.beginWrite(rw, r, w.formBodyLimit(r, maxFormBody))
	if !ok {
		return
	}
	t, ok := load(rw, r, ctx.Repo)
	if !ok {
		return
	}
	commentID := r.PathValue("comment")
	c := t.lookup(commentID)
	if c == nil {
		w.notFound(rw, r)
		return
	}
	if !canModerateComment(ctx.ACL, ctx.Name, c.Author) {
		w.refuse(rw, r, "only the author or an admin may edit this comment")
		return
	}
	body := strings.TrimSpace(r.PostFormValue("body"))
	if body == "" {
		w.fail(rw, r, http.StatusBadRequest, "a comment needs a body", t.view)
		return
	}
	if err := t.edit(commentID, body, ctx.Name); err != nil {
		w.fail(rw, r, http.StatusBadRequest, "cannot edit the comment: "+err.Error(), t.view)
		return
	}
	if arts, err := w.readUploadedAttachments(r, ctx.Repo); err != nil {
		w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+err.Error(), t.view)
		return
	} else if len(arts) > 0 {
		if err := t.attach(commentID, arts, ctx.Name); err != nil {
			w.fail(rw, r, http.StatusBadRequest, "cannot attach files: "+err.Error(), t.view)
			return
		}
	}
	w.finishComment(rw, r, ctx, t, t.auditEdit,
		ctx.Repo.Name, commentAuditDetail(t.id, commentID, c.Author, ctx.Name),
		t.afterComment(commentID))
}

// deleteComment replaces a comment with its tombstone, so its replies keep their
// thread. It is the same rule as editing: the author, or an admin.
func (w *Web) deleteComment(rw http.ResponseWriter, r *http.Request, load topicLoader) {
	ctx, ok := w.beginWrite(rw, r, maxSmallForm)
	if !ok {
		return
	}
	t, ok := load(rw, r, ctx.Repo)
	if !ok {
		return
	}
	commentID := r.PathValue("comment")
	c := t.lookup(commentID)
	if c == nil {
		w.notFound(rw, r)
		return
	}
	if !canModerateComment(ctx.ACL, ctx.Name, c.Author) {
		w.refuse(rw, r, "only the author or an admin may delete this comment")
		return
	}
	if err := t.remove(commentID, ctx.Name); err != nil {
		w.fail(rw, r, http.StatusBadRequest, "cannot delete the comment: "+err.Error(), t.view)
		return
	}
	w.finishComment(rw, r, ctx, t, t.auditRemove,
		ctx.Repo.Name, commentAuditDetail(t.id, commentID, c.Author, ctx.Name),
		t.afterComment(commentID))
}

// commentAuditDetail is the audit line for a comment write. An admin acting on
// somebody else's comment is recorded as an override, which is the case a reader
// of the log is looking for.
func commentAuditDetail(topicID, commentID, author, actor string) string {
	detail := topicID + " " + commentID
	if actor != author {
		detail += " (author " + author + ", admin override)"
	}
	return detail
}

// finishComment closes a successful comment write: it records the action, checks
// the metadata tree, and answers — the re-rendered section for HTMX, a redirect for
// a plain form post.
func (w *Web) finishComment(rw http.ResponseWriter, r *http.Request, ctx *writeContext, t *commentTopic, action, subject, detail, next string) {
	w.audit(action, ctx.Name, subject, detail)
	if t.validate != nil {
		if problems := t.validate(); len(problems) > 0 {
			w.Logger("web: comment write left the metadata tree invalid: %v", problems)
		}
	}
	if !htmxRequest(r) {
		http.Redirect(rw, r, next, http.StatusSeeOther)
		return
	}
	name, data := t.reload()
	w.render(rw, name, data, 0)
}

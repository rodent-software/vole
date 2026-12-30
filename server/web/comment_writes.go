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
	"strconv"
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
	// anchorFor resolves a line anchor; nil on a surface that keeps none (an issue
	// has no diff to point into).
	anchorFor func(path string, line int, side string) (*metadata.Anchor, error)
	// head is the change-request head new comments are stamped with; empty on an
	// issue. supportsFindings enables the comment/finding distinction.
	head             string
	supportsFindings bool
	resolve          func(commentID, state, author string) error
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
	t := &commentTopic{
		id: id,
		lookup: func(commentID string) *metadata.Comment {
			for i := range req.Comments {
				if req.Comments[i].ID == commentID {
					return &req.Comments[i]
				}
			}
			return nil
		},
		newComment: metadata.NewRequestComment,
		add: func(c *metadata.Comment, author string) error {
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
		anchorFor: func(path string, line int, side string) (*metadata.Anchor, error) {
			return w.commentAnchor(m, req, path, line, side)
		},
		head:             req.Head,
		supportsFindings: true,
		resolve: func(commentID, state, author string) error {
			_, err := metadata.SetRequestThreadState(m.Git(), id, commentID, state, author, time.Now().UTC())
			return err
		},
		validate:    func() []string { return metadata.ValidateRequests(m.Git(), metadata.Ref) },
		auditAdd:    "web.request.comment",
		auditEdit:   "web.request.comment.edit",
		auditRemove: "web.request.comment.delete",
		afterAdd: func(c *metadata.Comment) string {
			// An anchored comment belongs to the Files tab, so the reader returns to
			// the note beneath its line rather than to the conversation.
			if c.Anchor == nil {
				return page + "#c-" + c.ID
			}
			path := w.reviewPathFor(m, req, c.Anchor.Path)
			return page + "/files/" + pathURL(path) + "#inline-c-" + c.ID
		},
		afterComment: func(commentID string) string { return page + "#c-" + commentID },
	}
	// A rejected anchored comment re-renders the note it was written from, so the
	// reader keeps the line they chose; the success path drops it, because the
	// comment is no longer waiting to be written.
	t.view = func(msg string) (string, any) {
		v := w.requestThread(r, m, req, t.target, msg)
		v.Draft = t.draft
		applyCommentDraft(&v)
		return "comment_thread", v
	}
	t.reload = func() (string, any) {
		updated, err := w.requestAt(memoOf(r), m, id)
		if err != nil {
			v := w.requestThread(r, m, req, nil,
				"the comment was saved, but the discussion could not be re-read: "+err.Error())
			v.PostedComment = t.posted
			return "comment_thread", v
		}
		v := w.requestThread(r, m, updated, nil, "")
		v.PostedComment = t.posted
		return "comment_thread", v
	}
	return t, true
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
	if c.ReplyTo != "" || !c.IsFinding() {
		w.fail(rw, r, http.StatusBadRequest, "only a top-level request for changes can be resolved or reopened", t.view)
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
	w.finishComment(rw, r, ctx, t, action, ctx.Repo.Name, t.id+" "+commentID,
		"/"+ctx.Repo.Name+"/changes/"+t.id+"#c-"+commentID)
}

// topicLoader is how a handler names which surface's comments it writes.
type topicLoader func(rw http.ResponseWriter, r *http.Request, m *repo.Meta) (*commentTopic, bool)

// postedCommentKind reads the action chosen in a review composer. A hidden
// field and the clicked submit button can both carry the same name, so a request
// for changes in any position wins; an unknown value is returned for validation.
func postedCommentKind(r *http.Request) string {
	kind := ""
	for _, value := range r.PostForm["kind"] {
		value = strings.TrimSpace(value)
		switch value {
		case "":
		case metadata.CommentKindComment:
			if kind == "" {
				kind = value
			}
		case metadata.CommentKindFinding:
			kind = value
		default:
			return value
		}
	}
	return kind
}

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
	path := strings.TrimSpace(r.PostFormValue("path"))
	line, _ := strconv.Atoi(r.PostFormValue("line"))
	side := strings.TrimSpace(r.PostFormValue("side"))
	if side == "" {
		side = "new"
	}
	kind := postedCommentKind(r)
	t.draft = commentDraft{Body: rawBody, ReplyTo: replyTo}
	if replyTo != "" && path != "" {
		w.fail(rw, r, http.StatusBadRequest,
			"a reply belongs to its parent thread, not a line", t.view)
		return
	}
	var anchor *metadata.Anchor
	if t.anchorFor != nil && path != "" {
		t.target = &commentTarget{Path: path, Line: line, Side: side}
		var err error
		anchor, err = t.anchorFor(path, line, side)
		if err != nil {
			w.fail(rw, r, http.StatusBadRequest, err.Error(), t.view)
			return
		}
	}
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
	c.Anchor, c.ReplyTo = anchor, replyTo
	if t.supportsFindings {
		c.Head = t.head
		switch {
		case replyTo != "" || kind == "" || kind == metadata.CommentKindComment:
			c.Kind = metadata.CommentKindComment
		case kind == metadata.CommentKindFinding:
			c.Kind = metadata.CommentKindFinding
		default:
			w.fail(rw, r, http.StatusBadRequest, "kind must be comment or finding", t.view)
			return
		}
	}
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

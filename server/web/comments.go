package web

// A comment is the same object on an issue and on a change request.
//
// metadata.Comment is one type for both surfaces — one file format, one set of
// fields — so the web has one view of it, one thread builder, and one rule for
// which actions a viewer gets. A change request adds an anchor and, with it, a
// snippet of the lines the comment was written about; an issue never has one, and
// the same template renders both.
//
// The thread is displayed one level deep. The metadata allows a reply to any
// comment, so a reply to a reply is flattened under the root and says who it
// answers; a reply to a deleted comment keeps its place as a tombstone.

import (
	"html/template"
	"net/http"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

func shortCommit(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// commentSnippet is a few lines around an anchored review comment. It comes
// from the blob the comment names, not the current file, so a stale comment
// still shows the code the reviewer actually saw.
type commentSnippet struct {
	Path  string
	Line  int
	Side  string
	Lines []commentSnippetLine
	// Preview is the compact excerpt shown inline: the anchored line and up to
	// one line of context on each side. A long snippet can reveal all Lines on
	// demand, but the comment never hides its code behind a closed disclosure.
	Preview  []commentSnippetLine
	HasMore  bool
	FilesURL string
}

// commentSnippetLine is one line of a snippet; Anchor marks the line the comment
// was written about, so the card can show which of the surrounding lines it is.
type commentSnippetLine struct {
	No     int
	Text   string
	Anchor bool
}

// commentView is one comment with everything its card needs: the body rendered
// through the markdown boundary, its replies, and the URLs and permissions for its
// menu.
type commentView struct {
	metadata.Comment
	Body template.HTML
	// Source is the raw body, for the edit form and for "copy text".
	Source string
	// RepoName and PreviewBase let the edit form render its own markdown editor
	// with a preview that resolves this comment's attachment links.
	RepoName    string
	PreviewBase string
	// Attachments are this comment's files, with download URLs.
	Attachments []attachmentView
	// Current reports whether the file still holds the content this comment was
	// written about. It is only meaningful on an anchored comment: a stale comment
	// keeps its place in the thread and loses its marker on the diff.
	Current bool
	// Finding marks a top-level comment from a changes_requested review: the
	// actionable review threads that carry open/resolved state and count as debt.
	// Informational comments on commented or approved reviews stay plain comments.
	Finding bool
	// HeadShort is the reviewed head abbreviated for the card, and OlderRevision
	// says the comment was written against a head other than the current one.
	HeadShort     string
	OlderRevision bool
	// Resolved and Resolution are the latest review-thread state. Non-findings
	// leave both zero.
	Resolved   bool
	Resolution *metadata.ThreadState
	// Resolvable is set by the change view for a live finding, including on a
	// merged or closed request for cleanup; markCommentActions adds the viewer's
	// permission and the form URLs.
	Resolvable bool
	CanResolve bool
	ResolveURL string
	ReopenURL  string
	// Snippet is the anchored lines, when they can still be read. An issue comment
	// has no anchor, so it has no snippet.
	Snippet *commentSnippet

	Replies []commentView
	// ReplyToName names the account this comment answers. ReplyToDeleted marks a
	// parent that is a tombstone, so the UI can say so instead of showing no one.
	ReplyToName    string
	ReplyToDeleted bool

	CanReply  bool
	CanEdit   bool
	CanDelete bool
	CSRF      string
	EditURL   string
	DeleteURL string
	// ReplyURL and ThreadSection let each card carry its own inline reply
	// composer while keeping the one post endpoint and swap target the surface
	// already uses. ReplyOpen/ReplyBody/ReplyError restore a refused draft.
	ReplyURL      string
	ThreadSection string
	ReplyOpen     bool
	ReplyBody     string
	ReplyError    string
	// Target is the section an edit swaps, so the form can replace the thread it
	// came from without the template knowing which surface that is.
	Target string
	// Surface and FilePath carry the Files-tab context through the shared comment
	// forms so a write answers with the updated inline thread and a plain form
	// post returns to the same file.
	Surface  string
	FilePath string
	// DiscussionURL is the conversation anchor for this comment. On the Files tab
	// a card still links back to the discussion without leaving its thread actions.
	DiscussionURL string
	// Inline marks a thread rendered directly beneath its diff line. The diff
	// already shows the code and the anchor, so the card drops the repeated
	// snippet and location label.
	Inline bool
	// DOMID names the inline thread wrapper on the Files tab. Current threads use
	// inline-c-<root>, while outdated threads use a separate anchor so they are
	// never mistaken for notes attached to a current line.
	DOMID string
	// Posted is the comment just written, carried on an HTMX Files thread swap so
	// the browser moves focus to the new card.
	Posted string
}

// inlineReplyFoldThreshold is how many replies an inline Files thread shows in
// full before folding the earlier part behind a disclosure. Conversation threads
// show every reply directly.
const inlineReplyFoldThreshold = 2

// FoldedReplies returns the earlier inline replies that a long Files thread
// keeps behind a "Show N earlier replies" control, or nil when all replies
// should render directly.
func (c commentView) FoldedReplies() []commentView {
	if !c.Inline || len(c.Replies) <= inlineReplyFoldThreshold {
		return nil
	}
	return c.Replies[:len(c.Replies)-1]
}

// LatestReply is the newest reply, always kept visible beside the folded
// earlier replies in a long inline thread.
func (c commentView) LatestReply() commentView {
	if len(c.Replies) == 0 {
		return commentView{}
	}
	return c.Replies[len(c.Replies)-1]
}

// commentViews renders every comment's body through the markdown boundary. It
// does not thread them: a caller that needs to enrich a comment first (a change
// request adds the anchor state) works on the flat list, where every comment is
// reachable.
func (w *Web) commentViews(m *repo.Meta, kind, topicID string, comments []metadata.Comment) []commentView {
	out := make([]commentView, 0, len(comments))
	baseFor := func(commentID string) string {
		if kind == "request" {
			return requestCommentAttachmentBase(m.Name, topicID, commentID)
		}
		return issueCommentAttachmentBase(m.Name, topicID, commentID)
	}
	for _, c := range comments {
		base := baseFor(c.ID)
		out = append(out, commentView{
			Comment:     c,
			Body:        w.renderMarkdownWithAttachments(m.Name, c.Body, base),
			Source:      c.Body,
			RepoName:    m.Name,
			PreviewBase: base,
			Attachments: attachmentViews(c.Attachments, base),
		})
	}
	return out
}

// commentBefore orders comments by creation time, with the id as a stable
// tie-breaker when two comments were written in the same instant.
func commentBefore(a, b metadata.Comment) bool {
	if !a.Created.Equal(b.Created) {
		return a.Created.Before(b.Created)
	}
	return a.ID < b.ID
}

// threadComments puts every descendant under its top-level root, oldest root
// first and replies in the order they were written. A reply whose parent is gone
// becomes a root: it is still a comment somebody made.
func threadComments(comments []commentView) []commentView {
	nodes := make(map[string]commentView, len(comments))
	for _, c := range comments {
		nodes[c.ID] = c
	}
	// A missing parent is synthesized as a tombstone, dated from its earliest
	// reply so time ordering keeps it beside the replies it holds rather than
	// before every real root.
	missing := make(map[string]commentView)
	for _, c := range comments {
		if c.ReplyTo == "" {
			continue
		}
		if _, ok := nodes[c.ReplyTo]; ok {
			continue
		}
		tombstone, seen := missing[c.ReplyTo]
		if !seen || c.Created.Before(tombstone.Created) {
			missing[c.ReplyTo] = commentView{Comment: metadata.Comment{
				ID: c.ReplyTo, Deleted: true, Created: c.Created,
			}}
		}
	}
	for id, tombstone := range missing {
		nodes[id] = tombstone
	}
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return commentBefore(nodes[ids[i]].Comment, nodes[ids[j]].Comment)
	})
	children := make(map[string][]string, len(nodes))
	var roots []string
	for _, id := range ids {
		c := nodes[id]
		if c.ReplyTo == "" || c.ReplyTo == id {
			roots = append(roots, id)
			continue
		}
		if _, ok := nodes[c.ReplyTo]; ok {
			children[c.ReplyTo] = append(children[c.ReplyTo], id)
		} else {
			roots = append(roots, id)
		}
	}
	out := make([]commentView, 0, len(roots))
	placed := make(map[string]bool, len(nodes))
	emit := func(id string) {
		root := nodes[id]
		seen := map[string]bool{id: true}
		var replies []string
		var walk func(string)
		walk = func(parent string) {
			for _, child := range children[parent] {
				if seen[child] {
					continue
				}
				seen[child] = true
				replies = append(replies, child)
				walk(child)
			}
		}
		walk(id)
		sort.Slice(replies, func(i, j int) bool {
			return commentBefore(nodes[replies[i]].Comment, nodes[replies[j]].Comment)
		})
		placed[id] = true
		for _, rid := range replies {
			reply := nodes[rid]
			if parent, ok := nodes[reply.ReplyTo]; ok {
				reply.ReplyToName = parent.Author
				reply.ReplyToDeleted = parent.Deleted
			}
			root.Replies = append(root.Replies, reply)
			placed[rid] = true
		}
		out = append(out, root)
	}
	for _, id := range roots {
		emit(id)
	}
	// A cycle has no root: every comment in it answers another. The metadata branch
	// is written by pushes as well as by this browser, so a hand-edited pair can
	// arrive that way, and no comment may disappear because of it. Whatever the walk
	// did not reach becomes a root of its own.
	for _, id := range ids {
		if !placed[id] {
			emit(id)
		}
	}
	return out
}

// discussion is where a thread lives: the URL its comment actions post to and the
// section an edit replaces. The two surfaces differ only in those two strings.
type discussion struct {
	base    string
	target  string
	surface string
	file    string
}

// markCommentActions fills the menu state for a threaded list: who may reply,
// edit or delete, and where those forms post. It recurses into replies because
// they are rendered inside their root's card.
func (w *Web) markCommentActions(r *http.Request, m *repo.Meta, d discussion, comments []commentView, canDiscuss bool) {
	pr := w.principal(r)
	acl, _ := m.ACL()
	name := w.accountName(r)
	csrf := ""
	if pr != nil {
		csrf = pr.session.CSRF
	}
	for i := range comments {
		c := &comments[i]
		c.CSRF = csrf
		c.Target = d.target
		c.ReplyURL = d.base
		c.ThreadSection = strings.TrimPrefix(d.target, "#")
		c.Surface = d.surface
		c.FilePath = d.file
		c.DiscussionURL = strings.TrimSuffix(d.base, "/comments") + "#c-" + c.ID
		c.CanReply = canDiscuss && !c.Deleted
		c.CanEdit = !c.Deleted && canModerateComment(acl, name, c.Author)
		c.CanDelete = c.CanEdit
		if c.CanEdit {
			url := d.base + "/" + c.ID
			c.EditURL = url + "/edit"
			c.DeleteURL = url + "/delete"
		}
		c.CanResolve = canDiscuss && c.Resolvable && !c.Deleted
		if c.CanResolve {
			url := d.base + "/" + c.ID
			c.ResolveURL = url + "/resolve"
			c.ReopenURL = url + "/unresolve"
		}
		w.markCommentActions(r, m, d, c.Replies, canDiscuss)
	}
}

// reviewFileThreads groups the Enriched review comments into one-level threads
// and marks each with the Files-tab actions. Every thread swaps itself in place:
// its target is the thread wrapper, while the forms carry enough context for a
// plain form post to come back to the same file.
func (w *Web) reviewFileThreads(r *http.Request, m *repo.Meta, req *metadata.Request, filePath string, comments []commentView) []commentView {
	threaded := threadComments(comments)
	acl, _ := m.ACL()
	canDiscuss := w.canDiscuss(r, acl)
	base := "/" + m.Name + "/changes/" + req.ID + "/comments"
	for i := range threaded {
		root := &threaded[i]
		root.DOMID = reviewThreadDOMID(root)
		if root.Current {
			markInlineThread(root)
		}
		tmp := []commentView{*root}
		w.markCommentActions(r, m, discussion{
			base: base, target: "#" + root.DOMID, surface: "files", file: filePath,
		}, tmp, canDiscuss)
		threaded[i] = tmp[0]
	}
	return threaded
}

// markInlineThread marks a current Files-tab thread and its replies as rendered
// beneath their diff line, where the surrounding code already supplies the
// comment's context.
func markInlineThread(c *commentView) {
	if c == nil {
		return
	}
	c.Inline = true
	for i := range c.Replies {
		markInlineThread(&c.Replies[i])
	}
}

// reviewThreadDOMID names a thread root's wrapper on the Files tab. Current
// threads live on a diff line under #inline-c-<id>; outdated threads live in the
// file's outdated section under #outdated-c-<id>, so the two anchors never
// collide. The caller has already computed Current on the root.
func reviewThreadDOMID(root *commentView) string {
	if root == nil || root.ID == "" {
		return ""
	}
	if root.Current {
		return "inline-c-" + root.ID
	}
	return "outdated-c-" + root.ID
}

// reviewThreadRootID walks reply links to the top-level review comment a thread
// belongs to. It returns "" when the id is not a review comment on the request.
func reviewThreadRootID(req *metadata.Request, commentID string) string {
	if req == nil || commentID == "" {
		return ""
	}
	parents := make(map[string]string)
	for _, c := range req.AllReviewComments() {
		parents[c.ID] = c.ReplyTo
	}
	if _, ok := parents[commentID]; !ok {
		return ""
	}
	seen := make(map[string]bool)
	cur := commentID
	for {
		if seen[cur] {
			return cur
		}
		seen[cur] = true
		parent := parents[cur]
		if parent == "" {
			return cur
		}
		if _, ok := parents[parent]; !ok {
			return cur
		}
		cur = parent
	}
}

// commentSnippet reads the anchored blob and returns the lines around the
// comment, with the anchored line marked. The blob cache is per page, so many
// comments on one file cost one cat-file.
func buildCommentSnippet(g *git.Repo, a *metadata.Anchor, cache map[string][]string) *commentSnippet {
	const contextLines = 3
	if a == nil || a.Blob == "" || a.Line <= 0 {
		return nil
	}
	lines, ok := cache[a.Blob]
	if !ok {
		data, err := g.BlobBySHA(a.Blob)
		if err != nil || len(data) > 1<<20 {
			cache[a.Blob] = nil
			return nil
		}
		text := string(data)
		if strings.IndexByte(text, 0) >= 0 {
			cache[a.Blob] = nil
			return nil
		}
		lines = strings.Split(text, "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		cache[a.Blob] = lines
	}
	if a.Line > len(lines) {
		return nil
	}
	start := a.Line - contextLines
	if start < 1 {
		start = 1
	}
	end := a.Line + contextLines
	if end > len(lines) {
		end = len(lines)
	}
	out := &commentSnippet{Path: a.Path, Line: a.Line, Side: a.Side}
	for no := start; no <= end; no++ {
		out.Lines = append(out.Lines, commentSnippetLine{
			No: no, Text: lines[no-1], Anchor: no == a.Line,
		})
	}
	// Keep the default excerpt to three lines: one before, the anchor, and one
	// after whenever the file has them. Anything longer stays one click away.
	const previewLines = 3
	anchor := a.Line - start
	previewStart := anchor - 1
	if previewStart < 0 {
		previewStart = 0
	}
	if previewStart+previewLines > len(out.Lines) {
		previewStart = len(out.Lines) - previewLines
	}
	if previewStart < 0 {
		previewStart = 0
	}
	previewEnd := previewStart + previewLines
	if previewEnd > len(out.Lines) {
		previewEnd = len(out.Lines)
	}
	out.Preview = out.Lines[previewStart:previewEnd]
	out.HasMore = len(out.Lines) > len(out.Preview)
	return out
}

// threadView is the discussion section of an issue or a change request: a
// heading, the threaded comments, and one composer. Both surfaces render the same
// fragment; what differs is the id of the section, the URL the composer posts to,
// and the heading word.
type threadView struct {
	Page
	Name string
	// Section is the id of the element HTMX replaces, and Composer the id of the
	// form a link can jump to. Keeping both explicit is what lets one template
	// serve two pages without them colliding.
	Section  string
	Composer string
	// PostURL is where the composer posts. PushURL is the page a change request
	// stays on after posting; an issue has no tabs to stay on, so it is empty.
	PostURL string
	PushURL string
	// BackURL is where a "cancel this anchor" link returns.
	BackURL string
	// Title is the heading word and EmptyText is what the section says before the
	// first comment.
	Title     string
	EmptyText string
	// Topic is the issue or change request id the comments belong to.
	Topic string

	CommentCount int
	Comments     []commentView
	Reviews      []reviewView
	CanDiscuss   bool
	// AllowFinding lets the composer post either a plain comment or a request
	// for changes.
	AllowFinding bool
	// Review marks a change-request discussion, where requests for changes get
	// filter chips.
	Review  bool
	Filter  string
	Filters []threadFilter
	// Target is the diff line the composer was opened from, when it was opened from
	// a line rather than from the thread.
	Target      *commentTarget
	ThreadError string
	// Draft keeps what the reader typed when a comment write is refused, and
	// PostedComment names the comment just added so the browser can move focus
	// and scroll to it after the swap.
	Draft         commentDraft
	PostedComment string
	// ReviewDraft restores a refused review-summary edit into its card.
	ReviewDraft reviewEditDraft
}

// commentDraft is the unsent text and choice of a comment form. It exists so a
// validation failure can re-render the thread with the reader's work still in
// the inline reply composer (or the general composer) they used.
type commentDraft struct {
	Body    string
	ReplyTo string
}

// reviewEditDraft is the unsent summary and error for one review card. It exists
// so a refused edit re-renders with the card's form open and the reader's text.
type reviewEditDraft struct {
	ReviewID string
	Body     string
	Error    string
}

type threadFilter struct {
	Key    string
	Label  string
	URL    string
	Active bool
	Count  int
}

// thread fills the parts of a discussion section that are the same on both
// surfaces: the threaded comments and the action menus on their cards.
func (w *Web) thread(r *http.Request, m *repo.Meta, v threadView, views []commentView) threadView {
	acl, _ := m.ACL()
	v.Page = w.page(r, "")
	v.CanDiscuss = w.canDiscuss(r, acl)
	v.CommentCount = len(views)
	v.Comments = threadComments(views)
	w.markCommentActions(r, m, discussion{base: v.PostURL, target: "#" + v.Section}, v.Comments, v.CanDiscuss)
	applyCommentDraft(&v)
	return v
}

// applyCommentDraft moves a refused inline reply's text and error back onto
// the card that owns that composer. The general composer reads v.Draft itself.
func applyCommentDraft(v *threadView) {
	if v == nil || v.Draft.ReplyTo == "" {
		return
	}
	var walk func([]commentView)
	walk = func(list []commentView) {
		for i := range list {
			c := &list[i]
			if c.ID == v.Draft.ReplyTo {
				c.ReplyOpen = true
				c.ReplyBody = v.Draft.Body
				c.ReplyError = v.ThreadError
			}
			walk(c.Replies)
		}
	}
	walk(v.Comments)
}

// applyReviewDraft restores a refused review-summary edit into its card so the
// form stays open with the attempted text and the reason it was refused.
func applyReviewDraft(v *threadView) {
	if v == nil || v.ReviewDraft.ReviewID == "" {
		return
	}
	for i := range v.Reviews {
		rv := &v.Reviews[i]
		if rv.ID != v.ReviewDraft.ReviewID {
			continue
		}
		rv.Editing = true
		rv.EditValue = v.ReviewDraft.Body
		rv.EditError = v.ReviewDraft.Error
	}
}

package metadata

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/internal/format"
)

// ReviewThreadResolution changes one review thread's resolution state. Empty
// State means resolved.
type ReviewThreadResolution struct {
	CommentID string
	State     string
}

// Review states record what a reviewer concluded. A review is attached to the
// exact head it reviewed and groups the review comments submitted with it.
const (
	ReviewStateCommented        = "commented"
	ReviewStateChangesRequested = "changes_requested"
	ReviewStateApproved         = "approved"
	ReviewStateDismissed        = "dismissed"
)

var reviewStates = []string{
	ReviewStateCommented,
	ReviewStateChangesRequested,
	ReviewStateApproved,
	ReviewStateDismissed,
}

// Review is one submitted review on a change request. Its inline comments live
// under reviews/<review>/comments/, each with its own thread state at
// changes/<request>/threads/<comment>.md. The review body is the summary.
type Review struct {
	ID       string
	Author   string
	Created  time.Time
	State    string
	Base     string
	Head     string
	Body     string
	Comments []Comment
}

// RequestReviewBatch is a complete review submission: the review record, new
// inline review comments, replies to existing review comments, and thread
// resolutions. Every item is applied in one metadata commit, so a rejected item
// cannot leave a partial review behind.
type RequestReviewBatch struct {
	Review   *Review
	Comments []*Comment
	Replies  []*Comment
	Resolves []ReviewThreadResolution
	// ExpectedBase and ExpectedHead are the target the reviewer saw. When set
	// they must still match the request inside the write, so a stale form cannot
	// review or approve a target that moved underneath it.
	ExpectedBase string
	ExpectedHead string
	// DropDraft removes the submitting actor's review draft in the same commit
	// as the submitted review, so a successful submission never leaves a draft
	// behind pointing at comments that are now published.
	DropDraft bool
}

// RequestReviewResult reports what the batch actually wrote.
type RequestReviewResult struct {
	Review   *Review
	Comments []*Comment
	Replies  []*Comment
	Resolved []string
	Threads  map[string]ThreadState
	Changed  bool
}

// ValidReviewState reports whether state is a review decision this forge stores.
func ValidReviewState(state string) bool {
	for _, value := range reviewStates {
		if value == state {
			return true
		}
	}
	return false
}

// RequestReviewIDs returns the request and review a reviews/ path names.
func RequestReviewIDs(path string) (requestID, reviewID string, ok bool) {
	m := requestReviewRE.FindStringSubmatch(path)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// IsRequestReviewPath reports whether path is a submitted review on a request.
func IsRequestReviewPath(path string) bool {
	_, _, ok := RequestReviewIDs(path)
	return ok
}

// Review returns the review with the given id, or nil when it is not present.
func (r *Request) Review(id string) *Review {
	if r == nil {
		return nil
	}
	for i := range r.Reviews {
		if r.Reviews[i].ID == id {
			return &r.Reviews[i]
		}
	}
	return nil
}

func reviewCommentOf(req *Request, commentID string) (*Comment, *Review, bool) {
	if req == nil {
		return nil, nil, false
	}
	for ri := range req.Reviews {
		rv := &req.Reviews[ri]
		for ci := range rv.Comments {
			if rv.Comments[ci].ID == commentID {
				return &rv.Comments[ci], rv, true
			}
		}
	}
	return nil, nil, false
}

// AllReviewComments returns every review comment across the request's reviews,
// in review order and each review's comment order.
func (r *Request) AllReviewComments() []Comment {
	if r == nil {
		return nil
	}
	var out []Comment
	for ri := range r.Reviews {
		out = append(out, r.Reviews[ri].Comments...)
	}
	return out
}

// ActiveChangesRequested returns the latest changes_requested decision from each
// reviewer on the request's current base and head. A later approved or dismissed
// review from the same reviewer supersedes it; a commented review is neutral.
func (r *Request) ActiveChangesRequested() []Review {
	if r == nil {
		return nil
	}
	decisions := map[string]Review{}
	for _, rv := range r.Reviews {
		if rv.Head != r.Head {
			continue
		}
		if rv.Base != "" && rv.Base != r.Base {
			continue
		}
		switch rv.State {
		case ReviewStateApproved, ReviewStateChangesRequested, ReviewStateDismissed:
			decisions[rv.Author] = rv
		}
	}
	var out []Review
	for _, rv := range decisions {
		if rv.State == ReviewStateChangesRequested {
			out = append(out, rv)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.Before(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ReviewCommentIsFinding reports whether a review comment opens an actionable
// review thread: a top-level, non-deleted comment submitted with a
// changes_requested review. Comments on commented or approved reviews are
// informational notes and do not become review debt.
func ReviewCommentIsFinding(reviewState string, c *Comment) bool {
	return reviewState == ReviewStateChangesRequested && c != nil && !c.Deleted && c.ReplyTo == ""
}

// OpenReviewThreads returns the ids of top-level review comments from
// changes_requested reviews that are still open. Deleted comments, resolved
// threads, and informational comments from other review states are excluded.
func (r *Request) OpenReviewThreads() []string {
	if r == nil {
		return nil
	}
	var open []string
	for ri := range r.Reviews {
		rv := &r.Reviews[ri]
		for ci := range rv.Comments {
			c := &rv.Comments[ci]
			if !ReviewCommentIsFinding(rv.State, c) {
				continue
			}
			if ts, ok := r.Threads[c.ID]; ok && ts.State == ThreadResolved {
				continue
			}
			open = append(open, c.ID)
		}
	}
	sort.Strings(open)
	return open
}

func parseReviewRecord(reviewID, raw, path string) (Review, string) {
	r := Review{ID: reviewID, State: ReviewStateCommented}
	head, body, err := Split([]byte(raw))
	if err != nil {
		return r, fmt.Sprintf("%s: %v", path, err)
	}
	var m struct {
		Author  string `yaml:"author"`
		Created string `yaml:"created"`
		State   string `yaml:"state"`
		Base    string `yaml:"base"`
		Head    string `yaml:"head"`
	}
	if err := Decode(head, &m); err != nil {
		return r, fmt.Sprintf("%s: cannot parse frontmatter: %v", path, err)
	}
	r.Author = strings.TrimSpace(m.Author)
	if r.Author == "" {
		return r, fmt.Sprintf("%s: author is required", path)
	}
	if !assigneeRE.MatchString(r.Author) {
		return r, fmt.Sprintf("%s: author %q is not an account name", path, r.Author)
	}
	if m.Created == "" {
		return r, fmt.Sprintf("%s: created is required", path)
	}
	t, err := time.Parse(time.RFC3339, m.Created)
	if err != nil {
		return r, fmt.Sprintf("%s: created must be RFC3339: %v", path, err)
	}
	r.Created = t.UTC()
	r.State = strings.TrimSpace(m.State)
	if r.State == "" {
		r.State = ReviewStateCommented
	}
	if !ValidReviewState(r.State) {
		return r, fmt.Sprintf("%s: state must be one of %s, got %q", path, strings.Join(reviewStates, ", "), r.State)
	}
	r.Base = strings.TrimSpace(m.Base)
	if r.Base != "" && !validBranchName(r.Base) {
		return r, fmt.Sprintf("%s: base must name the branch that was reviewed", path)
	}
	r.Head = strings.TrimSpace(m.Head)
	if !shaRE.MatchString(r.Head) {
		return r, fmt.Sprintf("%s: head must be the full 40-character commit id reviewed", path)
	}
	r.Body = strings.TrimLeft(body, "\n")
	if problems := bodyProblems(path, r.Body); len(problems) > 0 {
		return r, problems[0]
	}
	return r, ""
}

func renderReviewRecord(r Review) ([]byte, error) {
	d := NewDoc()
	d.Word("author", r.Author)
	d.Word("state", r.State)
	if r.Base != "" {
		d.Word("base", r.Base)
	}
	d.Word("head", r.Head)
	d.Word("created", r.Created.UTC().Format(time.RFC3339))
	return d.Bytes(strings.TrimRight(r.Body, "\n"))
}

// ParseReviewComment parses a review comment, including its optional line anchor
// and the head it was written against.
func ParseReviewComment(id, raw, path string) (Comment, string) {
	c := Comment{ID: id}
	head, body, err := Split([]byte(raw))
	if err != nil {
		return c, fmt.Sprintf("%s: %v (a review comment is frontmatter with author and created)", path, err)
	}
	var m struct {
		Author    string `yaml:"author"`
		Created   string `yaml:"created"`
		ReplyTo   string `yaml:"reply_to"`
		Deleted   bool   `yaml:"deleted"`
		Synthetic bool   `yaml:"synthetic"`
		Head      string `yaml:"head"`
		Path      string `yaml:"path"`
		Side      string `yaml:"side"`
		Line      int    `yaml:"line"`
		Blob      string `yaml:"blob"`
	}
	if err := Decode(head, &m); err != nil {
		return c, fmt.Sprintf("%s: cannot parse frontmatter: %v", path, err)
	}
	if err := Text(head, "author", m.Author); err != nil {
		return c, fmt.Sprintf("%s: author: %v", path, err)
	}
	c.Author = strings.TrimSpace(m.Author)
	if c.Author == "" {
		return c, fmt.Sprintf("%s: author is required", path)
	}
	t, err := time.Parse(time.RFC3339, m.Created)
	if err != nil {
		return c, fmt.Sprintf("%s: created is required and must be RFC3339: %v", path, err)
	}
	c.Created = t.UTC()
	c.ReplyTo = strings.TrimSpace(m.ReplyTo)
	if c.ReplyTo != "" && !voleid.Valid(c.ReplyTo) {
		return c, fmt.Sprintf("%s: reply_to must be the id of the comment being answered", path)
	}
	c.Deleted = m.Deleted
	c.Synthetic = m.Synthetic
	c.Body = strings.TrimLeft(body, "\n")
	if problems := bodyProblems(path, c.Body); len(problems) > 0 {
		return c, problems[0]
	}
	if c.Deleted && strings.TrimSpace(c.Body) != "" {
		return c, fmt.Sprintf("%s: a deleted comment keeps no body", path)
	}
	if prob := applyAnchor(&c, m.Path, m.Side, m.Line, m.Blob, path); prob != "" {
		return c, prob
	}
	c.Head = strings.TrimSpace(m.Head)
	if c.Head != "" && !shaRE.MatchString(c.Head) {
		return c, fmt.Sprintf("%s: head must be the full 40-character commit id reviewed", path)
	}
	return c, ""
}

func RenderReviewComment(c *Comment) ([]byte, error) {
	d := NewDoc()
	d.Word("author", c.Author)
	d.Word("created", c.Created.UTC().Format(time.RFC3339))
	d.Word("reply_to", c.ReplyTo)
	if c.Deleted {
		d.Word("deleted", "true")
	}
	if c.Synthetic {
		d.Word("synthetic", "true")
	}
	d.Word("head", c.Head)
	if c.Anchor != nil {
		d.Word("path", c.Anchor.Path)
		d.Word("side", c.Anchor.Side)
		d.Word("line", fmt.Sprintf("%d", c.Anchor.Line))
		d.Word("blob", c.Anchor.Blob)
	}
	return d.Bytes(strings.TrimRight(c.Body, "\n"))
}

// NewReviewComment builds a review comment with a fresh id.
func NewReviewComment(body, author string, now time.Time) (*Comment, error) {
	commentID, err := voleid.New(now)
	if err != nil {
		return nil, err
	}
	c := &Comment{ID: commentID, Author: strings.TrimSpace(author), Created: now.UTC(), Body: body}
	if err := validateComment(c); err != nil {
		return nil, err
	}
	return c, nil
}

func prepareReviewRecord(in *Review, actor string, now time.Time, newID func(time.Time) (string, error)) (*Review, error) {
	if in == nil {
		return nil, nil
	}
	r := *in
	if strings.TrimSpace(r.Author) == "" {
		r.Author = actor
	}
	r.Author = strings.TrimSpace(r.Author)
	if r.Author == "" || !assigneeRE.MatchString(r.Author) {
		return nil, fmt.Errorf("requests: %q is not an account name", r.Author)
	}
	if r.Created.IsZero() {
		r.Created = now.UTC()
	}
	if strings.TrimSpace(r.ID) == "" {
		id, err := newID(r.Created)
		if err != nil {
			return nil, err
		}
		r.ID = id
	}
	r.ID = strings.ToUpper(strings.TrimSpace(r.ID))
	if !voleid.Valid(r.ID) {
		return nil, fmt.Errorf("requests: review id %q is not a ULID", r.ID)
	}
	r.State = strings.TrimSpace(r.State)
	if r.State == "" {
		r.State = ReviewStateCommented
	}
	if !ValidReviewState(r.State) {
		return nil, fmt.Errorf("requests: review state must be one of %s, got %q", strings.Join(reviewStates, ", "), r.State)
	}
	r.Base = strings.TrimSpace(r.Base)
	if r.Base != "" && !validBranchName(r.Base) {
		return nil, fmt.Errorf("requests: review base must be a branch name, got %q", r.Base)
	}
	r.Head = strings.TrimSpace(r.Head)
	if r.Head != "" && !shaRE.MatchString(r.Head) {
		return nil, fmt.Errorf("requests: review head must be the full 40-character commit id, got %q", r.Head)
	}
	if problems := bodyProblems("review summary", r.Body); len(problems) > 0 {
		return nil, fmt.Errorf("requests: %s", problems[0])
	}
	r.Comments = nil
	return &r, nil
}

func prepareReviewComment(in *Comment, role, actor string, now time.Time, newID func(time.Time) (string, error)) (*Comment, error) {
	if in == nil {
		return nil, nil
	}
	c := *in
	if strings.TrimSpace(c.Author) == "" {
		c.Author = actor
	}
	if c.Created.IsZero() {
		c.Created = now.UTC()
	}
	if strings.TrimSpace(c.ID) == "" {
		id, err := newID(c.Created)
		if err != nil {
			return nil, err
		}
		c.ID = id
	}
	c.ID = strings.ToUpper(strings.TrimSpace(c.ID))
	if !voleid.Valid(c.ID) {
		return nil, fmt.Errorf("requests: comment id %q is not a ULID", c.ID)
	}
	switch role {
	case "comment":
		if strings.TrimSpace(c.ReplyTo) != "" {
			return nil, fmt.Errorf("requests: a new review comment cannot be a reply")
		}
	case "reply":
		if strings.TrimSpace(c.ReplyTo) == "" {
			return nil, fmt.Errorf("requests: a reply needs a comment to reply to")
		}
		if c.Anchor != nil {
			return nil, fmt.Errorf("requests: a reply cannot carry an anchor")
		}
	}
	return &c, nil
}

// applyReviewApproval keeps the current approval record in step with the
// reviewer's latest decision on the request's current target. A review pinned to
// an older head is history and never changes the current approval.
func applyReviewApproval(files map[string][]byte, r *Request, rv *Review) error {
	if rv == nil || rv.Head != r.Head || (rv.Base != "" && rv.Base != r.Base) {
		if rv != nil && rv.State == ReviewStateApproved {
			return fmt.Errorf("requests: an approving review must name the current base %q and head %s", r.Base, format.SHA(r.Head))
		}
		return nil
	}
	principal := rv.Author
	if principal == "" || !assigneeRE.MatchString(principal) {
		return fmt.Errorf("requests: %q is not an account name", principal)
	}
	approvalPath := fmt.Sprintf("%s/%s/%s/%s.md", ChangesDir, r.ID, approvalDir, principal)
	switch rv.State {
	case ReviewStateApproved:
		if r.State != "open" {
			return fmt.Errorf("requests: %s is %s, so it cannot be approved", r.ID, r.State)
		}
		if r.Author == principal {
			return fmt.Errorf("requests: the author cannot approve their own request")
		}
		raw, err := renderApproval(Approval{
			Principal: principal,
			Base:      r.Base,
			Head:      r.Head,
			Created:   rv.Created,
		})
		if err != nil {
			return err
		}
		files[approvalPath] = raw
	case ReviewStateChangesRequested, ReviewStateDismissed:
		if r.State == "open" {
			delete(files, approvalPath)
		}
	}
	return nil
}

// WriteRequestReview applies one review submission atomically.
func WriteRequestReview(g *git.Repo, requestID string, batch RequestReviewBatch, actor string, now time.Time) (*RequestReviewResult, error) {
	actor = strings.TrimSpace(actor)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	seq := 0
	nextTime := func() time.Time {
		t := now.Add(time.Duration(seq) * time.Millisecond)
		seq++
		return t
	}
	var lastIDTime time.Time
	newID := func(t time.Time) (string, error) {
		t = t.UTC()
		if !lastIDTime.IsZero() && !t.After(lastIDTime) {
			t = lastIDTime.Add(time.Millisecond)
		}
		lastIDTime = t
		return voleid.New(t)
	}
	review, err := prepareReviewRecord(batch.Review, actor, nextTime(), newID)
	if err != nil {
		return nil, err
	}
	comments := make([]*Comment, 0, len(batch.Comments))
	for _, in := range batch.Comments {
		c, err := prepareReviewComment(in, "comment", actor, nextTime(), newID)
		if err != nil {
			return nil, err
		}
		comments = append(comments, c)
	}
	// A changes_requested review with no inline comments still needs a thread
	// that can be resolved. Carry the summary as an unanchored review comment so
	// the review debt, resolve controls, and merge gate all see it.
	if review != nil && review.State == ReviewStateChangesRequested && len(comments) == 0 {
		body := review.Body
		if strings.TrimSpace(body) == "" {
			body = "Changes requested."
		}
		c, err := prepareReviewComment(&Comment{
			Body: body, Author: review.Author, Synthetic: true,
		}, "comment", actor, nextTime(), newID)
		if err != nil {
			return nil, err
		}
		comments = append(comments, c)
	}
	replies := make([]*Comment, 0, len(batch.Replies))
	for _, in := range batch.Replies {
		c, err := prepareReviewComment(in, "reply", actor, nextTime(), newID)
		if err != nil {
			return nil, err
		}
		replies = append(replies, c)
	}
	resolutions := make([]ReviewThreadResolution, 0, len(batch.Resolves))
	for _, r := range batch.Resolves {
		id := strings.TrimSpace(r.CommentID)
		if id == "" {
			return nil, fmt.Errorf("requests: a thread resolution needs a comment id")
		}
		state := strings.TrimSpace(r.State)
		if state == "" {
			state = ThreadResolved
		}
		if state != ThreadOpen && state != ThreadResolved {
			return nil, fmt.Errorf("requests: thread state must be %q or %q", ThreadOpen, ThreadResolved)
		}
		resolutions = append(resolutions, ReviewThreadResolution{CommentID: id, State: state})
	}
	if len(comments) > 0 && review == nil {
		return nil, fmt.Errorf("requests: review comments need a review")
	}
	anyNew := review != nil || len(comments) > 0 || len(replies) > 0

	result := &RequestReviewResult{}
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		res := &RequestReviewResult{Threads: map[string]ThreadState{}}
		r, err := loadFrom(files, requestID)
		if err != nil {
			return err
		}
		if batch.ExpectedBase != "" && r.Base != batch.ExpectedBase {
			return fmt.Errorf(
				"requests: %s moved base from %s to %s before the review was written; reload and submit again",
				requestID, batch.ExpectedBase, r.Base)
		}
		if batch.ExpectedHead != "" && r.Head != batch.ExpectedHead {
			return fmt.Errorf(
				"requests: %s moved from %s to %s before the review was written; reload and submit again",
				requestID, format.SHA(batch.ExpectedHead), format.SHA(r.Head))
		}
		type loc struct {
			reviewID string
			state    string
			comment  Comment
		}
		locs := map[string]loc{}
		for _, rv := range r.Reviews {
			for _, c := range rv.Comments {
				locs[c.ID] = loc{reviewID: rv.ID, state: rv.State, comment: c}
			}
		}
		var rv *Review
		if review != nil {
			copyReview := *review
			if copyReview.Base == "" {
				copyReview.Base = r.Base
			}
			if copyReview.Head == "" {
				copyReview.Head = r.Head
			}
			if !shaRE.MatchString(copyReview.Head) {
				return fmt.Errorf("requests: %s has no head commit to record with the review", requestID)
			}
			path := RequestReviewPath(requestID, copyReview.ID)
			if _, exists := files[path]; exists {
				return fmt.Errorf("requests: review %s already exists", copyReview.ID)
			}
			raw, err := renderReviewRecord(copyReview)
			if err != nil {
				return err
			}
			files[path] = raw
			rv = &copyReview
			res.Review = rv
			if err := applyReviewApproval(files, r, rv); err != nil {
				return err
			}
		}
		addComment := func(c *Comment, reviewID, reviewState string, reply bool) error {
			if strings.TrimSpace(c.Author) == "" {
				return fmt.Errorf("requests: a review comment needs an author")
			}
			if err := validateComment(c); err != nil {
				return err
			}
			if c.Head == "" {
				c.Head = r.Head
				if rv != nil {
					c.Head = rv.Head
				}
			}
			if c.Head != "" && !shaRE.MatchString(c.Head) {
				return fmt.Errorf("requests: review comment head must be a full commit id")
			}
			if c.Anchor != nil {
				var check Comment
				if prob := applyAnchor(&check, c.Anchor.Path, c.Anchor.Side, c.Anchor.Line, c.Anchor.Blob, "comment"); prob != "" {
					return fmt.Errorf("requests: %s", prob)
				}
			}
			if reply {
				if c.ReplyTo == "" {
					return fmt.Errorf("requests: a reply needs a comment to reply to")
				}
				parent, ok := locs[c.ReplyTo]
				if !ok {
					return fmt.Errorf("requests: reply_to %s is not a review comment on %s", c.ReplyTo, requestID)
				}
				if parent.comment.Deleted {
					return fmt.Errorf("requests: reply_to %s is a deleted review comment", c.ReplyTo)
				}
			} else if c.ReplyTo != "" {
				return fmt.Errorf("requests: a new review comment cannot carry reply_to")
			}
			path := ReviewCommentPath(requestID, reviewID, c.ID)
			if _, exists := files[path]; exists {
				return fmt.Errorf("requests: comment %s already exists", c.ID)
			}
			raw, err := RenderReviewComment(c)
			if err != nil {
				return err
			}
			files[path] = raw
			if err := writeAttachmentPointers(files, reviewCommentAttachmentPrefix(requestID, reviewID, c.ID), "comment", c.Attachments); err != nil {
				return fmt.Errorf("requests: %w", err)
			}
			locs[c.ID] = loc{reviewID: reviewID, state: reviewState, comment: *c}
			return nil
		}
		if rv != nil {
			for _, in := range comments {
				c := *in
				if c.Head == "" {
					c.Head = rv.Head
				}
				if err := addComment(&c, rv.ID, rv.State, false); err != nil {
					return err
				}
				res.Comments = append(res.Comments, &c)
			}
			// The parser derives review comments from files; keep the result's
			// review record focused on the review itself.
			rv.Comments = nil
		}
		for _, in := range replies {
			c := *in
			parent, ok := locs[c.ReplyTo]
			if !ok {
				return fmt.Errorf("requests: reply_to %s is not a review comment on %s", c.ReplyTo, requestID)
			}
			if c.Head == "" {
				c.Head = parent.comment.Head
				if c.Head == "" {
					c.Head = r.Head
				}
			}
			if err := addComment(&c, parent.reviewID, parent.state, true); err != nil {
				return err
			}
			res.Replies = append(res.Replies, &c)
		}
		// A later approval or dismissal from the same reviewer supersedes their
		// requested-changes decision, so their synthetic summary thread resolves
		// with it. Explicit resolutions in this batch still win.
		allResolutions := append([]ReviewThreadResolution(nil), resolutions...)
		if rv != nil && (rv.State == ReviewStateApproved || rv.State == ReviewStateDismissed) {
			seen := map[string]bool{}
			for _, resolution := range allResolutions {
				seen[resolution.CommentID] = true
			}
			for _, prior := range r.Reviews {
				if prior.Author != rv.Author || prior.State != ReviewStateChangesRequested {
					continue
				}
				if prior.Head != rv.Head || (prior.Base != "" && prior.Base != rv.Base) {
					continue
				}
				for _, pc := range prior.Comments {
					if !pc.Synthetic || pc.ReplyTo != "" || pc.Deleted || seen[pc.ID] {
						continue
					}
					if existing, ok := r.Threads[pc.ID]; ok && existing.State == ThreadResolved {
						continue
					}
					allResolutions = append(allResolutions, ReviewThreadResolution{
						CommentID: pc.ID, State: ThreadResolved,
					})
					seen[pc.ID] = true
				}
			}
		}
		threadChanged := false
		for _, resolution := range allResolutions {
			loc, ok := locs[resolution.CommentID]
			if !ok {
				return fmt.Errorf("requests: no review comment %s on %s", resolution.CommentID, requestID)
			}
			if loc.comment.ReplyTo != "" {
				return fmt.Errorf("requests: only a top-level review comment can be resolved")
			}
			if loc.comment.Deleted {
				return fmt.Errorf("requests: review comment %s is deleted", resolution.CommentID)
			}
			if !ReviewCommentIsFinding(loc.state, &loc.comment) {
				return fmt.Errorf("requests: review comment %s is not from a changes_requested review", resolution.CommentID)
			}
			if existing, ok := r.Threads[resolution.CommentID]; ok && existing.State == resolution.State {
				continue
			}
			if r.Head == "" || !shaRE.MatchString(r.Head) {
				return fmt.Errorf("requests: %s has no head commit to record with the resolution", requestID)
			}
			ts := ThreadState{Thread: resolution.CommentID, State: resolution.State, By: actor, Head: r.Head, Created: now.UTC()}
			raw, err := renderThreadState(ts)
			if err != nil {
				return err
			}
			files[RequestThreadPath(requestID, resolution.CommentID)] = raw
			res.Threads[resolution.CommentID] = ts
			res.Resolved = append(res.Resolved, resolution.CommentID)
			threadChanged = true
		}
		if !anyNew && !threadChanged {
			return ErrNoChange
		}
		if batch.DropDraft {
			deleteReviewDraftFiles(files, requestID, actor)
		}
		if _, err := loadFrom(files, requestID); err != nil {
			return err
		}
		res.Changed = true
		result = res
		return nil
	}, fmt.Sprintf("request: review on %s", requestID), actorOr(actor, commentBatchAuthor(review, comments, replies)))
	if errors.Is(err, ErrNoChange) {
		result = &RequestReviewResult{Review: review, Comments: comments, Replies: replies}
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

// EditRequestReview replaces one submitted review's summary in place. The
// review's identity, decision, author, and reviewed base and head stay as they
// were, so correcting prose cannot move an approval or start a new review. The
// file path stays too: git history is the record of what the summary said.
func EditRequestReview(g *git.Repo, requestID, reviewID, body, actor string) (*Review, error) {
	reviewID = strings.ToUpper(strings.TrimSpace(reviewID))
	body = strings.TrimRight(body, "\n")
	if problems := bodyProblems("review summary", body); len(problems) > 0 {
		return nil, fmt.Errorf("requests: %s", problems[0])
	}
	var out *Review
	_, err := git.CommitFilesBy(g, Ref, func(files map[string][]byte) (string, error) {
		r, err := loadFrom(files, requestID)
		if err != nil {
			return "", err
		}
		rv := r.Review(reviewID)
		if rv == nil {
			return "", fmt.Errorf("requests: no review %s on %s", reviewID, requestID)
		}
		if strings.TrimRight(rv.Body, "\n") == body {
			out = rv
			return actorOr(actor, rv.Author), ErrNoChange
		}
		rv.Body = body
		raw, err := renderReviewRecord(*rv)
		if err != nil {
			return "", err
		}
		files[RequestReviewPath(requestID, rv.ID)] = raw
		out = rv
		return actorOr(actor, rv.Author), nil
	}, fmt.Sprintf("request: edit review %s on %s", reviewID, requestID))
	if errors.Is(err, ErrNoChange) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

func commentBatchAuthor(review *Review, comments, replies []*Comment) string {
	if review != nil && review.Author != "" {
		return review.Author
	}
	for _, c := range comments {
		if c.Author != "" {
			return c.Author
		}
	}
	for _, c := range replies {
		if c.Author != "" {
			return c.Author
		}
	}
	return ""
}

// AddReviewReply appends a reply to an existing review comment, writing it
// under that comment's review.
func AddReviewReply(g *git.Repo, requestID, parentID string, c *Comment, actor string) error {
	if strings.TrimSpace(c.Author) == "" {
		c.Author = actor
	}
	if c.Created.IsZero() {
		c.Created = time.Now().UTC()
	}
	c.ReplyTo = parentID
	c.Anchor = nil
	if err := validateComment(c); err != nil {
		return err
	}
	raw, err := RenderReviewComment(c)
	if err != nil {
		return err
	}
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, requestID)
		if err != nil {
			return err
		}
		parent, rv, ok := reviewCommentOf(r, parentID)
		if !ok {
			return fmt.Errorf("requests: reply_to %s is not a review comment on %s", parentID, requestID)
		}
		if parent.Deleted {
			return fmt.Errorf("requests: reply_to %s is a deleted review comment", parentID)
		}
		if c.Head == "" {
			c.Head = parent.Head
			if c.Head == "" {
				c.Head = r.Head
			}
		}
		if prob := checkCommentReply(rv.Comments, c); prob != "" {
			return fmt.Errorf("requests: %s", prob)
		}
		path := ReviewCommentPath(requestID, rv.ID, c.ID)
		if _, exists := files[path]; exists {
			return fmt.Errorf("requests: comment %s already exists", c.ID)
		}
		files[path] = raw
		if err := writeAttachmentPointers(files, reviewCommentAttachmentPrefix(requestID, rv.ID, c.ID), "comment", c.Attachments); err != nil {
			return fmt.Errorf("requests: %w", err)
		}
		_, err = loadFrom(files, requestID)
		return err
	}, fmt.Sprintf("request: review reply on %s", requestID), actor)
	return err
}

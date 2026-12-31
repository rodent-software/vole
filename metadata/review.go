package metadata

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
)

// ReviewThreadResolution changes the resolution state of one existing finding
// thread. An empty State means ThreadResolved, which is what a review that
// resolved a finding normally wants.
type ReviewThreadResolution struct {
	CommentID string
	State     string
}

// RequestReviewBatch is a complete review write: an optional summary comment,
// top-level review comments/findings, replies to existing threads, and thread
// resolutions. Every item is applied in one metadata commit, so a rejected item
// cannot leave a partial review behind.
type RequestReviewBatch struct {
	Summary  *Comment
	Comments []*Comment
	Replies  []*Comment
	Resolves []ReviewThreadResolution
}

// RequestReviewResult reports what the batch actually wrote. Summary, Comments
// and Replies contain the comments with their generated ids, timestamps, heads
// and anchors filled in. Resolved lists the thread ids whose state changed.
type RequestReviewResult struct {
	Summary  *Comment
	Comments []*Comment
	Replies  []*Comment
	Resolved []string
	Threads  map[string]ThreadState
	Changed  bool
}

// WriteRequestReview applies a batch of review comments and thread resolutions
// to one request in a single metadata commit.
//
// Comments may be supplied ready-made (as the CLI does, after resolving anchors
// against the clone) or as drafts with only Body set: missing ids, timestamps,
// authors, heads and default kinds are filled in exactly as an individual
// comment write would fill them. The whole batch is validated against the tree
// it is about to change and committed at once, so a bad item rejects the batch
// without moving the branch. If the batch only asks to resolve threads that are
// already in that state, Changed is false and no commit is made.
func WriteRequestReview(g *git.Repo, requestID string, batch RequestReviewBatch, actor string, now time.Time) (*RequestReviewResult, error) {
	actor = strings.TrimSpace(actor)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	result := &RequestReviewResult{Threads: map[string]ThreadState{}}

	// Prepare fresh copies before entering CommitFiles so every retry inside the
	// compare-and-swap uses the same comments and ids, and a validation failure
	// is reported before any tree work. Generated timestamps advance by one
	// millisecond per item and generated ids are monotonic, so comments created
	// together keep their payload order instead of sorting by random ULID entropy.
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
	summary, err := prepareReviewComment(batch.Summary, "summary", actor, nextTime(), newID)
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
		if actor == "" {
			return nil, fmt.Errorf("requests: %q is not an account name", actor)
		}
		if !assigneeRE.MatchString(actor) {
			return nil, fmt.Errorf("requests: %q is not an account name", actor)
		}
		resolutions = append(resolutions, ReviewThreadResolution{CommentID: id, State: state})
	}

	anyNew := summary != nil || len(comments) > 0 || len(replies) > 0
	threadChanged := false
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		// A compare-and-swap retry re-runs the whole decision on a fresh tree.
		// Start from empty results and recompute both the files and the report.
		result.Resolved = nil
		result.Threads = map[string]ThreadState{}
		result.Changed = false
		threadChanged = false
		r, err := loadFrom(files, requestID)
		if err != nil {
			return err
		}
		// Work from the request's current comments so reply validation sees both
		// existing comments and earlier comments in this same batch.
		existing := append([]Comment(nil), r.Comments...)
		workingThreads := make(map[string]ThreadState, len(r.Threads)+len(resolutions))
		for id, ts := range r.Threads {
			workingThreads[id] = ts
		}

		add := func(c *Comment) error {
			// A review comment records the request head it was written against,
			// just as `vole change comment` does. Keep a head the caller already
			// supplied: its anchor was computed against that head, which may differ
			// from a newer head seen on a compare-and-swap retry.
			if c.Head == "" {
				c.Head = r.Head
			}
			if c.Kind == "" {
				c.Kind = CommentKindComment
			}
			if c.ReplyTo != "" {
				if c.Kind != CommentKindComment {
					return fmt.Errorf("requests: kind only belongs on a new top-level comment; replies belong to their parent thread")
				}
				if c.Anchor != nil {
					return fmt.Errorf("requests: a reply cannot carry an anchor: a reply belongs to its parent thread")
				}
			}
			if err := validateComment(c); err != nil {
				return err
			}
			if c.Anchor != nil {
				var check Comment
				if prob := applyAnchor(&check, c.Anchor.Path, c.Anchor.Side, c.Anchor.Line, c.Anchor.Blob, "comment"); prob != "" {
					return fmt.Errorf("requests: %s", prob)
				}
			}
			if prob := checkCommentReply(existing, c); prob != "" {
				return fmt.Errorf("requests: %s", prob)
			}
			path := RequestCommentPath(requestID, c.ID)
			if _, exists := files[path]; exists {
				return fmt.Errorf("requests: comment %s already exists", c.ID)
			}
			raw, err := RenderComment(c)
			if err != nil {
				return err
			}
			files[path] = raw
			if err := writeAttachmentPointers(files, requestAttachmentPrefix(requestID, c.ID), "comment", c.Attachments); err != nil {
				return fmt.Errorf("requests: %w", err)
			}
			existing = append(existing, *c)
			return nil
		}

		if summary != nil {
			if summary.Head == "" {
				summary.Head = r.Head
			}
			summary.ReplyTo = ""
			summary.Anchor = nil
			summary.Kind = CommentKindComment
			if err := add(summary); err != nil {
				return err
			}
		}
		for _, c := range comments {
			if c.Kind == "" {
				c.Kind = CommentKindComment
			}
			if err := add(c); err != nil {
				return err
			}
		}
		for _, c := range replies {
			if strings.TrimSpace(c.ReplyTo) == "" {
				return fmt.Errorf("requests: a reply needs a comment to reply to")
			}
			if c.Kind != "" && c.Kind != CommentKindComment {
				return fmt.Errorf("requests: kind only belongs on a new top-level comment; replies belong to their parent thread")
			}
			c.Kind = CommentKindComment
			if err := add(c); err != nil {
				return err
			}
		}

		if len(resolutions) > 0 {
			if r.Head == "" || !shaRE.MatchString(r.Head) {
				return fmt.Errorf("requests: %s has no head commit to record with the resolution", requestID)
			}
			for _, res := range resolutions {
				var found *Comment
				for i := range existing {
					if existing[i].ID == res.CommentID {
						c := existing[i]
						found = &c
						break
					}
				}
				if found == nil {
					return fmt.Errorf("requests: no comment %s on %s", res.CommentID, requestID)
				}
				if found.ReplyTo != "" {
					return fmt.Errorf("requests: only a top-level finding can be resolved")
				}
				if !found.IsFinding() {
					return fmt.Errorf("requests: comment %s is a comment, not a finding", res.CommentID)
				}
				if found.Deleted {
					return fmt.Errorf("requests: comment %s is deleted", res.CommentID)
				}
				if existingState, ok := workingThreads[res.CommentID]; ok && existingState.State == res.State {
					continue
				}
				ts := ThreadState{Thread: res.CommentID, State: res.State, By: actor, Head: r.Head, Created: now.UTC()}
				raw, err := renderThreadState(ts)
				if err != nil {
					return err
				}
				workingThreads[res.CommentID] = ts
				files[RequestThreadPath(requestID, res.CommentID)] = raw
				threadChanged = true
				result.Threads[res.CommentID] = ts
				foundChanged := false
				for _, id := range result.Resolved {
					if id == res.CommentID {
						foundChanged = true
						break
					}
				}
				if !foundChanged {
					result.Resolved = append(result.Resolved, res.CommentID)
				}
			}
		}

		if !anyNew && !threadChanged {
			return ErrNoChange
		}
		// Check the tree the commit will publish, not just the pieces we wrote:
		// this mirrors the validation the push boundary applies.
		if _, err := loadFrom(files, requestID); err != nil {
			return err
		}
		result.Changed = true
		return nil
	}, fmt.Sprintf("request: review on %s", requestID), actorOr(actor, commentBatchAuthor(summary, comments, replies)))

	if errors.Is(err, ErrNoChange) {
		result.Changed = false
		result.Summary = summary
		result.Comments = comments
		result.Replies = replies
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	result.Changed = true
	result.Summary = summary
	result.Comments = comments
	result.Replies = replies
	return result, nil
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
	case "summary":
		if strings.TrimSpace(c.ReplyTo) != "" || c.Anchor != nil {
			return nil, fmt.Errorf("requests: a review summary cannot be a reply or carry an anchor")
		}
		if c.Kind != "" && c.Kind != CommentKindComment {
			return nil, fmt.Errorf("requests: the review summary is a comment, not a finding")
		}
		c.Kind = CommentKindComment
	case "reply":
		c.ReplyTo = strings.TrimSpace(c.ReplyTo)
		if c.Anchor != nil {
			return nil, fmt.Errorf("requests: a reply cannot carry an anchor: a reply belongs to its parent thread")
		}
		if c.Kind != "" && c.Kind != CommentKindComment {
			return nil, fmt.Errorf("requests: kind only belongs on a new top-level comment; replies belong to their parent thread")
		}
		c.Kind = CommentKindComment
	}
	return &c, nil
}

func commentBatchAuthor(summary *Comment, comments, replies []*Comment) string {
	if summary != nil && summary.Author != "" {
		return summary.Author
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

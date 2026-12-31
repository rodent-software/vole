// Change requests are a proposed update to a branch,
// plus the approvals that allow it through.
//
//	refs/heads/vole
//	  changes/<ulid>/change.md                 frontmatter + body
//	  changes/<ulid>/approvals/<principal>.md  frontmatter, no body
//
// Every file on the metadata branch is frontmatter markdown, so one reader and
// one writer cover issues, change requests, comments and approvals. A record
// with no prose (an approval) ends at the closing fence.
//
// An approval names the exact commit it reviewed. That is the whole point: a
// general "I approve this request" is worthless, because the head can move
// afterwards. If the head changes, the approvals no longer match and the gate
// closes again. A request opened from a branch follows that branch, so a push moves
// its head; a request opened from a bare commit stays pinned to that commit.
//
// Landing is either a push the pre-receive hook accepts — it permits a protected
// branch when the push carries an approved request — or the server's own merge
// (forge/landing), which asks the same gate before it moves the ref. A request names
// the issues it closes, and landing closes them in the same commit that records the
// merge, so a merged request and a closed issue cannot disagree.
package metadata

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/internal/format"
)

const (
	changeName         = "change.md"
	approvalDir        = "approvals"
	commentDir         = "comments"
	reviewDir          = "reviews"
	maxRequestTitleLen = 200
)

var (
	shaRE = regexp.MustCompile(`^[0-9a-f]{40}$`)
	// Path shapes inside changes/<request>/. Discussion comments, reviews,
	// review comments, approvals, and thread state each have one owner. The
	// directory comes from ChangesDir so the parser and writer cannot drift.
	requestChangeRE        = regexp.MustCompile(`^` + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/change\.md$`)
	requestApprovalRE      = regexp.MustCompile(`^` + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/approvals/([a-z0-9][a-z0-9_-]{1,31})\.md$`)
	requestCommentRE       = regexp.MustCompile(`^` + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/comments/([0-9A-HJKMNP-TV-Z]{26})\.md$`)
	requestThreadRE        = regexp.MustCompile(`^` + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/threads/([0-9A-HJKMNP-TV-Z]{26})\.md$`)
	requestReviewRE        = regexp.MustCompile(`^` + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/reviews/([0-9A-HJKMNP-TV-Z]{26})\.md$`)
	requestReviewCommentRE = regexp.MustCompile(`^` + regexp.QuoteMeta(ChangesDir) + `/([0-9A-HJKMNP-TV-Z]{26})/reviews/([0-9A-HJKMNP-TV-Z]{26})/comments/([0-9A-HJKMNP-TV-Z]{26})\.md$`)
)

type Request struct {
	ID     string
	Title  string
	Author string // account name: what the approval gate compares against
	Base   string // branch name, e.g. "main"
	Head   string // commit sha under review
	// HeadRef is the branch the request follows, e.g. "contrib/alice/fix". A push
	// that moves that branch moves Head to the new tip, which makes approvals of the
	// old tip stale and asks for checks on the new one. It is empty for requests
	// opened from a bare commit, for older records, and for a request whose branch
	// has been deleted (Head keeps the last tip it saw).
	HeadRef     string
	State       string // open | merged | closed
	Created     time.Time
	Description string
	Attachments []Attachment
	// MergedBase is what Base pointed at before the landing. It is the "before" side
	// of a merged request: once the head is in the base, a diff against the base as
	// it is now is empty, so the record has to name where the branch started from.
	// It is empty on a record written before this field existed and on a landing that
	// found the head already in the base, which had no base tip of its own to name.
	MergedBase string
	// MergedHead is the commit that landed on Base, which is the head itself for a
	// fast-forward and a merge commit otherwise. It is empty unless State is
	// "merged": a request that claims a landing has to name one, so the file can
	// never say "merged" without a commit behind it.
	MergedHead string
	MergedBy   string // account that ran the merge
	MergedAt   time.Time
	// Closes are the issues this request is a promise to close. Landing writes
	// closed onto each of them in the same commit that marks the request merged, so
	// a request cannot be merged with its issues still open, and an issue cannot be
	// closed by a merge that did not happen.
	Closes    []string
	Approvals []Approval
	Comments  []Comment
	// Reviews are submitted reviews on the request. Each review owns its inline
	// review comments and is pinned to the head it reviewed.
	Reviews []Review
	// Threads is the resolution state of review comment threads, keyed by the
	// root review-comment id. A thread with no entry is open.
	Threads map[string]ThreadState
}

// Comment is a remark on a request. It is the same file shape as a comment on an
// issue — author, created, then the body — so one reader and one writer cover
// both, and the ownership rule at the push boundary applies to both.

type Approval struct {
	Principal string
	// Base is the branch the approver agreed the head should land on. It is part
	// of the approval, not of the request, so editing a request's base later does
	// not silently repoint an approval at a different branch.
	Base    string
	Head    string
	Created time.Time
}

func (r *Request) Open() bool { return r.State == "open" }

// ApprovedBy reports whether principal approved this exact head.
func (r *Request) ApprovedBy(principal string) bool {
	for _, a := range r.Approvals {
		if a.Principal == principal && a.Head == r.Head && a.Base == r.Base {
			return true
		}
	}
	return false
}

// meta is the frontmatter head of change.md. Field names are part of the
// public format. There is no updated field: the commit carries the time.
type requestMeta struct {
	Title      string   `yaml:"title"`
	Author     string   `yaml:"author"`
	Base       string   `yaml:"base"`
	Head       string   `yaml:"head"`
	HeadRef    string   `yaml:"head_ref"`
	State      string   `yaml:"state"`
	Closes     []string `yaml:"closes"`
	Created    string   `yaml:"created"`
	MergedBase string   `yaml:"merged_base"`
	MergedHead string   `yaml:"merged_head"`
	MergedBy   string   `yaml:"merged_by"`
	MergedAt   string   `yaml:"merged_at"`
}

// Load reads and validates every request on the metadata branch.
func LoadRequests(g *git.Repo, ref string) ([]*Request, error) {
	commit, err := g.RevParse(ref)
	if err != nil {
		return nil, err
	}
	return LoadRequestsAt(g, commit)
}

// LoadRequestsAt reads the change requests at a commit that has already been
// resolved. It exists so a caller that needs both the index and the request
// list resolves the metadata ref once, not once per reader.
func LoadRequestsAt(g *git.Repo, commit string) ([]*Request, error) {
	if commit == "" {
		return nil, nil
	}
	contents, err := readMetadata(g, commit, ChangesDir)
	if err != nil {
		return nil, err
	}
	return ParseRequests(contents)
}

// LoadRequestAt reads one change request and its comments at a commit that has
// already been resolved, without reading the rest of the tree. The index reads
// the entity a changed path belongs to, and a detail page reads the one request
// it shows.
func LoadRequestAt(g *git.Repo, commit, id string) (*Request, bool, error) {
	if !voleid.Valid(id) {
		return nil, false, nil
	}
	if commit == "" {
		return nil, false, nil
	}
	contents, err := readMetadata(g, commit, ChangesDir+"/"+id)
	if err != nil {
		return nil, false, err
	}
	if len(contents) == 0 {
		return nil, false, nil
	}
	list, err := ParseRequests(contents)
	if err != nil {
		return nil, false, err
	}
	if len(list) == 0 {
		return nil, false, nil
	}
	return list[0], true, nil
}

// NewRequests returns the requests that were added between two commits on the
// metadata branch. A missing or zero old commit means the branch is being created,
// so every request in it is new.
//
// Repository policy applies when a request is opened, not to the requests that
// were already there. Comparing ids rather than paths is what keeps an edit to an
// existing request from being mistaken for a new one.
func NewRequests(g *git.Repo, oldCommit, newCommit string) ([]*Request, error) {
	if newCommit == "" || newCommit == git.ZeroSHA {
		return nil, nil
	}
	current, err := LoadRequestsAt(g, newCommit)
	if err != nil {
		return nil, err
	}
	if oldCommit == "" || oldCommit == git.ZeroSHA {
		return current, nil
	}
	previous, err := LoadRequestsAt(g, oldCommit)
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(previous))
	for _, req := range previous {
		known[req.ID] = true
	}
	out := make([]*Request, 0, len(current))
	for _, req := range current {
		if !known[req.ID] {
			out = append(out, req)
		}
	}
	return out, nil
}

// RequestIDFromPath returns the request a metadata path belongs to. A changed
// file names its entity through this, so a comment or an approval updates the
// request it belongs to and nothing else.
func RequestIDFromPath(path string) (string, bool) {
	for _, re := range []*regexp.Regexp{requestChangeRE, requestApprovalRE, requestCommentRE, requestThreadRE, requestReviewRE, requestReviewCommentRE} {
		if m := re.FindStringSubmatch(path); m != nil {
			return m[1], true
		}
	}
	return "", false
}

// Parse turns requests paths into requests, validating as it goes.
func ParseRequests(contents map[string]string) ([]*Request, error) {
	var problems []string
	byID := map[string]*Request{}
	ensure := func(id string) *Request {
		req := byID[id]
		if req == nil {
			req = &Request{ID: id, State: "open"}
			byID[id] = req
		}
		return req
	}

	paths := make([]string, 0, len(contents))
	for p := range contents {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	type pendingAttachment struct {
		requestID string
		commentID string
		path      string
		a         Attachment
	}
	type pendingComment struct {
		reqID    string
		comment  Comment
		path     string
		legacy   bool
		reviewID string
	}
	var pending []pendingAttachment
	var requestComments []pendingComment
	var reviewComments []pendingComment
	explicitReviews := map[string]map[string]bool{}

	for _, path := range paths {
		if !strings.HasPrefix(path, ChangesDir+"/") {
			continue
		}
		if m := requestChangeRE.FindStringSubmatch(path); m != nil {
			applyRequest(ensure(m[1]), contents[path], path, &problems)
			continue
		}
		if m := requestApprovalRE.FindStringSubmatch(path); m != nil {
			req := ensure(m[1])
			a, prob := parseApproval(m[2], contents[path], path)
			if prob != "" {
				problems = append(problems, prob)
				continue
			}
			req.Approvals = append(req.Approvals, a)
			continue
		}
		if m := requestThreadRE.FindStringSubmatch(path); m != nil {
			req := ensure(m[1])
			ts, prob := parseThreadState(m[2], contents[path], path)
			if prob != "" {
				problems = append(problems, prob)
				continue
			}
			if req.Threads == nil {
				req.Threads = map[string]ThreadState{}
			}
			req.Threads[m[2]] = ts
			continue
		}
		if m := requestReviewRE.FindStringSubmatch(path); m != nil {
			req := ensure(m[1])
			review, prob := parseReviewRecord(m[2], contents[path], path)
			if prob != "" {
				problems = append(problems, prob)
				continue
			}
			req.Reviews = append(req.Reviews, review)
			if explicitReviews[m[1]] == nil {
				explicitReviews[m[1]] = map[string]bool{}
			}
			explicitReviews[m[1]][m[2]] = true
			continue
		}
		if m := requestReviewCommentRE.FindStringSubmatch(path); m != nil {
			c, prob := ParseReviewComment(m[3], contents[path], path)
			if prob != "" {
				problems = append(problems, prob)
				continue
			}
			reviewComments = append(reviewComments, pendingComment{reqID: m[1], comment: c, path: path, reviewID: m[2]})
			continue
		}
		if m := requestCommentRE.FindStringSubmatch(path); m != nil {
			c, prob := parseLegacyRequestComment(m[2], contents[path], path)
			if prob != "" {
				problems = append(problems, prob)
				continue
			}
			requestComments = append(requestComments, pendingComment{reqID: m[1], comment: c, path: path, legacy: true})
			continue
		}
		if info, ok := ParseRequestAttachmentPath(path); ok {
			a, prob := parseAttachmentPointer(path, info.Name, contents[path])
			if prob != "" {
				problems = append(problems, prob)
				continue
			}
			pending = append(pending, pendingAttachment{requestID: info.ID, commentID: info.CommentID, path: path, a: a})
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"%s: not part of the change format (expected %s/<ulid>/%s, approvals/<account>.md, comments/<ulid>.md, threads/<ulid>.md, reviews/<ulid>.md, reviews/<ulid>/comments/<ulid>.md or attachments/<path>)", path, ChangesDir, changeName))
	}

	// Legacy finding comments and their replies become synthetic reviews while the
	// data is still in the old layout. Grouping is by author and reviewed head,
	// and the review id is the earliest root comment id so the same group stays
	// stable when the tree is migrated.
	legacyByID := map[string]map[string]Comment{}
	for _, pc := range requestComments {
		if legacyByID[pc.reqID] == nil {
			legacyByID[pc.reqID] = map[string]Comment{}
		}
		legacyByID[pc.reqID][pc.comment.ID] = pc.comment
	}
	isLegacyReviewRoot := func(c Comment) bool {
		return c.IsFinding() || c.Anchor != nil
	}
	legacyReview := map[string]bool{} // requestID + ":" + commentID
	for _, pc := range requestComments {
		c := pc.comment
		if c.ReplyTo != "" {
			continue
		}
		if isLegacyReviewRoot(c) {
			legacyReview[pc.reqID+":"+c.ID] = true
		}
	}
	rootOfLegacy := func(reqID string, c Comment) bool {
		byID := legacyByID[reqID]
		seen := map[string]bool{}
		for cur := c; cur.ID != ""; {
			if seen[cur.ID] {
				return false
			}
			seen[cur.ID] = true
			if legacyReview[reqID+":"+cur.ID] {
				return true
			}
			if cur.ReplyTo == "" {
				return false
			}
			parent, ok := byID[cur.ReplyTo]
			if !ok {
				return false
			}
			cur = parent
		}
		return false
	}

	type legacyGroup struct {
		reqID    string
		key      string
		reviewID string
		comments []Comment
	}
	groups := map[string]*legacyGroup{}
	for _, pc := range requestComments {
		if rootOfLegacy(pc.reqID, pc.comment) {
			// Find the review-like ancestor that roots this thread.
			root := pc.comment
			for root.ReplyTo != "" {
				parent, ok := legacyByID[pc.reqID][root.ReplyTo]
				if !ok {
					break
				}
				root = parent
			}
			key := pc.reqID + "\x00" + root.Author + "\x00" + root.Head
			g := groups[key]
			if g == nil {
				g = &legacyGroup{reqID: pc.reqID, key: key}
				groups[key] = g
			}
			g.comments = append(g.comments, pc.comment)
			continue
		}
		ensure(pc.reqID).Comments = append(ensure(pc.reqID).Comments, pc.comment)
	}
	for _, g := range groups {
		var roots []Comment
		for _, c := range g.comments {
			if c.ReplyTo == "" {
				roots = append(roots, c)
			}
		}
		sort.Slice(roots, func(i, j int) bool { return commentBefore(roots[i], roots[j]) })
		if len(roots) == 0 {
			continue
		}
		reviewID := roots[0].ID
		root := roots[0]
		review := Review{ID: reviewID, Author: root.Author, Created: root.Created,
			State: ReviewStateCommented, Head: root.Head, Comments: g.comments}
		req := ensure(g.reqID)
		req.Reviews = append(req.Reviews, review)
	}

	// New review comments need their review record. Existing review records were
	// parsed above; fill placeholders, then reject paths whose review does not exist.
	for _, pc := range reviewComments {
		req := ensure(pc.reqID)
		var target *Review
		for i := range req.Reviews {
			if req.Reviews[i].ID == pc.reviewID {
				target = &req.Reviews[i]
				break
			}
		}
		if target == nil {
			if explicitReviews[pc.reqID] == nil {
				explicitReviews[pc.reqID] = map[string]bool{}
			}
			explicitReviews[pc.reqID][pc.reviewID] = true
			req.Reviews = append(req.Reviews, Review{ID: pc.reviewID, State: ReviewStateCommented})
			target = &req.Reviews[len(req.Reviews)-1]
		}
		target.Comments = append(target.Comments, pc.comment)
	}
	// Reject explicit review comments that had no review record. Legacy synthetic
	// groups have no review file but are not in explicitReviews.
	for reqID, reviews := range explicitReviews {
		req := byID[reqID]
		if req == nil {
			continue
		}
		for reviewID := range reviews {
			found := false
			for _, rv := range req.Reviews {
				if rv.ID == reviewID && rv.Author != "" {
					found = true
					break
				}
			}
			if !found {
				problems = append(problems, fmt.Sprintf("%s/%s/%s/%s.md: missing review record", ChangesDir, reqID, reviewDir, reviewID))
			}
		}
	}

	// Attach files to their request, review comment, or discussion comment.
	allComments := map[string]*Comment{}
	for _, req := range byID {
		for i := range req.Comments {
			allComments[req.Comments[i].ID] = &req.Comments[i]
		}
		for ri := range req.Reviews {
			for ci := range req.Reviews[ri].Comments {
				allComments[req.Reviews[ri].Comments[ci].ID] = &req.Reviews[ri].Comments[ci]
			}
		}
	}
	for _, p := range pending {
		req := byID[p.requestID]
		if req == nil {
			problems = append(problems, fmt.Sprintf("%s: attachment belongs to missing change %s", p.path, p.requestID))
			continue
		}
		if p.commentID == "" {
			req.Attachments = append(req.Attachments, p.a)
			continue
		}
		if c := allComments[p.commentID]; c != nil {
			c.Attachments = append(c.Attachments, p.a)
			continue
		}
		problems = append(problems, fmt.Sprintf("%s: attachment belongs to missing comment %s", p.path, p.commentID))
	}

	out := make([]*Request, 0, len(byID))
	for _, req := range byID {
		if req.Title == "" {
			problems = append(problems, fmt.Sprintf("%s/%s/%s: title is required", ChangesDir, req.ID, changeName))
		}
		sort.Slice(req.Attachments, func(i, j int) bool { return req.Attachments[i].Name < req.Attachments[j].Name })
		for i := range req.Comments {
			sort.Slice(req.Comments[i].Attachments, func(a, b int) bool {
				return req.Comments[i].Attachments[a].Name < req.Comments[i].Attachments[b].Name
			})
		}
		for _, a := range req.Approvals {
			if a.Principal == req.Author {
				problems = append(problems, fmt.Sprintf(
					"%s/%s/%s/%s.md: the author cannot approve their own request", ChangesDir, req.ID, approvalDir, a.Principal))
			}
		}
		sort.Slice(req.Approvals, func(i, j int) bool { return req.Approvals[i].Principal < req.Approvals[j].Principal })
		sort.Slice(req.Comments, func(i, j int) bool { return commentBefore(req.Comments[i], req.Comments[j]) })
		sort.Slice(req.Reviews, func(i, j int) bool {
			if !req.Reviews[i].Created.Equal(req.Reviews[j].Created) {
				return req.Reviews[i].Created.Before(req.Reviews[j].Created)
			}
			return req.Reviews[i].ID < req.Reviews[j].ID
		})
		problems = append(problems, commentReplyProblems(req.Comments, ChangesDir+"/"+req.ID)...)
		for ri := range req.Reviews {
			rv := &req.Reviews[ri]
			sort.Slice(rv.Comments, func(i, j int) bool { return commentBefore(rv.Comments[i], rv.Comments[j]) })
			for i := range rv.Comments {
				sort.Slice(rv.Comments[i].Attachments, func(a, b int) bool {
					return rv.Comments[i].Attachments[a].Name < rv.Comments[i].Attachments[b].Name
				})
			}
			problems = append(problems, commentReplyProblems(rv.Comments, ChangesDir+"/"+req.ID+"/"+reviewDir+"/"+rv.ID)...)
			if rv.Author == "" || rv.Head == "" || rv.State == "" {
				problems = append(problems, fmt.Sprintf("%s/%s/%s/%s.md: review record is incomplete", ChangesDir, req.ID, reviewDir, rv.ID))
			}
		}
		for rootID, ts := range req.Threads {
			c, _, ok := reviewCommentOf(req, rootID)
			if !ok {
				problems = append(problems, fmt.Sprintf(
					"%s/%s/threads/%s.md: thread names missing review comment %s", ChangesDir, req.ID, rootID, rootID))
				continue
			}
			if c.ReplyTo != "" {
				problems = append(problems, fmt.Sprintf(
					"%s/%s/threads/%s.md: only a top-level review comment can be a thread", ChangesDir, req.ID, rootID))
			}
			if c.Deleted {
				problems = append(problems, fmt.Sprintf(
					"%s/%s/threads/%s.md: a deleted review comment cannot be resolved", ChangesDir, req.ID, rootID))
			}
			_ = ts
		}
		out = append(out, req)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })

	if len(problems) > 0 {
		return nil, &ValidationError{Problems: problems}
	}
	return out, nil
}

func applyRequest(req *Request, raw, path string, problems *[]string) {
	head, body, err := Split([]byte(raw))
	if err != nil {
		*problems = append(*problems, fmt.Sprintf("%s: %v", path, err))
		return
	}
	var m requestMeta
	if err := Decode(head, &m); err != nil {
		*problems = append(*problems, fmt.Sprintf("%s: cannot parse frontmatter: %v", path, err))
		return
	}
	if err := Text(head, "title", m.Title); err != nil {
		*problems = append(*problems, fmt.Sprintf("%s: title: %v", path, err))
	}
	if err := Text(head, "author", m.Author); err != nil {
		*problems = append(*problems, fmt.Sprintf("%s: author: %v", path, err))
	}
	req.Title = strings.TrimSpace(m.Title)
	if len(req.Title) > maxRequestTitleLen {
		*problems = append(*problems, fmt.Sprintf("%s: title is %d bytes, limit %d", path, len(req.Title), maxRequestTitleLen))
	}
	req.Author = strings.TrimSpace(m.Author)
	if req.Author == "" {
		*problems = append(*problems, fmt.Sprintf("%s: author is required", path))
	} else if !assigneeRE.MatchString(req.Author) {
		*problems = append(*problems, fmt.Sprintf(
			"%s: author %q is not an account name", path, req.Author))
	}
	req.Base = strings.TrimSpace(m.Base)
	if !validBranchName(req.Base) {
		*problems = append(*problems, fmt.Sprintf("%s: base must be a branch name, got %q", path, req.Base))
	}
	req.Head = strings.TrimSpace(m.Head)
	if req.Head != "" && !shaRE.MatchString(req.Head) {
		*problems = append(*problems, fmt.Sprintf("%s: head must be a full 40-character commit id, got %q", path, req.Head))
	}
	// HeadRef names the branch this request follows. It needs a commit behind it so
	// a reader that cannot see the branch still knows what was last reviewed.
	req.HeadRef = strings.TrimSpace(m.HeadRef)
	if req.HeadRef != "" {
		switch {
		case !validBranchName(req.HeadRef):
			*problems = append(*problems, fmt.Sprintf(
				"%s: head_ref must be a branch name, got %q", path, req.HeadRef))
		case req.Head == "":
			*problems = append(*problems, fmt.Sprintf(
				"%s: head_ref names a branch, so head must name the commit it pointed at", path))
		}
	}
	if m.State == "" {
		m.State = "open"
	}
	switch m.State {
	case "open", "merged", "closed":
		req.State = m.State
	default:
		*problems = append(*problems, fmt.Sprintf("%s: state must be open, merged or closed, got %q", path, m.State))
	}
	if m.Created == "" {
		*problems = append(*problems, fmt.Sprintf("%s: created is required", path))
	} else if t, err := time.Parse(time.RFC3339, m.Created); err != nil {
		*problems = append(*problems, fmt.Sprintf("%s: created must be RFC3339: %v", path, err))
	} else {
		req.Created = t.UTC()
	}
	// A link to an issue is a promise that a merge closes it, so the id has to be
	// one this instance could have issued. Existence is checked by the writer, which
	// has the issues tree; the format is all a reader of one file can know.
	closes, closeProblems := parseCloses(m.Closes, path)
	*problems = append(*problems, closeProblems...)
	req.Closes = closes
	// The merged fields are the record of a landing, so they only exist on a merged
	// request. A file that says "merged" without naming a commit is refused rather
	// than shown as landed, and a stale merged_head left on a reopened request is
	// refused too: the next landing writes a new one. merged_base is the one optional
	// member: it was added after the first landings and a landing that found the head
	// already in the base has no base tip of its own to name.
	req.MergedBase = strings.TrimSpace(m.MergedBase)
	req.MergedHead = strings.TrimSpace(m.MergedHead)
	req.MergedBy = strings.TrimSpace(m.MergedBy)
	if req.State == "merged" {
		// merged_base is optional because it was added after the first landings, so a
		// file without one is an older record, not a broken one. A file that names one
		// has to name a commit.
		if req.MergedBase != "" && !shaRE.MatchString(req.MergedBase) {
			*problems = append(*problems, fmt.Sprintf(
				"%s: merged_base must be the full commit id the base pointed at before the landing", path))
		}
		if !shaRE.MatchString(req.MergedHead) {
			*problems = append(*problems, fmt.Sprintf(
				"%s: state is merged, so merged_head must be the full commit id that landed", path))
		}
		if req.MergedBy == "" {
			*problems = append(*problems, fmt.Sprintf("%s: state is merged, so merged_by is required", path))
		} else if !assigneeRE.MatchString(req.MergedBy) {
			*problems = append(*problems, fmt.Sprintf("%s: merged_by %q is not an account name", path, req.MergedBy))
		}
		if m.MergedAt == "" {
			*problems = append(*problems, fmt.Sprintf("%s: state is merged, so merged_at is required", path))
		} else if t, err := time.Parse(time.RFC3339, m.MergedAt); err != nil {
			*problems = append(*problems, fmt.Sprintf("%s: merged_at must be RFC3339: %v", path, err))
		} else {
			req.MergedAt = t.UTC()
		}
	} else if req.MergedBase != "" || req.MergedHead != "" || req.MergedBy != "" || strings.TrimSpace(m.MergedAt) != "" {
		*problems = append(*problems, fmt.Sprintf(
			"%s: merged_base, merged_head, merged_by and merged_at only belong on a merged request (state is %q)", path, req.State))
	}
	req.Description = body
	*problems = append(*problems, bodyProblems(path, body)...)
}

// validBranchName is the file-format check for base and head_ref: one line, no
// spaces, and not a full ref. It is deliberately looser than git's ref rules because
// the branch a request names may not exist yet on the reader's side, and because git
// is the authority where the branch does exist (Repo.ValidBranch at the writer). A
// reader that refused a name git accepts would reject a request written correctly.
func validBranchName(name string) bool {
	if name == "" || strings.HasPrefix(name, "refs/") || strings.ContainsAny(name, " \t") {
		return false
	}
	return ValidText(name) == nil
}

// parseCloses validates and normalises the issues a request closes: full ids, no
// duplicates, sorted, so two writers that link the same issues render the same file.
func parseCloses(raw []string, path string) ([]string, []string) {
	var problems []string
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if !voleid.Valid(id) {
			problems = append(problems, fmt.Sprintf(
				"%s: closes %q is not a full 26-character issue id", path, id))
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out, problems
}

func parseApproval(principal, raw, path string) (Approval, string) {
	a := Approval{Principal: principal}
	if !assigneeRE.MatchString(principal) {
		return a, fmt.Sprintf("%s: the file name must be the approver's account name", path)
	}
	head, _, err := Split([]byte(raw))
	if err != nil {
		return a, fmt.Sprintf("%s: %v", path, err)
	}
	var m struct {
		Base    string `yaml:"base"`
		Head    string `yaml:"head"`
		Created string `yaml:"created"`
	}
	if err := Decode(head, &m); err != nil {
		return a, fmt.Sprintf("%s: cannot parse frontmatter: %v", path, err)
	}
	if !shaRE.MatchString(m.Head) {
		return a, fmt.Sprintf("%s: head must be the full commit id that was reviewed", path)
	}
	a.Head = m.Head
	if !validBranchName(m.Base) {
		return a, fmt.Sprintf("%s: base must name the branch you approved (e.g. \"main\")", path)
	}
	a.Base = m.Base
	t, err := time.Parse(time.RFC3339, m.Created)
	if err != nil {
		return a, fmt.Sprintf("%s: created must be RFC3339: %v", path, err)
	}
	a.Created = t.UTC()
	return a, ""
}

// RequestCommentPath is where a discussion comment on a request lives.
func RequestCommentPath(requestID, commentID string) string {
	return fmt.Sprintf("%s/%s/%s/%s.md", ChangesDir, requestID, commentDir, commentID)
}

// ReviewCommentPath is where a review comment on a request lives.
func ReviewCommentPath(requestID, reviewID, commentID string) string {
	return fmt.Sprintf("%s/%s/%s/%s/%s/%s.md", ChangesDir, requestID, reviewDir, reviewID, commentDir, commentID)
}

// ReviewPath is where a submitted review on a request lives.
func RequestReviewPath(requestID, reviewID string) string {
	return fmt.Sprintf("%s/%s/%s/%s.md", ChangesDir, requestID, reviewDir, reviewID)
}

// RequestCommentIDs returns the request, comment, and optional review id a
// comments/ path names. ReviewID is empty for a discussion comment.
func RequestCommentIDs(path string) (requestID, commentID, reviewID string, ok bool) {
	if m := requestReviewCommentRE.FindStringSubmatch(path); m != nil {
		return m[1], m[3], m[2], true
	}
	if m := requestCommentRE.FindStringSubmatch(path); m != nil {
		return m[1], m[2], "", true
	}
	return "", "", "", false
}

// IsRequestCommentPath reports whether path is a discussion or review comment on
// a request. The hook uses it to apply comment authorship and scope rules.
func IsRequestCommentPath(path string) bool {
	_, _, _, ok := RequestCommentIDs(path)
	return ok
}

// IsRequestReviewCommentPath reports whether path is a review comment on a request.
func IsRequestReviewCommentPath(path string) bool {
	return requestReviewCommentRE.FindStringSubmatch(path) != nil
}

// ApprovalPath returns the principal an approvals/ path belongs to, or "".
func ApprovalPath(path string) string {
	m := requestApprovalRE.FindStringSubmatch(path)
	if m == nil {
		return ""
	}
	return m[2]
}

// Validate checks the requests subtree at commit.
func ValidateRequests(g *git.Repo, commit string) []string {
	if commit == "" || commit == git.ZeroSHA {
		return nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return []string{fmt.Sprintf("cannot read the changes tree: %v", err)}
	}
	paths, shas := metadataPaths(blobs, ChangesDir)
	if problems := metadataSizeProblems(paths, shas, g); len(problems) > 0 {
		return problems
	}
	contents, err := readBlobs(g, paths, shas)
	if err != nil {
		return []string{err.Error()}
	}
	if _, err := ParseRequests(contents); err != nil {
		var ve *ValidationError
		if errors.As(err, &ve) {
			return ve.Problems
		}
		return []string{err.Error()}
	}
	return nil
}

// ApprovalRequirement is what the gate needs to decide: how many approvals, and
// which commit is being landed.
type ApprovalRequirement struct {
	// Branch is the short branch name being pushed to, e.g. "main".
	Branch string
	// NewTip is the commit being written.
	NewTip string
	// OldTip is the commit currently at the branch.
	OldTip string
	// Required is the number of distinct approvals the ACL demands.
	Required int
	// Eligible, when set, filters approvals to the principals whose statement
	// still counts — an active account that currently holds maintain or admin on
	// the repository. Nil means every approval counts, which is only right for a
	// caller with no roster to consult.
	Eligible func(principal string) bool
}

// counts reports whether an approval from this principal is one the requirement
// accepts.
func (r ApprovalRequirement) counts(principal string) bool {
	return r.Eligible == nil || r.Eligible(principal)
}

// Merge describes an approved outcome: the request that authorised the push and
// the principals whose approvals matched. PathRules names the path-scoped policy
// rules that also had to be satisfied, when any matched the landing.
type Merge struct {
	Request   *Request
	Approvers []string
	PathRules []string
}

// TreeMismatchError is a pushed merge commit whose parents name a request but whose
// tree carries something else. It is separate from "no match" because the refusal
// has to say what is wrong: the commit has the shape of a landing without being one.
type TreeMismatchError struct {
	Request   *Request
	NewTip    string
	Expected  string
	Actual    string
	Conflicts []string
}

func (e *TreeMismatchError) Error() string {
	if len(e.Conflicts) > 0 {
		return fmt.Sprintf(
			"the merge commit %s resolves conflicts between %s and change request %s (head %s) that "+
				"nobody reviewed. Push the branch, resolve the conflicts there, and get the new head "+
				"approved and tested",
			format.SHA(e.NewTip), e.Request.Base, e.Request.ID, format.SHA(e.Request.Head))
	}
	return fmt.Sprintf(
		"the merge commit %s does not carry the result of merging %s into this branch: "+
			"its tree is %s, but the merge of change request %s (head %s) is %s. "+
			"A merge may not add content nobody approved; push the branch and merge it with Vole instead",
		format.SHA(e.NewTip), e.Request.Base, format.SHA(e.Actual), e.Request.ID,
		format.SHA(e.Request.Head), format.SHA(e.Expected))
}

// FindApprovedMatch reports whether a push to a protected branch is authorised by
// an approved request.
//
// Two shapes are accepted:
//
//	fast-forward  the new tip *is* the approved head
//	merge         the new tip is a merge whose parents are the old tip and the
//	              approved head (either order)
//
// Anything else is rejected. In particular "the approved head is an ancestor of
// the new tip" is NOT accepted: it would let anyone append unapproved commits to
// an approved one and land them together.
func FindApprovedMatch(g *git.Repo, list []*Request, req ApprovalRequirement) (*Merge, error) {
	if req.Required <= 0 {
		return nil, nil
	}
	var nearest error
	for _, r := range list {
		if r.State != "open" || r.Base != req.Branch || r.Head == "" {
			continue
		}
		matches := false
		switch {
		case r.Head == req.NewTip:
			matches = true
		case req.OldTip != "" && req.OldTip != git.ZeroSHA && g != nil:
			parents, err := g.CommitParents(req.NewTip)
			if err != nil {
				nearest = err
				continue
			}
			if len(parents) == 2 {
				matches = (parents[0] == req.OldTip && parents[1] == r.Head) ||
					(parents[1] == req.OldTip && parents[0] == r.Head)
			}
			if matches {
				// Parents alone are not enough: "merge, then push" could carry a tree
				// nobody approved. A landing merge must be exactly the merge of the
				// reviewed head and the branch tip.
				expected, conflicts, err := g.MergeTree(req.OldTip, r.Head)
				if err != nil {
					nearest = err
					continue
				}
				if len(conflicts) > 0 {
					// A conflict has no clean merge to compare against. Refuse it and
					// let the author push a new head rather than accepting a resolution
					// the server did not review.
					nearest = &TreeMismatchError{
						Request: r, NewTip: req.NewTip, Conflicts: conflicts,
					}
					continue
				}
				actual, err := g.TreeOf(req.NewTip)
				if err != nil {
					nearest = err
					continue
				}
				if actual != expected {
					nearest = &TreeMismatchError{
						Request: r, NewTip: req.NewTip, Expected: expected, Actual: actual,
					}
					continue
				}
			}
		}
		if !matches {
			continue
		}
		// An approval is counted only while the person who wrote it still holds
		// the standing to give it. Retirement and demotion both have to reach
		// here: the file stays on the branch, so counting the file alone would let
		// a revoked maintainer keep landing changes.
		var approvers []string
		for _, a := range r.Approvals {
			if a.Head == r.Head && a.Base == r.Base && req.counts(a.Principal) {
				approvers = append(approvers, a.Principal)
			}
		}
		if len(approvers) >= req.Required {
			return &Merge{Request: r, Approvers: approvers}, nil
		}
	}
	return nil, nearest
}

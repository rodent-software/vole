package metadata

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/internal/format"
)

// New builds a request with a fresh ULID. Nothing is assigned server-side, so
// concurrent authors never contend.
func NewRequest(title, body, author, base, head string, now time.Time) (*Request, error) {
	id, err := voleid.New(now)
	if err != nil {
		return nil, err
	}
	r := &Request{
		ID:          id,
		Title:       strings.TrimSpace(title),
		Author:      strings.TrimSpace(author),
		Base:        base,
		Head:        head,
		State:       "open",
		Created:     now.UTC(),
		Description: body,
	}
	if err := validateRequestForWrite(r); err != nil {
		return nil, err
	}
	return r, nil
}

func validateRequestForWrite(r *Request) error {
	if r.Title == "" {
		return fmt.Errorf("requests: title is required")
	}
	if len(r.Title) > maxRequestTitleLen {
		return fmt.Errorf("requests: title is %d bytes, limit %d", len(r.Title), maxRequestTitleLen)
	}
	if r.Author == "" {
		return fmt.Errorf("requests: author is required")
	}
	if problems := bodyProblems("body", r.Description); len(problems) > 0 {
		return fmt.Errorf("requests: %s", problems[0])
	}
	if err := validateAttachments("request", r.Attachments); err != nil {
		return fmt.Errorf("requests: %w", err)
	}
	if !assigneeRE.MatchString(r.Author) {
		return fmt.Errorf("requests: author %q is not an account name", r.Author)
	}
	if !validBranchName(r.Base) {
		return fmt.Errorf("requests: base %q is not a branch name", r.Base)
	}
	if r.Head != "" && !shaRE.MatchString(r.Head) {
		return fmt.Errorf("requests: head %q is not a full commit id", r.Head)
	}
	if r.HeadRef != "" {
		if !validBranchName(r.HeadRef) {
			return fmt.Errorf("requests: head_ref %q is not a branch name", r.HeadRef)
		}
		if r.Head == "" {
			return fmt.Errorf("requests: head_ref names a branch, so head must name the commit it pointed at")
		}
	}
	if r.MergedBase != "" && !shaRE.MatchString(r.MergedBase) {
		return fmt.Errorf("requests: merged base %q is not a full commit id", r.MergedBase)
	}
	if _, problems := parseCloses(r.Closes, "request"); len(problems) > 0 {
		return fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return nil
}

// renderRequest writes a request as one file: the head names the branch and the
// commit under review, the body says why.
func renderRequest(r *Request) ([]byte, error) {
	d := NewDoc()
	d.Text("title", r.Title)
	d.Word("state", r.State)
	d.Word("author", r.Author)
	d.Word("base", r.Base)
	d.Word("head", r.Head)
	if r.HeadRef != "" {
		d.Word("head_ref", r.HeadRef)
	}
	d.List("closes", r.Closes)
	d.Word("created", r.Created.UTC().Format(time.RFC3339))
	if r.State == "merged" {
		if r.MergedBase != "" {
			d.Word("merged_base", r.MergedBase)
		}
		d.Word("merged_head", r.MergedHead)
		d.Word("merged_by", r.MergedBy)
		d.Word("merged_at", r.MergedAt.UTC().Format(time.RFC3339))
	}
	return d.Bytes(strings.TrimRight(r.Description, "\n"))
}

// renderApproval writes an approval: three constrained fields and no body.
func renderApproval(a Approval) ([]byte, error) {
	d := NewDoc()
	d.Word("base", a.Base)
	d.Word("head", a.Head)
	d.Word("created", a.Created.UTC().Format(time.RFC3339))
	return d.Bytes("")
}

// Create writes a new request onto the metadata branch.
func CreateRequest(g *git.Repo, r *Request, actor string) error {
	if err := validateRequestForWrite(r); err != nil {
		return err
	}
	raw, err := renderRequest(r)
	if err != nil {
		return err
	}
	base := fmt.Sprintf("%s/%s/", ChangesDir, r.ID)
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, exists := files[base+changeName]; exists {
			return fmt.Errorf("requests: %s already exists", r.ID)
		}
		// A link is a promise that a merge closes the issue, so it has to name one.
		// Checking it against the tree this commit replaces means a typo is refused
		// while the author is still looking at it, instead of at the landing of a
		// request they waited on.
		if err := issuesExist(files, r.Closes); err != nil {
			return err
		}
		files[base+changeName] = raw
		if err := writeAttachmentPointers(files, requestAttachmentPrefix(r.ID, "", ""), "request", r.Attachments); err != nil {
			return fmt.Errorf("requests: %w", err)
		}
		return nil
	}, fmt.Sprintf("request: %s (%s)", r.Title, r.ID), actor)
	return err
}

// Get returns one request by id. It reads that request's files, not the whole
// branch: a page about one change should not pay for every other change.
func GetRequest(g *git.Repo, id string) (*Request, error) {
	commit, err := g.RevParse(Ref)
	if err != nil {
		return nil, err
	}
	req, found, err := LoadRequestAt(g, commit, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("requests: no request %s", id)
	}
	return req, nil
}

// SetRequestDetails replaces the title and description of a request. The prose is
// not what an approval names — that is the base and head — so correcting it does
// not start the review over, and it stays possible after the request is closed or
// merged, when a record with a typo is still worth fixing. The writer validates the
// whole record, so an edit cannot leave a request the reader would refuse.
func SetRequestDetails(g *git.Repo, id, title, body, actor string) (*Request, error) {
	title = strings.TrimSpace(title)
	var out *Request
	base := fmt.Sprintf("%s/%s/", ChangesDir, id)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.Title == title && r.Description == body {
			out = r
			return ErrNoChange
		}
		r.Title = title
		r.Description = body
		if err := validateRequestForWrite(r); err != nil {
			return err
		}
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[base+changeName] = raw
		out = r
		return nil
	}, fmt.Sprintf("request: update %s", id), actor)
	if errors.Is(err, ErrNoChange) {
		return out, nil
	}
	return out, err
}

// SetRequestHead repoints an open request at a commit and, optionally, at the
// branch it should follow. A non-empty headRef makes the request follow that
// branch, so the next push moves the head again; an empty one pins it to head.
// Approvals stay in the tree but stop matching when the head moves, because they
// name the commit they reviewed.
//
// Only an open request may move: a merged request's head is the record of what
// landed, and a closed one is not going to land at all. Refusing here rather than
// in each caller is what keeps the CLI and the browser on the same rule.
func SetRequestHead(g *git.Repo, id, head, headRef, actor string) (*Request, error) {
	var out *Request
	base := fmt.Sprintf("%s/%s/", ChangesDir, id)
	message := fmt.Sprintf("request: %s head -> %s", id, format.SHA(head))
	if headRef != "" {
		message = fmt.Sprintf("request: %s follows %s at %s", id, headRef, format.SHA(head))
	}
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.State != "open" {
			return fmt.Errorf("requests: %s is %s, so its head cannot move", id, r.State)
		}
		r.Head = head
		r.HeadRef = headRef
		if err := validateRequestForWrite(r); err != nil {
			return err
		}
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[base+changeName] = raw
		out = r
		return nil
	}, message, actor)
	return out, err
}

// SetRequestBase retargets an open request at another base branch. It is how a
// stacked request is repointed when the branch below it lands: the diff is now
// against the new base, and every approval named the old base, so the review starts
// over.
//
// Only an open request may move: a merged request's base is the record of what it
// landed on, and a closed one is not going to land at all.
func SetRequestBase(g *git.Repo, id, newBase, actor string) (*Request, error) {
	var out *Request
	dir := fmt.Sprintf("%s/%s/", ChangesDir, id)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.State != "open" {
			return fmt.Errorf("requests: %s is %s, so its base cannot move", id, r.State)
		}
		if r.Base == newBase {
			out = r
			return ErrNoChange
		}
		r.Base = newBase
		if err := validateRequestForWrite(r); err != nil {
			return err
		}
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[dir+changeName] = raw
		out = r
		return nil
	}, fmt.Sprintf("request: %s base -> %s", id, newBase), actor)
	if errors.Is(err, ErrNoChange) {
		return out, nil
	}
	return out, err
}

// SetRequestTarget moves an open request's base and the branch it follows in one
// metadata commit. It is the writer behind the request page's single target control:
// changing both together avoids a request that briefly points at a base it was never
// reviewed against. Approvals name the old base and commit, so either change makes
// them stale.
func SetRequestTarget(g *git.Repo, id, newBase, newHead, newHeadRef, actor string) (*Request, error) {
	var out *Request
	dir := fmt.Sprintf("%s/%s/", ChangesDir, id)
	target := newHeadRef
	if target == "" {
		target = format.SHA(newHead)
	}
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.State != "open" {
			return fmt.Errorf("requests: %s is %s, so its target cannot move", id, r.State)
		}
		if r.Base == newBase && r.Head == newHead && r.HeadRef == newHeadRef {
			out = r
			return ErrNoChange
		}
		r.Base = newBase
		r.Head = newHead
		r.HeadRef = newHeadRef
		if err := validateRequestForWrite(r); err != nil {
			return err
		}
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[dir+changeName] = raw
		out = r
		return nil
	}, fmt.Sprintf("request: %s target %s <- %s", id, newBase, target), actor)
	if errors.Is(err, ErrNoChange) {
		return out, nil
	}
	return out, err
}

// SyncBranchHead moves every open request that follows branch to head. It is the
// server-side half of following a branch: post-receive calls it after the ref has
// moved, so the request names the tip a reviewer will see. It changes only head;
// approvals of the old tip stay where their owners wrote them and stop matching,
// and checks are keyed by commit, so the new tip starts without any.
//
// This is deliberately separate from SetRequestHead: it is the server reacting to
// a push, not an account moving a request, so it does not take an actor's
// permission to edit the request. The only field it can change is head, and only
// for a request that already named this branch.
func SyncBranchHead(g *git.Repo, branch, head, actor string) (int, error) {
	if branch == "" || !shaRE.MatchString(head) {
		return 0, nil
	}
	updated := 0
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		// CommitFiles re-runs this on a lost race, so the count is per attempt.
		n, err := followBranch(files, branch, head)
		if err != nil {
			return err
		}
		updated = n
		if n == 0 {
			return ErrNoChange
		}
		return nil
	}, fmt.Sprintf("request: follow %s at %s", branch, format.SHA(head)), actor)
	if errors.Is(err, ErrNoChange) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return updated, nil
}

// followBranch moves every open request that follows branch onto head, writing
// the changed request files into an open commit. It is SyncBranchHead's body,
// shared with the merge mark: a landing moves its base branch without running
// post-receive, so it has to move the requests following that branch in the same
// commit that marks it merged.
func followBranch(files map[string][]byte, branch, head string) (int, error) {
	if branch == "" || !shaRE.MatchString(head) {
		return 0, nil
	}
	contents := make(map[string]string)
	for path, raw := range files {
		if strings.HasPrefix(path, ChangesDir+"/") {
			contents[path] = string(raw)
		}
	}
	list, err := ParseRequests(contents)
	if err != nil {
		return 0, fmt.Errorf("requests: cannot follow %s: %w", branch, err)
	}
	updated := 0
	for _, r := range list {
		if r.State != "open" || r.HeadRef != branch || r.Head == head {
			continue
		}
		r.Head = head
		raw, err := renderRequest(r)
		if err != nil {
			return 0, err
		}
		files[fmt.Sprintf("%s/%s/%s", ChangesDir, r.ID, changeName)] = raw
		updated++
	}
	return updated, nil
}

// Approve records principal's approval of the request's current head and base.
//
// expectedBase and expectedHead are the target the approver was looking at. If a
// push moved the followed branch, or the request was retargeted at another base,
// the approval is refused rather than silently transferred to a target nobody
// reviewed, and the caller reads the request again.
func ApproveRequest(g *git.Repo, id, principal, expectedBase, expectedHead string, now time.Time, actor string) (*Request, error) {
	if !assigneeRE.MatchString(principal) {
		return nil, fmt.Errorf("requests: %q is not an account name", principal)
	}
	var out *Request
	base := fmt.Sprintf("%s/%s/", ChangesDir, id)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.State != "open" {
			return fmt.Errorf("requests: %s is %s, so it cannot be approved", id, r.State)
		}
		if r.Author == principal {
			return fmt.Errorf("requests: the author cannot approve their own request")
		}
		if r.Head == "" {
			return fmt.Errorf("requests: %s has no head commit to approve", id)
		}
		if expectedBase != "" && r.Base != expectedBase {
			return fmt.Errorf(
				"requests: %s moved base from %s to %s before the approval was written; review the new base and approve again",
				id, expectedBase, r.Base)
		}
		if expectedHead != "" && r.Head != expectedHead {
			return fmt.Errorf(
				"requests: %s moved from %s to %s before the approval was written; review the new head and approve again",
				id, format.SHA(expectedHead), format.SHA(r.Head))
		}
		raw, err := renderApproval(Approval{
			Principal: principal,
			Base:      r.Base,
			Head:      r.Head,
			Created:   now.UTC(),
		})
		if err != nil {
			return err
		}
		files[fmt.Sprintf("%s%s/%s.md", base, approvalDir, principal)] = raw
		out = r
		return nil
	}, fmt.Sprintf("approve: %s by %s", id, principal), actor)
	return out, err
}

// UnapproveRequest withdraws principal's approval from an open request. It is the
// undo half of ApproveRequest: the approval file is keyed by the account name, so
// removing it drops only that account's statement, not anyone else's review.
// Withdrawing an approval that is not there is a no-op, which makes a double click
// or a retried request harmless.
func UnapproveRequest(g *git.Repo, id, principal, expectedBase, expectedHead, actor string) (*Request, error) {
	if !assigneeRE.MatchString(principal) {
		return nil, fmt.Errorf("requests: %q is not an account name", principal)
	}
	var out *Request
	path := fmt.Sprintf("%s/%s/%s/%s.md", ChangesDir, id, approvalDir, principal)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.State != "open" {
			return fmt.Errorf("requests: %s is %s, so its approval cannot be withdrawn", id, r.State)
		}
		if expectedBase != "" && r.Base != expectedBase {
			return fmt.Errorf(
				"requests: %s moved base from %s to %s before the approval was withdrawn; review the new base and unapprove again",
				id, expectedBase, r.Base)
		}
		if expectedHead != "" && r.Head != expectedHead {
			return fmt.Errorf(
				"requests: %s moved from %s to %s before the approval was withdrawn; review the new head and unapprove again",
				id, format.SHA(expectedHead), format.SHA(r.Head))
		}
		if _, ok := files[path]; !ok {
			out = r
			return ErrNoChange
		}
		delete(files, path)
		// Keep the returned record in step with the file we just removed.
		kept := r.Approvals[:0]
		for _, a := range r.Approvals {
			if a.Principal != principal {
				kept = append(kept, a)
			}
		}
		r.Approvals = kept
		out = r
		return nil
	}, fmt.Sprintf("unapprove: %s by %s", id, principal), actor)
	if errors.Is(err, ErrNoChange) {
		return out, nil
	}
	return out, err
}

// SetState moves a request between open and closed.
func SetRequestState(g *git.Repo, id, state, actor string) (*Request, error) {
	// "merged" is not a state a caller may set: it is the outcome of a landing, and
	// it has to travel with the commit that landed. Use MarkMerged, which writes the
	// state and the commit together, so a request cannot claim a merge no commit
	// backs.
	switch state {
	case "open", "closed":
	default:
		return nil, fmt.Errorf("requests: state must be open or closed")
	}
	var out *Request
	base := fmt.Sprintf("%s/%s/", ChangesDir, id)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		r.State = state
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[base+changeName] = raw
		out = r
		return nil
	}, fmt.Sprintf("request: %s %s", id, state), actor)
	return out, err
}

// MarkMerged records a landing: the state becomes merged and the request names the
// commit that landed, the base tip it landed on, who landed it, and when. The mark is
// written in the same commit as the state, so the file cannot say "merged" and mean
// nothing.
//
// landedBase is what the base branch pointed at before the landing. It is what the
// Files tab diffs a merged request against, because the head is in the base
// afterwards and a diff against the base as it is now says nothing. A caller that
// does not know it — a retry that finds the head already landed has no base tip of
// its own to name — passes "", which leaves whatever the record already says.
//
// reviewedHead is the commit the approvals named. It is written to head as the
// record is marked merged, because a followed branch may have moved after the
// landing was prepared and the merged request must describe what actually landed.
//
// A request that is already merged with the same commit is left alone and returned
// unchanged, which makes a retry after a half-finished landing harmless.
func MarkMerged(g *git.Repo, id, landedBase, landedHead, reviewedHead, actor string, at time.Time) (*Request, []string, error) {
	if !shaRE.MatchString(landedHead) {
		return nil, nil, fmt.Errorf("requests: merged head must be a full commit id, got %q", landedHead)
	}
	if landedBase != "" && !shaRE.MatchString(landedBase) {
		return nil, nil, fmt.Errorf("requests: merged base must be a full commit id, got %q", landedBase)
	}
	if reviewedHead != "" && !shaRE.MatchString(reviewedHead) {
		return nil, nil, fmt.Errorf("requests: reviewed head must be a full commit id, got %q", reviewedHead)
	}
	var (
		out    *Request
		closed []string
	)
	base := fmt.Sprintf("%s/%s/", ChangesDir, id)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if landedBase == "" {
			landedBase = r.MergedBase // a retry that cannot name the base keeps the one it has
		}
		if r.State == "merged" && r.MergedHead == landedHead && r.MergedBase == landedBase {
			out = r
			return ErrNoChange
		}
		r.State = "merged"
		// Freeze the commit the review named. The branch may have moved after the
		// landing was prepared; the merged record has to describe what landed, not
		// where the branch went next.
		if reviewedHead != "" {
			r.Head = reviewedHead
		}
		r.MergedBase = landedBase
		r.MergedHead = landedHead
		r.MergedBy = actor
		r.MergedAt = at.UTC()
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[base+changeName] = raw
		// The issues this request promised to close are closed in the same commit as
		// the mark, so the merge and the closure cannot be separated by a crash. An
		// issue that is already closed, or that is no longer there, is left alone: the
		// promise is about what the merge did, not about overriding a later decision.
		ids, err := closeIssues(files, r.Closes)
		if err != nil {
			return err
		}
		closed = ids
		// The landing moved r.Base, so the requests that follow that branch move
		// with it. This is the rule post-receive applies to a push, applied to the
		// merge that was not a push: without it a stacked request keeps reviewing
		// the pre-merge tip. Same commit as the mark, so the two cannot disagree.
		if _, err := followBranch(files, r.Base, landedHead); err != nil {
			return err
		}
		out = r
		return nil
	}, fmt.Sprintf("request: %s merged %s", id, landedHead), actor)
	if errors.Is(err, ErrNoChange) {
		return out, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return out, closed, nil
}

// closeIssues rewrites the named issues as closed inside an open metadata commit,
// and returns the ones it actually changed. Unknown and already-closed issues are
// skipped: a request may outlive the issue it was filed against, and a merge must not
// reopen-and-close something somebody closed on purpose.
func closeIssues(files map[string][]byte, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	contents := make(map[string]string, len(files))
	for path, raw := range files {
		if strings.HasPrefix(path, IssuesDir+"/") {
			contents[path] = string(raw)
		}
	}
	issues, err := ParseIssues(contents)
	if err != nil {
		return nil, fmt.Errorf("requests: cannot read the issues this request closes: %w", err)
	}
	byID := make(map[string]*Issue, len(issues))
	for _, iss := range issues {
		byID[iss.ID] = iss
	}
	var closed []string
	for _, id := range ids {
		iss, ok := byID[id]
		if !ok || iss.State == "closed" {
			continue
		}
		iss.State = "closed"
		raw, err := renderIssue(iss)
		if err != nil {
			return nil, err
		}
		files[fmt.Sprintf("%s/%s/%s", IssuesDir, id, issueName)] = raw
		closed = append(closed, id)
	}
	return closed, nil
}

// NewComment builds a comment on a request with a fresh id.
func NewRequestComment(body, author string, now time.Time) (*Comment, error) {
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

func validateComment(c *Comment) error {
	if strings.TrimSpace(c.Body) == "" {
		return fmt.Errorf("requests: a comment needs a body")
	}
	if problems := bodyProblems("comment", c.Body); len(problems) > 0 {
		return fmt.Errorf("requests: %s", problems[0])
	}
	if strings.TrimSpace(c.Author) == "" {
		return fmt.Errorf("requests: a comment needs an author")
	}
	switch c.Kind {
	case "", CommentKindComment, CommentKindFinding:
	default:
		return fmt.Errorf("requests: comment kind must be %q or %q", CommentKindComment, CommentKindFinding)
	}
	switch c.Severity {
	case "", "blocking", "non-blocking":
	default:
		return fmt.Errorf("requests: finding severity must be %q or %q", "blocking", "non-blocking")
	}
	if c.Severity != "" && !c.IsFinding() {
		return fmt.Errorf("requests: severity only belongs on a finding")
	}
	if c.Head != "" && !shaRE.MatchString(c.Head) {
		return fmt.Errorf("requests: comment head must be a full commit id")
	}
	if err := validateAttachments("comment", c.Attachments); err != nil {
		return fmt.Errorf("requests: %w", err)
	}
	return nil
}

// AddComment appends a comment to a request. It is the same file shape a comment
// on an issue has, written by the same code, so review discussion needs no format
// of its own.
func AddRequestComment(g *git.Repo, requestID string, c *Comment, actor string) error {
	if strings.TrimSpace(c.Author) == "" {
		c.Author = actor
	}
	if c.Created.IsZero() {
		c.Created = time.Now().UTC()
	}
	if err := validateComment(c); err != nil {
		return err
	}
	raw, err := RenderComment(c)
	if err != nil {
		return err
	}
	path := RequestCommentPath(requestID, c.ID)
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, requestID)
		if err != nil {
			return err
		}
		if prob := checkCommentReply(r.Comments, c); prob != "" {
			return fmt.Errorf("requests: %s", prob)
		}
		if _, exists := files[path]; exists {
			return fmt.Errorf("requests: comment %s already exists", c.ID)
		}
		files[path] = raw
		if err := writeAttachmentPointers(files, requestAttachmentPrefix(requestID, "", c.ID), "comment", c.Attachments); err != nil {
			return fmt.Errorf("requests: %w", err)
		}
		return nil
	}, fmt.Sprintf("request: comment on %s", requestID), c.Author)
	return err
}

// EditComment rewrites a comment's body in place. The path stays, so the comment
// keeps its id and one `git log -p -- <path>` answers what it used to say; there
// is no `edited` field, for the reason nothing else in this format has one.
func EditRequestComment(g *git.Repo, requestID, commentID, body, actor string) (*Comment, error) {
	body = strings.TrimRight(body, "\n")
	var out *Comment
	_, err := git.CommitFilesBy(g, Ref, func(files map[string][]byte) (string, error) {
		r, err := loadFrom(files, requestID)
		if err != nil {
			return "", err
		}
		if c, ok := commentOf(r.Comments, commentID); ok {
			if c.Deleted {
				return "", fmt.Errorf("requests: cannot edit a deleted comment")
			}
			c.Body = body
			if err := validateComment(c); err != nil {
				return "", err
			}
			raw, err := RenderComment(c)
			if err != nil {
				return "", err
			}
			files[RequestCommentPath(requestID, commentID)] = raw
			out = c
			return actorOr(actor, c.Author), nil
		}
		if c, rv, ok := reviewCommentOf(r, commentID); ok {
			if c.Deleted {
				return "", fmt.Errorf("requests: cannot edit a deleted comment")
			}
			c.Body = body
			if err := validateComment(c); err != nil {
				return "", err
			}
			raw, err := RenderReviewComment(c)
			if err != nil {
				return "", err
			}
			files[ReviewCommentPath(requestID, rv.ID, commentID)] = raw
			out = c
			return actorOr(actor, c.Author), nil
		}
		return "", fmt.Errorf("requests: no comment %s on %s", commentID, requestID)
	}, fmt.Sprintf("request: edit comment %s on %s", commentID, requestID))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteComment replaces a comment with a tombstone. The text stays in history:
// deleting is not redaction, which is an admin force-push. Replies keep the
// parent they answer.
func DeleteRequestComment(g *git.Repo, requestID, commentID, actor string) (*Comment, error) {
	var out *Comment
	_, err := git.CommitFilesBy(g, Ref, func(files map[string][]byte) (string, error) {
		r, err := loadFrom(files, requestID)
		if err != nil {
			return "", err
		}
		if c, ok := commentOf(r.Comments, commentID); ok {
			if c.Deleted {
				return "", fmt.Errorf("requests: comment %s is already deleted", commentID)
			}
			c.Deleted = true
			c.Body = ""
			raw, err := RenderComment(c)
			if err != nil {
				return "", err
			}
			files[RequestCommentPath(requestID, commentID)] = raw
			deleteAttachmentPointers(files, requestAttachmentPrefix(requestID, "", commentID))
			out = c
			return actorOr(actor, c.Author), nil
		}
		if c, rv, ok := reviewCommentOf(r, commentID); ok {
			if c.Deleted {
				return "", fmt.Errorf("requests: comment %s is already deleted", commentID)
			}
			c.Deleted = true
			c.Body = ""
			c.Anchor = nil
			c.Attachments = nil
			raw, err := RenderReviewComment(c)
			if err != nil {
				return "", err
			}
			files[ReviewCommentPath(requestID, rv.ID, commentID)] = raw
			delete(files, RequestThreadPath(requestID, commentID))
			deleteAttachmentPointers(files, reviewCommentAttachmentPrefix(requestID, rv.ID, commentID))
			out = c
			return actorOr(actor, c.Author), nil
		}
		return "", fmt.Errorf("requests: no comment %s on %s", commentID, requestID)
	}, fmt.Sprintf("request: delete comment %s on %s", commentID, requestID))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// loadFrom reads a request out of the tree map a commit is being built from, so
// mutations always see the tip they are about to modify.
func loadFrom(files map[string][]byte, id string) (*Request, error) {
	contents := make(map[string]string, len(files))
	for k, v := range files {
		contents[k] = string(v)
	}
	list, err := ParseRequests(contents)
	if err != nil {
		var ve *ValidationError
		if errors.As(err, &ve) {
			return nil, fmt.Errorf("requests: the metadata tree is invalid: %s", ve.Problems[0])
		}
		return nil, err
	}
	for _, r := range list {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, fmt.Errorf("requests: no request %s", id)
}

// SetRequestCloses replaces the issues a request promises to close. An open request is
// the only thing that can land, so it is the only thing whose links are worth
// changing: a merged request's list is a record of what the merge did, and a closed
// one is not going to run.
//
// The ids are checked against the issues tree here as well as at creation, because a
// request may be linked long after it was opened, and a typo at that point would
// otherwise surface as an issue that quietly never closes.
func SetRequestCloses(g *git.Repo, id string, closes []string, actor string) (*Request, error) {
	closes, problems := parseCloses(closes, "request")
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	var out *Request
	base := fmt.Sprintf("%s/%s/", ChangesDir, id)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.State != "open" {
			return fmt.Errorf("requests: %s is %s, so its links cannot change", id, r.State)
		}
		if equalStrings(r.Closes, closes) {
			out = r
			return ErrNoChange
		}
		// The ids are checked against the issues tree this commit replaces, because a
		// request may be linked long after it was opened, and a typo at that point
		// would otherwise surface as an issue that quietly never closes.
		if err := issuesExist(files, closes); err != nil {
			return err
		}
		r.Closes = closes
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[base+changeName] = raw
		out = r
		return nil
	}, fmt.Sprintf("request: %s closes %d issue(s)", id, len(closes)), actor)
	if errors.Is(err, ErrNoChange) {
		return out, nil
	}
	return out, err
}

// issuesExist reports whether every issue a request promises to close is on the
// branch the request is being written to. It reads the map the commit is built from,
// so the promise is checked against the issues the writer is about to keep.
func issuesExist(files map[string][]byte, closes []string) error {
	if len(closes) == 0 {
		return nil
	}
	known := make(map[string]bool, len(files))
	for path := range files {
		if id, ok := IssueIDFromPath(path); ok && !IsIssueCommentPath(path) {
			known[id] = true
		}
	}
	for _, id := range closes {
		if !known[id] {
			return fmt.Errorf("requests: closes %s, and there is no such issue", id)
		}
	}
	return nil
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

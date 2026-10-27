package metadata

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rodent-software/vole/core/git"
	voleid "github.com/rodent-software/vole/core/id"
	"github.com/rodent-software/vole/internal/format"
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
	if !assigneeRE.MatchString(r.Author) {
		return fmt.Errorf("requests: author %q is not an account name", r.Author)
	}
	if !branchNameRE.MatchString(r.Base) {
		return fmt.Errorf("requests: base %q is not a branch name", r.Base)
	}
	if r.Head != "" && !shaRE.MatchString(r.Head) {
		return fmt.Errorf("requests: head %q is not a full commit id", r.Head)
	}
	if r.HeadRef != "" {
		if !validHeadRef(r.HeadRef) {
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
	// A link is a promise that a merge closes the issue, so it has to name one. Doing
	// this here rather than at the merge means a typo is refused while the author is
	// still looking at it, instead of at the landing of a request they waited on.
	if len(r.Closes) > 0 {
		issues, err := LoadIssues(g, Ref)
		if err != nil {
			return err
		}
		known := make(map[string]bool, len(issues))
		for _, iss := range issues {
			known[iss.ID] = true
		}
		for _, id := range r.Closes {
			if !known[id] {
				return fmt.Errorf("requests: closes %s, and there is no such issue", id)
			}
		}
	}
	raw, err := renderRequest(r)
	if err != nil {
		return err
	}
	base := fmt.Sprintf("%s/%s/", RequestsDir, r.ID)
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, exists := files[base+requestName]; exists {
			return fmt.Errorf("requests: %s already exists", r.ID)
		}
		files[base+requestName] = raw
		return nil
	}, fmt.Sprintf("request: %s (%s)", r.Title, r.ID), actor)
	return err
}

// Get returns one request by id.
func GetRequest(g *git.Repo, id string) (*Request, error) {
	list, err := LoadRequests(g, Ref)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, fmt.Errorf("requests: no request %s", id)
}

// SetHead repoints a request at a new commit. The approvals stay in the tree but
// stop matching, because they name the commit they reviewed.
//
// Only an open request may move: a merged request's head is the record of what
// landed, and a closed one is not going to land at all. Refusing here rather than
// in each caller is what keeps the CLI and the browser on the same rule.
func SetRequestHead(g *git.Repo, id, head, actor string) (*Request, error) {
	var out *Request
	base := fmt.Sprintf("%s/%s/", RequestsDir, id)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.State != "open" {
			return fmt.Errorf("requests: %s is %s, so its head cannot move", id, r.State)
		}
		r.Head = head
		if err := validateRequestForWrite(r); err != nil {
			return err
		}
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[base+requestName] = raw
		out = r
		return nil
	}, fmt.Sprintf("request: %s head -> %s", id, format.SHA(head)), actor)
	return out, err
}

// Approve records principal's approval of the request's current head and base.
func ApproveRequest(g *git.Repo, id, principal string, now time.Time, actor string) (*Request, error) {
	if !assigneeRE.MatchString(principal) {
		return nil, fmt.Errorf("requests: %q is not an account name", principal)
	}
	var out *Request
	base := fmt.Sprintf("%s/%s/", RequestsDir, id)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.Author == principal {
			return fmt.Errorf("requests: the author cannot approve their own request")
		}
		if r.Head == "" {
			return fmt.Errorf("requests: %s has no head commit to approve", id)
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
	base := fmt.Sprintf("%s/%s/", RequestsDir, id)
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
		files[base+requestName] = raw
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
// A request that is already merged with the same commit is left alone and returned
// unchanged, which makes a retry after a half-finished landing harmless.
func MarkMerged(g *git.Repo, id, landedBase, landedHead, actor string, at time.Time) (*Request, []string, error) {
	if !shaRE.MatchString(landedHead) {
		return nil, nil, fmt.Errorf("requests: merged head must be a full commit id, got %q", landedHead)
	}
	if landedBase != "" && !shaRE.MatchString(landedBase) {
		return nil, nil, fmt.Errorf("requests: merged base must be a full commit id, got %q", landedBase)
	}
	var (
		out    *Request
		closed []string
	)
	base := fmt.Sprintf("%s/%s/", RequestsDir, id)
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
		r.MergedBase = landedBase
		r.MergedHead = landedHead
		r.MergedBy = actor
		r.MergedAt = at.UTC()
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[base+requestName] = raw
		// The issues this request promised to close are closed in the same commit as
		// the mark, so the merge and the closure cannot be separated by a crash. An
		// issue that is already closed, or that is no longer there, is left alone: the
		// promise is about what the merge did, not about overriding a later decision.
		ids, err := closeIssues(files, r.Closes)
		if err != nil {
			return err
		}
		closed = ids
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
	if strings.TrimSpace(c.Author) == "" {
		return fmt.Errorf("requests: a comment needs an author")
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
		return nil
	}, fmt.Sprintf("request: comment on %s", requestID), c.Author)
	return err
}

// EditComment rewrites a comment's body in place. The path stays, so the comment
// keeps its id and one `git log -p -- <path>` answers what it used to say; there
// is no `edited` field, for the reason nothing else in this format has one.
func EditRequestComment(g *git.Repo, requestID, commentID, body, actor string) (*Comment, error) {
	c, path, err := findRequestComment(g, requestID, commentID)
	if err != nil {
		return nil, err
	}
	if c.Deleted {
		return nil, fmt.Errorf("requests: cannot edit a deleted comment")
	}
	c.Body = strings.TrimRight(body, "\n")
	if err := validateComment(c); err != nil {
		return nil, err
	}
	raw, err := RenderComment(c)
	if err != nil {
		return nil, err
	}
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, ok := files[path]; !ok {
			return fmt.Errorf("requests: no comment %s", commentID)
		}
		files[path] = raw
		return nil
	}, fmt.Sprintf("request: edit comment %s on %s", commentID, requestID), actorOr(actor, c.Author))
	if err != nil {
		return nil, err
	}
	return c, nil
}

// DeleteComment replaces a comment with a tombstone. The text stays in history:
// deleting is not redaction, which is an admin force-push. Replies keep the
// parent they answer.
func DeleteRequestComment(g *git.Repo, requestID, commentID, actor string) (*Comment, error) {
	c, path, err := findRequestComment(g, requestID, commentID)
	if err != nil {
		return nil, err
	}
	if c.Deleted {
		return nil, fmt.Errorf("requests: comment %s is already deleted", commentID)
	}
	c.Deleted = true
	c.Body = ""
	c.Anchor = nil
	raw, err := RenderComment(c)
	if err != nil {
		return nil, err
	}
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, ok := files[path]; !ok {
			return fmt.Errorf("requests: no comment %s", commentID)
		}
		files[path] = raw
		return nil
	}, fmt.Sprintf("request: delete comment %s on %s", commentID, requestID), actorOr(actor, c.Author))
	if err != nil {
		return nil, err
	}
	return c, nil
}

// findComment locates one comment and the path it lives at.
func findRequestComment(g *git.Repo, requestID, commentID string) (*Comment, string, error) {
	r, err := GetRequest(g, requestID)
	if err != nil {
		return nil, "", err
	}
	for i := range r.Comments {
		if r.Comments[i].ID == commentID {
			c := r.Comments[i]
			return &c, RequestCommentPath(requestID, commentID), nil
		}
	}
	return nil, "", fmt.Errorf("requests: no comment %s on %s", commentID, requestID)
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
		if ve, ok := err.(*ValidationError); ok {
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
	if len(closes) > 0 {
		issues, err := LoadIssues(g, Ref)
		if err != nil {
			return nil, err
		}
		known := make(map[string]bool, len(issues))
		for _, iss := range issues {
			known[iss.ID] = true
		}
		for _, want := range closes {
			if !known[want] {
				return nil, fmt.Errorf("requests: closes %s, and there is no such issue", want)
			}
		}
	}
	var out *Request
	base := fmt.Sprintf("%s/%s/", RequestsDir, id)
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
		r.Closes = closes
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[base+requestName] = raw
		out = r
		return nil
	}, fmt.Sprintf("request: %s closes %d issue(s)", id, len(closes)), actor)
	if errors.Is(err, ErrNoChange) {
		return out, nil
	}
	return out, err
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

package metadata

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
)

// ErrNoChange is returned by Update when a mutator decides the entity already
// says what it would write. The branch does not move: an edit that changes
// nothing is not a commit.
var ErrNoChange = errors.New("no change")

// New fills in the fields a caller should not have to get right.
func NewIssue(title, body, author string, labels, assignees []string, now time.Time) (*Issue, error) {
	id, err := voleid.New(now)
	if err != nil {
		return nil, err
	}
	return &Issue{
		ID:          id,
		Title:       strings.TrimSpace(title),
		State:       "open",
		Author:      strings.TrimSpace(author),
		Created:     now.UTC(),
		Labels:      labels,
		Assignees:   assignees,
		Description: body,
	}, nil
}

// Comment builds a comment with a fresh id.
func NewIssueComment(body, author string, now time.Time) (*Comment, error) {
	id, err := voleid.New(now)
	if err != nil {
		return nil, err
	}
	if problems := bodyProblems("comment", body); len(problems) > 0 {
		return nil, fmt.Errorf("issues: %s", problems[0])
	}
	return &Comment{ID: id, Author: strings.TrimSpace(author), Created: now.UTC(), Body: body}, nil
}

// Create writes a new issue onto the issues ref, creating the branch if needed.
func CreateIssue(g *git.Repo, iss *Issue, author string) error {
	if err := validateIssueForWrite(iss); err != nil {
		return err
	}
	raw, err := renderIssue(iss)
	if err != nil {
		return err
	}
	base := fmt.Sprintf("%s/%s/", IssuesDir, iss.ID)
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, exists := files[base+issueName]; exists {
			return fmt.Errorf("issues: %s already exists", iss.ID)
		}
		files[base+issueName] = raw
		if err := writeAttachmentPointers(files, issueAttachmentPrefix(iss.ID, ""), "issue", iss.Attachments); err != nil {
			return err
		}
		return nil
	}, fmt.Sprintf("issue: %s (%s)", iss.Title, iss.ID), actorOr(author, iss.Author))
	return err
}

// Update applies mutate to an existing issue and commits the result.
func UpdateIssue(g *git.Repo, id string, mutate func(*Issue) error, actor string) (*Issue, error) {
	return updateIssue(g, id, mutate, actor, "issue: update "+id)
}

// SetIssueState closes or reopens an issue with a log subject that names the
// state, so the activity feed can derive state changes from the metadata branch
// without diffing every historical issue file.
func SetIssueState(g *git.Repo, id, state, actor string) (*Issue, error) {
	if state != "open" && state != "closed" {
		return nil, fmt.Errorf("issues: state must be open or closed")
	}
	return updateIssue(g, id, func(iss *Issue) error {
		if iss.State == state {
			return ErrNoChange
		}
		iss.State = state
		return nil
	}, actor, fmt.Sprintf("issue: %s %s", id, state))
}

func updateIssue(g *git.Repo, id string, mutate func(*Issue) error, actor, message string) (*Issue, error) {
	var out *Issue
	base := fmt.Sprintf("%s/%s/", IssuesDir, id)
	_, err := git.CommitFilesBy(g, Ref, func(files map[string][]byte) (string, error) {
		iss, err := loadIssueFrom(files, id)
		if err != nil {
			return "", err
		}
		if err := mutate(iss); err != nil {
			return "", err
		}
		if err := validateIssueForWrite(iss); err != nil {
			return "", err
		}
		raw, err := renderIssue(iss)
		if err != nil {
			return "", err
		}
		files[base+issueName] = raw
		if err := writeAttachmentPointers(files, issueAttachmentPrefix(id, ""), "issue", iss.Attachments); err != nil {
			return "", err
		}
		out = iss
		return actorOr(actor, iss.Author), nil
	}, message)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// AddComment appends a comment file to an existing issue.
func AddIssueComment(g *git.Repo, id string, c *Comment, actor string) error {
	path := IssueCommentPath(id, c.ID)
	_, err := git.CommitFilesBy(g, Ref, func(files map[string][]byte) (string, error) {
		iss, err := loadIssueFrom(files, id)
		if err != nil {
			return "", err
		}
		if prob := checkCommentReply(iss.Comments, c); prob != "" {
			return "", fmt.Errorf("issues: %s", prob)
		}
		if strings.TrimSpace(c.Author) == "" {
			c.Author = actor
		}
		if strings.TrimSpace(c.Author) == "" {
			return "", fmt.Errorf("issues: comment needs an author")
		}
		if c.Created.IsZero() {
			c.Created = time.Now().UTC()
		}
		raw, err := RenderComment(c)
		if err != nil {
			return "", err
		}
		if _, exists := files[path]; exists {
			return "", fmt.Errorf("issues: comment %s already exists", c.ID)
		}
		if err := validateAttachments("comment", c.Attachments); err != nil {
			return "", fmt.Errorf("issues: %w", err)
		}
		files[path] = raw
		if err := writeAttachmentPointers(files, issueAttachmentPrefix(id, c.ID), "comment", c.Attachments); err != nil {
			return "", fmt.Errorf("issues: %w", err)
		}
		return c.Author, nil
	}, fmt.Sprintf("issue: comment on %s", id))
	return err
}

// EditComment rewrites a comment's body in place. The path stays the same, so the
// comment keeps its id, its place in the thread, and one file to log: `git log -p
// -- issues/<id>/comments/<cid>.md` is what it used to say. There is no `edited`
// field for the same reason issues have no `updated` field — the commit that
// changed the file carries the time.
//
// Ownership is not checked here: the person with the key can only be themselves.
// Only the named author (or an admin, audited) may change someone else's comment,
// and that rule belongs at the push boundary where the account is known.
func EditIssueComment(g *git.Repo, issueID, commentID, body, actor string) (*Comment, error) {
	body = strings.TrimRight(body, "\n")
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("issues: a comment needs a body")
	}
	if problems := bodyProblems("comment", body); len(problems) > 0 {
		return nil, fmt.Errorf("issues: %s", problems[0])
	}
	path := IssueCommentPath(issueID, commentID)
	var out *Comment
	_, err := git.CommitFilesBy(g, Ref, func(files map[string][]byte) (string, error) {
		c, err := loadIssueComment(files, issueID, commentID)
		if err != nil {
			return "", err
		}
		if c.Deleted {
			return "", fmt.Errorf("issues: cannot edit a deleted comment")
		}
		c.Body = body
		raw, err := RenderComment(c)
		if err != nil {
			return "", err
		}
		files[path] = raw
		out = c
		return actorOr(actor, c.Author), nil
	}, fmt.Sprintf("issue: edit comment %s on %s", commentID, issueID))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteComment replaces a comment with a tombstone. The text stays in history —
// deleting is not redaction, which is still an admin force-push — and the marker
// remains so replies keep the parent they answer.
func DeleteIssueComment(g *git.Repo, issueID, commentID, actor string) (*Comment, error) {
	path := IssueCommentPath(issueID, commentID)
	var out *Comment
	_, err := git.CommitFilesBy(g, Ref, func(files map[string][]byte) (string, error) {
		c, err := loadIssueComment(files, issueID, commentID)
		if err != nil {
			return "", err
		}
		if c.Deleted {
			return "", fmt.Errorf("issues: comment %s is already deleted", commentID)
		}
		c.Deleted = true
		c.Body = ""
		c.Anchor = nil
		c.Attachments = nil
		raw, err := RenderComment(c)
		if err != nil {
			return "", err
		}
		files[path] = raw
		deleteAttachmentPointers(files, issueAttachmentPrefix(issueID, commentID))
		out = c
		return actorOr(actor, c.Author), nil
	}, fmt.Sprintf("issue: delete comment %s on %s", commentID, issueID))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// loadIssueFrom reads one issue and its comments out of the tree a commit is being
// built from. A write decides against the tip it is about to replace, so a change
// that landed since the page was drawn is visible instead of being overwritten, and
// the branch is read once rather than once for the decision and once for the commit.
func loadIssueFrom(files map[string][]byte, id string) (*Issue, error) {
	prefix := IssuesDir + "/" + id + "/"
	contents := make(map[string]string)
	for path, raw := range files {
		if strings.HasPrefix(path, prefix) {
			contents[path] = string(raw)
		}
	}
	list, err := ParseIssues(contents)
	if err != nil {
		var ve *ValidationError
		if errors.As(err, &ve) {
			return nil, fmt.Errorf("issues: the metadata tree is invalid: %s", ve.Problems[0])
		}
		return nil, err
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("issues: no issue %s", id)
	}
	return list[0], nil
}

// loadIssueComment is loadIssueFrom for a write that names one comment.
func loadIssueComment(files map[string][]byte, issueID, commentID string) (*Comment, error) {
	iss, err := loadIssueFrom(files, issueID)
	if err != nil {
		return nil, err
	}
	c, ok := commentOf(iss.Comments, commentID)
	if !ok {
		return nil, fmt.Errorf("issues: no comment %s on %s", commentID, issueID)
	}
	return c, nil
}

// commentOf finds one comment by id and returns a copy, so the write can change it
// without touching the tree it was parsed from. Issues and change requests keep
// their discussion in the same shape, so both find it the same way.
func commentOf(list []Comment, id string) (*Comment, bool) {
	for i := range list {
		if list[i].ID == id {
			c := list[i]
			return &c, true
		}
	}
	return nil, false
}

// RenderComment writes a comment as frontmatter plus body. Exported because a
// comment on a request is the same file shape, read and written by the same code.
func RenderComment(c *Comment) ([]byte, error) {
	d := NewDoc()
	d.Word("author", c.Author)
	d.Word("created", c.Created.UTC().Format(time.RFC3339))
	d.Word("reply_to", c.ReplyTo)
	if c.Deleted {
		d.Word("deleted", "true")
	}
	d.Word("kind", c.Kind)
	d.Word("severity", c.Severity)
	d.Word("head", c.Head)
	if c.Anchor != nil {
		// The anchor goes after the header fields so a reader that only wants the
		// thread still sees author and time first, and one added anchor is one
		// added block rather than a rewritten line.
		d.Word("path", c.Anchor.Path)
		d.Word("side", c.Anchor.Side)
		d.Word("line", strconv.Itoa(c.Anchor.Line))
		d.Word("blob", c.Anchor.Blob)
	}
	return d.Bytes(strings.TrimRight(c.Body, "\n"))
}

// renderIssue writes an issue as one file: the frontmatter head, then the
// description as the body. One path per issue means one file to diff, blame or
// log, and no way for the two halves to disagree.
func renderIssue(iss *Issue) ([]byte, error) {
	d := NewDoc()
	d.Text("title", iss.Title)
	d.Word("state", iss.State)
	d.Word("author", iss.Author)
	d.Word("created", iss.Created.UTC().Format(time.RFC3339))
	labels := append([]string(nil), iss.Labels...)
	sort.Strings(labels)
	d.List("labels", labels)
	assignees := append([]string(nil), iss.Assignees...)
	sort.Strings(assignees)
	d.List("assignees", assignees)
	return d.Bytes(strings.TrimRight(iss.Description, "\n"))
}

// validateIssueForWrite runs the same checks the push boundary applies, so the CLI
// fails locally instead of after a round trip.
func validateIssueForWrite(iss *Issue) error {
	var problems []string
	if strings.TrimSpace(iss.Title) == "" {
		problems = append(problems, "title is required")
	}
	if len(iss.Title) > maxIssueTitleLen {
		problems = append(problems, fmt.Sprintf("title is %d bytes, limit %d", len(iss.Title), maxIssueTitleLen))
	}
	problems = append(problems, bodyProblems("body", iss.Description)...)
	if iss.State != "open" && iss.State != "closed" {
		problems = append(problems, fmt.Sprintf("state must be open or closed, got %q", iss.State))
	}
	if strings.TrimSpace(iss.Author) == "" {
		problems = append(problems, "author is required")
	}
	for _, l := range iss.Labels {
		if !labelRE.MatchString(l) {
			problems = append(problems, fmt.Sprintf("invalid label %q", l))
		}
	}
	for _, a := range iss.Assignees {
		if !assigneeRE.MatchString(a) {
			problems = append(problems, fmt.Sprintf("invalid assignee %q (an account name: lowercase letters, digits, dash, underscore)", a))
		}
	}
	if err := validateAttachments("issue", iss.Attachments); err != nil {
		problems = append(problems, err.Error())
	}
	if len(problems) > 0 {
		return &ValidationError{Problems: problems}
	}
	return nil
}

func actorOr(primary, fallback string) string {
	if strings.TrimSpace(primary) != "" {
		return strings.TrimSpace(primary)
	}
	return strings.TrimSpace(fallback)
}

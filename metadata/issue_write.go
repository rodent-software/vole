package metadata

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/core/git"
	voleid "github.com/rodent-software/vole/core/id"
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
	list, err := LoadIssues(g, Ref)
	if err != nil {
		return nil, err
	}
	var target *Issue
	for _, iss := range list {
		if iss.ID == id {
			target = iss
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("issues: no issue %s", id)
	}
	if err := mutate(target); err != nil {
		if errors.Is(err, ErrNoChange) {
			return nil, ErrNoChange
		}
		return nil, err
	}
	if err := validateIssueForWrite(target); err != nil {
		return nil, err
	}
	raw, err := renderIssue(target)
	if err != nil {
		return nil, err
	}
	base := fmt.Sprintf("%s/%s/", IssuesDir, target.ID)
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		files[base+issueName] = raw
		return nil
	}, message, actorOr(actor, target.Author))
	if err != nil {
		return nil, err
	}
	return target, nil
}

// AddComment appends a comment file to an existing issue.
func AddIssueComment(g *git.Repo, id string, c *Comment, actor string) error {
	list, err := LoadIssues(g, Ref)
	if err != nil {
		return err
	}
	var target *Issue
	for _, iss := range list {
		if iss.ID == id {
			target = iss
			break
		}
	}
	if target == nil {
		return fmt.Errorf("issues: no issue %s", id)
	}
	if prob := checkCommentReply(target.Comments, c); prob != "" {
		return fmt.Errorf("issues: %s", prob)
	}
	if strings.TrimSpace(c.Author) == "" {
		c.Author = actor
	}
	if strings.TrimSpace(c.Author) == "" {
		return fmt.Errorf("issues: comment needs an author")
	}
	if c.Created.IsZero() {
		c.Created = time.Now().UTC()
	}
	raw, err := RenderComment(c)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s/%s/%s/%s.md", IssuesDir, id, commentsDir, c.ID)
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, exists := files[path]; exists {
			return fmt.Errorf("issues: comment %s already exists", c.ID)
		}
		files[path] = raw
		return nil
	}, fmt.Sprintf("issue: comment on %s", id), c.Author)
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
	c, path, err := findIssueComment(g, issueID, commentID)
	if err != nil {
		return nil, err
	}
	if c.Deleted {
		return nil, fmt.Errorf("issues: cannot edit a deleted comment")
	}
	body = strings.TrimRight(body, "\n")
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("issues: a comment needs a body")
	}
	if problems := bodyProblems("comment", body); len(problems) > 0 {
		return nil, fmt.Errorf("issues: %s", problems[0])
	}
	c.Body = body
	raw, err := RenderComment(c)
	if err != nil {
		return nil, err
	}
	_, err = git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, ok := files[path]; !ok {
			return fmt.Errorf("issues: no comment %s", commentID)
		}
		files[path] = raw
		return nil
	}, fmt.Sprintf("issue: edit comment %s on %s", commentID, issueID), actorOr(actor, c.Author))
	if err != nil {
		return nil, err
	}
	return c, nil
}

// DeleteComment replaces a comment with a tombstone. The text stays in history —
// deleting is not redaction, which is still an admin force-push — and the marker
// remains so replies keep the parent they answer.
func DeleteIssueComment(g *git.Repo, issueID, commentID, actor string) (*Comment, error) {
	c, path, err := findIssueComment(g, issueID, commentID)
	if err != nil {
		return nil, err
	}
	if c.Deleted {
		return nil, fmt.Errorf("issues: comment %s is already deleted", commentID)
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
			return fmt.Errorf("issues: no comment %s", commentID)
		}
		files[path] = raw
		return nil
	}, fmt.Sprintf("issue: delete comment %s on %s", commentID, issueID), actorOr(actor, c.Author))
	if err != nil {
		return nil, err
	}
	return c, nil
}

// findComment locates one comment on the branch and returns it with the path it
// lives at, which is the file the edit or delete rewrites.
func findIssueComment(g *git.Repo, issueID, commentID string) (*Comment, string, error) {
	list, err := LoadIssues(g, Ref)
	if err != nil {
		return nil, "", err
	}
	for _, iss := range list {
		if iss.ID != issueID {
			continue
		}
		for i := range iss.Comments {
			if iss.Comments[i].ID == commentID {
				c := iss.Comments[i]
				return &c, IssueCommentPath(issueID, commentID), nil
			}
		}
		return nil, "", fmt.Errorf("issues: no comment %s on %s", commentID, issueID)
	}
	return nil, "", fmt.Errorf("issues: no issue %s", issueID)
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

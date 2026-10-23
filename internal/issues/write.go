package issues

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/frontmatter"
	"github.com/rodent-software/vole/internal/gitx"
)

// ErrNoChange is returned by Update when a mutator decides the entity already
// says what it would write. The branch does not move: an edit that changes
// nothing is not a commit.
var ErrNoChange = errors.New("no change")

// New fills in the fields a caller should not have to get right.
func New(title, body, author string, labels, assignees []string, now time.Time) (*Issue, error) {
	id, err := NewULID(now)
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
func NewComment(body, author string, now time.Time) (*Comment, error) {
	id, err := NewULID(now)
	if err != nil {
		return nil, err
	}
	return &Comment{ID: id, Author: strings.TrimSpace(author), Created: now.UTC(), Body: body}, nil
}

// Create writes a new issue onto the issues ref, creating the branch if needed.
func Create(g *gitx.Repo, iss *Issue, author string) error {
	if err := validateForWrite(iss); err != nil {
		return err
	}
	raw, err := renderIssue(iss)
	if err != nil {
		return err
	}
	base := fmt.Sprintf("%s/%s/", Dir, iss.ID)
	_, err = gitx.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, exists := files[base+issueName]; exists {
			return fmt.Errorf("issues: %s already exists", iss.ID)
		}
		files[base+issueName] = raw
		return nil
	}, fmt.Sprintf("issue: %s (%s)", iss.Title, iss.ID), actorOr(author, iss.Author))
	return err
}

// Update applies mutate to an existing issue and commits the result.
func Update(g *gitx.Repo, id string, mutate func(*Issue) error, actor string) (*Issue, error) {
	list, err := Load(g, Ref)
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
	if err := validateForWrite(target); err != nil {
		return nil, err
	}
	raw, err := renderIssue(target)
	if err != nil {
		return nil, err
	}
	base := fmt.Sprintf("%s/%s/", Dir, target.ID)
	_, err = gitx.CommitFiles(g, Ref, func(files map[string][]byte) error {
		files[base+issueName] = raw
		return nil
	}, fmt.Sprintf("issue: update %s", target.ID), actorOr(actor, target.Author))
	if err != nil {
		return nil, err
	}
	return target, nil
}

// AddComment appends a comment file to an existing issue.
func AddComment(g *gitx.Repo, id string, c *Comment, actor string) error {
	list, err := Load(g, Ref)
	if err != nil {
		return err
	}
	found := false
	for _, iss := range list {
		if iss.ID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("issues: no issue %s", id)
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
	raw, err := renderCommentFile(c)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s/%s/%s/%s.md", Dir, id, commentsDir, c.ID)
	_, err = gitx.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, exists := files[path]; exists {
			return fmt.Errorf("issues: comment %s already exists", c.ID)
		}
		files[path] = raw
		return nil
	}, fmt.Sprintf("issue: comment on %s", id), c.Author)
	return err
}

func renderCommentFile(c *Comment) ([]byte, error) {
	d := frontmatter.New()
	d.Word("author", c.Author)
	d.Word("created", c.Created.UTC().Format(time.RFC3339))
	return d.Bytes(strings.TrimRight(c.Body, "\n"))
}

// renderIssue writes an issue as one file: the frontmatter head, then the
// description as the body. One path per issue means one file to diff, blame or
// log, and no way for the two halves to disagree.
func renderIssue(iss *Issue) ([]byte, error) {
	d := frontmatter.New()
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

// validateForWrite runs the same checks the push boundary applies, so the CLI
// fails locally instead of after a round trip.
func validateForWrite(iss *Issue) error {
	var problems []string
	if strings.TrimSpace(iss.Title) == "" {
		problems = append(problems, "title is required")
	}
	if len(iss.Title) > maxTitleLen {
		problems = append(problems, fmt.Sprintf("title is %d bytes, limit %d", len(iss.Title), maxTitleLen))
	}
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

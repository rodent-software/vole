package requests

import (
	"fmt"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/frontmatter"
	"github.com/rodent-software/vole/internal/gitx"
	voleid "github.com/rodent-software/vole/internal/id"
	"github.com/rodent-software/vole/internal/issues"
)

// New builds a request with a fresh ULID. Nothing is assigned server-side, so
// concurrent authors never contend.
func New(title, body, author, authorID, base, head string, now time.Time) (*Request, error) {
	id, err := issues.NewULID(now)
	if err != nil {
		return nil, err
	}
	r := &Request{
		ID:          id,
		Title:       strings.TrimSpace(title),
		Author:      strings.TrimSpace(author),
		AuthorID:    authorID,
		Base:        base,
		Head:        head,
		State:       "open",
		Created:     now.UTC(),
		Description: body,
	}
	if err := validateForWrite(r); err != nil {
		return nil, err
	}
	return r, nil
}

func validateForWrite(r *Request) error {
	if r.Title == "" {
		return fmt.Errorf("requests: title is required")
	}
	if len(r.Title) > maxTitleLen {
		return fmt.Errorf("requests: title is %d bytes, limit %d", len(r.Title), maxTitleLen)
	}
	if r.Author == "" {
		return fmt.Errorf("requests: author is required")
	}
	if !voleid.Valid(r.AuthorID) {
		return fmt.Errorf("requests: author_id must be the author's account id")
	}
	if !branchNameRE.MatchString(r.Base) {
		return fmt.Errorf("requests: base %q is not a branch name", r.Base)
	}
	if r.Head != "" && !shaRE.MatchString(r.Head) {
		return fmt.Errorf("requests: head %q is not a full commit id", r.Head)
	}
	return nil
}

// renderRequest writes a request as one file: the head names the branch and the
// commit under review, the body says why.
func renderRequest(r *Request) ([]byte, error) {
	d := frontmatter.New()
	d.Text("title", r.Title)
	d.Word("state", r.State)
	d.Word("author", r.Author)
	d.Word("author_id", r.AuthorID)
	d.Word("base", r.Base)
	d.Word("head", r.Head)
	d.Word("created", r.Created.UTC().Format(time.RFC3339))
	return d.Bytes(strings.TrimRight(r.Description, "\n"))
}

// renderApproval writes an approval: three constrained fields and no body.
func renderApproval(a Approval) ([]byte, error) {
	d := frontmatter.New()
	d.Word("base", a.Base)
	d.Word("head", a.Head)
	d.Word("created", a.Created.UTC().Format(time.RFC3339))
	return d.Bytes("")
}

// Create writes a new request onto the metadata branch.
func Create(g *gitx.Repo, r *Request, actor string) error {
	if err := validateForWrite(r); err != nil {
		return err
	}
	raw, err := renderRequest(r)
	if err != nil {
		return err
	}
	base := fmt.Sprintf("%s/%s/", Dir, r.ID)
	_, err = gitx.CommitFiles(g, Ref, func(files map[string][]byte) error {
		if _, exists := files[base+requestName]; exists {
			return fmt.Errorf("requests: %s already exists", r.ID)
		}
		files[base+requestName] = raw
		return nil
	}, fmt.Sprintf("request: %s (%s)", r.Title, r.ID), actor)
	return err
}

// Get returns one request by id.
func Get(g *gitx.Repo, id string) (*Request, error) {
	list, err := Load(g, Ref)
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
func SetHead(g *gitx.Repo, id, head, actor string) (*Request, error) {
	var out *Request
	base := fmt.Sprintf("%s/%s/", Dir, id)
	_, err := gitx.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		r.Head = head
		if err := validateForWrite(r); err != nil {
			return err
		}
		raw, err := renderRequest(r)
		if err != nil {
			return err
		}
		files[base+requestName] = raw
		out = r
		return nil
	}, fmt.Sprintf("request: %s head -> %s", id, shortSHA(head)), actor)
	return out, err
}

// Approve records principal's approval of the request's current head and base.
func Approve(g *gitx.Repo, id, principal string, now time.Time, actor string) (*Request, error) {
	if !voleid.Valid(principal) {
		return nil, fmt.Errorf("requests: %q is not an account id", principal)
	}
	var out *Request
	base := fmt.Sprintf("%s/%s/", Dir, id)
	_, err := gitx.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, id)
		if err != nil {
			return err
		}
		if r.AuthorID == principal {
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
func SetState(g *gitx.Repo, id, state, actor string) (*Request, error) {
	switch state {
	case "open", "merged", "closed":
	default:
		return nil, fmt.Errorf("requests: state must be open or closed")
	}
	var out *Request
	base := fmt.Sprintf("%s/%s/", Dir, id)
	_, err := gitx.CommitFiles(g, Ref, func(files map[string][]byte) error {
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

// loadFrom reads a request out of the tree map a commit is being built from, so
// mutations always see the tip they are about to modify.
func loadFrom(files map[string][]byte, id string) (*Request, error) {
	contents := make(map[string]string, len(files))
	for k, v := range files {
		contents[k] = string(v)
	}
	list, err := Parse(contents)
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

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

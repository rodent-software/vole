// Package requests implements change requests: a proposed update to a branch,
// plus the approvals that allow it through.
//
//	refs/heads/vole
//	  requests/<ulid>/meta.json
//	  requests/<ulid>/description.md
//	  requests/<ulid>/approvals/<principal>.json
//
// An approval names the exact commit it reviewed. That is the whole point: a
// general "I approve this request" is worthless, because the head can move
// afterwards. If the head changes, the approvals no longer match and the gate
// closes again.
//
// Merging is a push. The pre-receive hook permits a push to a protected branch
// when it carries an approved request, so there is no merge button and no
// authenticated write surface to build.
package requests

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/id"
	"github.com/rodent-software/vole/internal/issues"
)

const (
	// Dir is the requests subtree on the metadata branch.
	Dir = "requests"
	// Ref is the metadata branch, shared with issues.
	Ref = issues.Ref

	metaName    = "meta.json"
	descName    = "description.md"
	approvalDir = "approvals"
	maxTitleLen = 200
)

var (
	ulidRE       = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	shaRE        = regexp.MustCompile(`^[0-9a-f]{40}$`)
	pathRE       = regexp.MustCompile(`^requests/([0-9A-HJKMNP-TV-Z]{26})(?:/(meta\.json|description\.md)|/approvals/([0-9A-HJKMNP-TV-Z]{26})\.json)$`)
	branchNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
)

type Request struct {
	ID          string
	Title       string
	Author      string // display name at the time of writing
	AuthorID    string // account id: what the approval gate compares against
	Base        string // branch name, e.g. "main"
	Head        string // commit sha under review
	State       string // open | merged | closed
	Created     time.Time
	Updated     time.Time
	Description string
	Approvals   []Approval
}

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

type meta struct {
	Title    string `json:"title"`
	Author   string `json:"author"`
	AuthorID string `json:"author_id"`
	Base     string `json:"base"`
	Head     string `json:"head"`
	State    string `json:"state"`
	Created  string `json:"created"`
	Updated  string `json:"updated,omitempty"`
}

// Load reads and validates every request on the metadata branch.
func Load(g *gitx.Repo, ref string) ([]*Request, error) {
	commit, err := g.RevParse(ref)
	if err != nil {
		return nil, err
	}
	if commit == "" {
		return nil, nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return nil, err
	}
	contents := map[string]string{}
	for _, e := range blobs {
		if !strings.HasPrefix(e.Name, Dir+"/") {
			continue
		}
		data, err := g.BlobBySHA(e.SHA)
		if err != nil {
			return nil, err
		}
		contents[e.Name] = string(data)
	}
	return Parse(contents)
}

// Parse turns requests paths into requests, validating as it goes.
func Parse(contents map[string]string) ([]*Request, error) {
	var problems []string
	byID := map[string]*Request{}

	paths := make([]string, 0, len(contents))
	for p := range contents {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	for _, path := range paths {
		if !strings.HasPrefix(path, Dir+"/") {
			continue
		}
		m := pathRE.FindStringSubmatch(path)
		if m == nil {
			problems = append(problems, fmt.Sprintf(
				"%s: not part of the request format (expected requests/<ulid>/meta.json, description.md or approvals/<user>.json)", path))
			continue
		}
		id := m[1]
		req := byID[id]
		if req == nil {
			req = &Request{ID: id, State: "open"}
			byID[id] = req
		}
		switch {
		case m[2] == metaName:
			applyMeta(req, contents[path], path, &problems)
		case m[2] == descName:
			req.Description = contents[path]
		case m[3] != "":
			a, prob := parseApproval(m[3], contents[path], path)
			if prob != "" {
				problems = append(problems, prob)
				continue
			}
			req.Approvals = append(req.Approvals, a)
		}
	}

	out := make([]*Request, 0, len(byID))
	for _, req := range byID {
		if req.Title == "" {
			problems = append(problems, fmt.Sprintf("%s/%s/%s: title is required", Dir, req.ID, metaName))
		}
		// Self-approval is not an approval. Catching it here rather than at the
		// gate means the author learns immediately instead of after a rejection.
		for _, a := range req.Approvals {
			if a.Principal == req.AuthorID {
				problems = append(problems, fmt.Sprintf(
					"%s/%s/%s/%s.json: the author cannot approve their own request", Dir, req.ID, approvalDir, a.Principal))
			}
		}
		sort.Slice(req.Approvals, func(i, j int) bool { return req.Approvals[i].Principal < req.Approvals[j].Principal })
		out = append(out, req)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })

	if len(problems) > 0 {
		return nil, &ValidationError{Problems: problems}
	}
	return out, nil
}

func applyMeta(req *Request, raw, path string, problems *[]string) {
	var m meta
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		*problems = append(*problems, fmt.Sprintf("%s: cannot parse: %v", path, err))
		return
	}
	req.Title = strings.TrimSpace(m.Title)
	if len(req.Title) > maxTitleLen {
		*problems = append(*problems, fmt.Sprintf("%s: title is %d bytes, limit %d", path, len(req.Title), maxTitleLen))
	}
	req.Author = strings.TrimSpace(m.Author)
	if req.Author == "" {
		*problems = append(*problems, fmt.Sprintf("%s: author is required", path))
	}
	req.AuthorID = strings.TrimSpace(m.AuthorID)
	if !id.Valid(req.AuthorID) {
		*problems = append(*problems, fmt.Sprintf(
			"%s: author_id must be the author's account id (a 26-character ULID), not their name; it is what blocks self-approval", path))
	}
	req.Base = strings.TrimSpace(m.Base)
	if !branchNameRE.MatchString(req.Base) {
		*problems = append(*problems, fmt.Sprintf("%s: base must be a branch name, got %q", path, req.Base))
	}
	req.Head = strings.TrimSpace(m.Head)
	if req.Head != "" && !shaRE.MatchString(req.Head) {
		*problems = append(*problems, fmt.Sprintf("%s: head must be a full 40-character commit id, got %q", path, req.Head))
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
	if m.Updated != "" {
		if t, err := time.Parse(time.RFC3339, m.Updated); err == nil {
			req.Updated = t.UTC()
		}
	}
}

func parseApproval(principal, raw, path string) (Approval, string) {
	a := Approval{Principal: principal}
	if !id.Valid(principal) {
		return a, fmt.Sprintf("%s: the file name must be the approver's account id (a 26-character ULID)", path)
	}
	var body struct {
		Base    string `json:"base"`
		Head    string `json:"head"`
		Created string `json:"created"`
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		return a, fmt.Sprintf("%s: cannot parse: %v", path, err)
	}
	if !shaRE.MatchString(body.Head) {
		return a, fmt.Sprintf("%s: head must be the full commit id that was reviewed", path)
	}
	a.Head = body.Head
	if !branchNameRE.MatchString(body.Base) {
		return a, fmt.Sprintf("%s: base must name the branch you approved (e.g. \"main\")", path)
	}
	a.Base = body.Base
	t, err := time.Parse(time.RFC3339, body.Created)
	if err != nil {
		return a, fmt.Sprintf("%s: created must be RFC3339: %v", path, err)
	}
	a.Created = t.UTC()
	return a, ""
}

// ApprovalPath returns the principal an approvals/ path belongs to, or "".
func ApprovalPath(path string) string {
	m := pathRE.FindStringSubmatch(path)
	if m == nil {
		return ""
	}
	return m[3]
}

type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	if len(e.Problems) == 1 {
		return e.Problems[0]
	}
	return fmt.Sprintf("%d problems: %s", len(e.Problems), strings.Join(e.Problems, "; "))
}

// Validate checks the requests subtree at commit.
func Validate(g *gitx.Repo, commit string) []string {
	if commit == "" || commit == gitx.ZeroSHA {
		return nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return []string{fmt.Sprintf("cannot read the requests tree: %v", err)}
	}
	contents := map[string]string{}
	for _, e := range blobs {
		if !strings.HasPrefix(e.Name, Dir+"/") {
			continue
		}
		data, err := g.BlobBySHA(e.SHA)
		if err != nil {
			return []string{fmt.Sprintf("cannot read %s: %v", e.Name, err)}
		}
		contents[e.Name] = string(data)
	}
	if _, err := Parse(contents); err != nil {
		if ve, ok := err.(*ValidationError); ok {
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
}

// Merge describes an approved outcome: the request that authorised the push and
// the principals whose approvals matched.
type Merge struct {
	Request   *Request
	Approvers []string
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
func FindApprovedMatch(g *gitx.Repo, list []*Request, req ApprovalRequirement) (*Merge, error) {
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
		case req.OldTip != "" && req.OldTip != gitx.ZeroSHA:
			parents, err := g.CommitParents(req.NewTip)
			if err != nil {
				nearest = err
				continue
			}
			if len(parents) == 2 {
				matches = (parents[0] == req.OldTip && parents[1] == r.Head) ||
					(parents[1] == req.OldTip && parents[0] == r.Head)
			}
		}
		if !matches {
			continue
		}
		var approvers []string
		for _, a := range r.Approvals {
			if a.Head == r.Head && a.Base == r.Base {
				approvers = append(approvers, a.Principal)
			}
		}
		if len(approvers) >= req.Required {
			return &Merge{Request: r, Approvers: approvers}, nil
		}
	}
	return nil, nearest
}

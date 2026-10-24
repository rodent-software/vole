package metadata

import (
	"fmt"
	"strings"

	"github.com/rodent-software/vole/core/git"
)

// Find returns one request by id. A unique prefix is accepted, because the list
// command prints full ids but people type the part they read.
func FindRequest(g *git.Repo, id string) (*Request, error) {
	id = strings.TrimSpace(id)
	list, err := LoadRequests(g, Ref)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		if r.ID == id || (len(id) >= 4 && strings.HasPrefix(r.ID, strings.ToUpper(id))) {
			return r, nil
		}
	}
	return nil, fmt.Errorf("no change request matches %q", id)
}

// CurrentApprovals counts the approvals that still name the request's current
// head and base. An approval of an older head is history, not a vote.
func (r *Request) CurrentApprovals() int {
	n := 0
	for _, a := range r.Approvals {
		if a.Head == r.Head && a.Base == r.Base {
			n++
		}
	}
	return n
}

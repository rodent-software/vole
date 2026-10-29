package metadata

import (
	"fmt"
	"strings"

	"github.com/rodent-software/vole/core/git"
)

// Find returns one request by id. A unique prefix is accepted, because the list
// command prints full ids but people type the part they read. A bare number is
// the alias `#42` names, shared with issues, so the kind is checked rather than
// assumed: asking for a change request by an issue's number is a mistake worth
// naming.
func FindRequest(g *git.Repo, id string) (*Request, error) {
	id = TrimReference(id)
	if num, ok := ParseNumber(id); ok {
		nums, err := LoadNumbers(g, Ref)
		if err != nil {
			return nil, err
		}
		found, kind, ok := nums.At(num)
		if !ok {
			return nil, fmt.Errorf("no change request or issue is #%d", num)
		}
		if kind != KindRequest {
			return nil, fmt.Errorf("#%d is an issue, not a change request: %s", num, found)
		}
		id = found
	}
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
func (r *Request) CurrentApprovals() int { return r.CurrentApprovalsBy(nil) }

// CurrentApprovalsBy is CurrentApprovals with the eligibility rule the gate and the
// page use: an approval counts only while its author is still an active account
// that maintains the repository.
func (r *Request) CurrentApprovalsBy(eligible func(string) bool) int {
	n := 0
	for _, a := range r.Approvals {
		if a.Head == r.Head && a.Base == r.Base && (eligible == nil || eligible(a.Principal)) {
			n++
		}
	}
	return n
}

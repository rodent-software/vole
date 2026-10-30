package metadata

// State changes are recoverable from the metadata log because SetIssueState and
// SetRequestState write a canonical subject: the resource, its id, and the new
// state. Reading subjects rather than diffing every issue file keeps the
// activity feed to one git call and leaves the file format alone.

import (
	"strings"
	"time"

	"github.com/rodent-software/vole/core/git"
	voleid "github.com/rodent-software/vole/core/id"
)

// StateChange is one closed, reopened, or merged event from the metadata branch.
type StateChange struct {
	Kind  string // issue | request
	ID    string
	State string // open | closed | merged
	Actor string
	Time  time.Time
}

// LoadStateChanges reads at most n metadata commits and returns the state
// changes among them, newest first.
func LoadStateChanges(g *git.Repo, n int) ([]StateChange, error) {
	commits, err := g.Log(Ref, n)
	if err != nil {
		return nil, err
	}
	out := make([]StateChange, 0, len(commits)/4)
	for _, c := range commits {
		kind, id, state, ok := ParseStateSubject(c.Subject)
		if !ok {
			continue
		}
		out = append(out, StateChange{
			Kind: kind, ID: id, State: state,
			Actor: c.Author, Time: time.Unix(c.When, 0).UTC(),
		})
	}
	return out, nil
}

// ParseStateSubject reads the canonical subject SetIssueState and SetRequestState
// write. It is exported so the index can derive the same events from the commits
// it reads without a second copy of the format.
func ParseStateSubject(subject string) (kind, id, state string, ok bool) {
	fields := strings.Fields(subject)
	if len(fields) != 3 {
		return "", "", "", false
	}
	switch fields[0] {
	case "issue:":
		kind = "issue"
	case "request:":
		kind = "request"
	default:
		return "", "", "", false
	}
	id, state = fields[1], fields[2]
	if !voleid.Valid(id) {
		return "", "", "", false
	}
	switch kind {
	case "issue":
		if state != "open" && state != "closed" {
			return "", "", "", false
		}
	case "request":
		if state != "open" && state != "closed" && state != "merged" {
			return "", "", "", false
		}
	}
	return kind, id, state, true
}

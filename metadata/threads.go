package metadata

// Review finding resolution state.
//
// A comment is immutable words; whether a finding is still open is collaborative
// review state. Keeping it in its own file means the finding's author is not the
// only account that can resolve or reopen it, while its history stays on the
// metadata branch with everything else.

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"rodent.software/vole/core/git"
)

const (
	ThreadOpen     = "open"
	ThreadResolved = "resolved"
)

// ThreadState is the latest resolution record for one top-level finding.
type ThreadState struct {
	Thread  string
	State   string
	By      string
	Head    string
	Created time.Time
}

// RequestThreadPath is where a finding's resolution state lives.
func RequestThreadPath(requestID, commentID string) string {
	return fmt.Sprintf("%s/%s/threads/%s.md", ChangesDir, requestID, commentID)
}

// RequestThreadIDs returns the request and root comment a threads/ path names.
func RequestThreadIDs(path string) (requestID, commentID string, ok bool) {
	m := requestPathRE.FindStringSubmatch(path)
	if m == nil || m[5] == "" {
		return "", "", false
	}
	return m[1], m[5], true
}

// IsRequestThreadPath reports whether path is a resolution record on a request.
func IsRequestThreadPath(path string) bool {
	_, _, ok := RequestThreadIDs(path)
	return ok
}

func parseThreadState(rootID, raw, path string) (ThreadState, string) {
	ts := ThreadState{Thread: rootID}
	head, _, err := Split([]byte(raw))
	if err != nil {
		return ts, fmt.Sprintf("%s: %v", path, err)
	}
	var m struct {
		State   string `yaml:"state"`
		By      string `yaml:"by"`
		Head    string `yaml:"head"`
		Created string `yaml:"created"`
	}
	if err := Decode(head, &m); err != nil {
		return ts, fmt.Sprintf("%s: cannot parse frontmatter: %v", path, err)
	}
	ts.State = strings.TrimSpace(m.State)
	switch ts.State {
	case ThreadOpen, ThreadResolved:
	default:
		return ts, fmt.Sprintf("%s: state must be %q or %q, got %q", path, ThreadOpen, ThreadResolved, ts.State)
	}
	ts.By = strings.TrimSpace(m.By)
	if ts.By == "" {
		return ts, fmt.Sprintf("%s: by is required", path)
	}
	if !assigneeRE.MatchString(ts.By) {
		return ts, fmt.Sprintf("%s: by %q is not an account name", path, ts.By)
	}
	ts.Head = strings.TrimSpace(m.Head)
	if !shaRE.MatchString(ts.Head) {
		return ts, fmt.Sprintf("%s: head must be the full 40-character commit id resolved", path)
	}
	if m.Created == "" {
		return ts, fmt.Sprintf("%s: created is required", path)
	}
	t, err := time.Parse(time.RFC3339, m.Created)
	if err != nil {
		return ts, fmt.Sprintf("%s: created must be RFC3339: %v", path, err)
	}
	ts.Created = t.UTC()
	return ts, ""
}

func renderThreadState(ts ThreadState) ([]byte, error) {
	d := NewDoc()
	d.Word("state", ts.State)
	d.Word("by", ts.By)
	d.Word("head", ts.Head)
	d.Word("created", ts.Created.UTC().Format(time.RFC3339))
	return d.Bytes("")
}

// IsBlockingFinding reports whether a finding gates landing. Non-blocking
// findings remain review work with open/resolved state, but do not block a
// merge. Legacy findings with no severity record remain blocking.
func (c Comment) IsBlockingFinding() bool {
	return c.IsFinding() && c.Severity != SeverityNonBlocking
}

// OpenFindings returns the ids of top-level findings that are still open. A
// finding with no thread record is open; resolved records are not. Deleted
// comments and ordinary comments are excluded.
func (r *Request) OpenFindings() []string {
	return r.openFindings(false)
}

// OpenBlockingFindings returns the ids of open top-level findings that block
// landing. Non-blocking findings remain tracked but are advisory.
func (r *Request) OpenBlockingFindings() []string {
	return r.openFindings(true)
}

func (r *Request) openFindings(blockingOnly bool) []string {
	if r == nil {
		return nil
	}
	var open []string
	for _, c := range r.Comments {
		if c.Deleted || c.ReplyTo != "" || !c.IsFinding() {
			continue
		}
		if blockingOnly && !c.IsBlockingFinding() {
			continue
		}
		if ts, ok := r.Threads[c.ID]; ok && ts.State == ThreadResolved {
			continue
		}
		open = append(open, c.ID)
	}
	return open
}

// SetRequestThreadState resolves or reopens one finding. The current request
// head is recorded with the decision so a later head move cannot make an old
// resolution look like it verified new code. Resolution is also allowed on a
// merged or closed request so stale findings from before the merge gate existed
// can be cleaned up against the frozen head.
func SetRequestThreadState(g *git.Repo, requestID, commentID, state, actor string, now time.Time) (*Request, error) {
	state = strings.TrimSpace(state)
	if state != ThreadOpen && state != ThreadResolved {
		return nil, fmt.Errorf("requests: thread state must be %q or %q", ThreadOpen, ThreadResolved)
	}
	actor = strings.TrimSpace(actor)
	if !assigneeRE.MatchString(actor) {
		return nil, fmt.Errorf("requests: %q is not an account name", actor)
	}
	var out *Request
	path := RequestThreadPath(requestID, commentID)
	_, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		r, err := loadFrom(files, requestID)
		if err != nil {
			return err
		}
		c, ok := commentOf(r.Comments, commentID)
		if !ok {
			return fmt.Errorf("requests: no comment %s on %s", commentID, requestID)
		}
		if c.ReplyTo != "" {
			return fmt.Errorf("requests: only a top-level finding can be resolved")
		}
		if !c.IsFinding() {
			return fmt.Errorf("requests: comment %s is a comment, not a finding", commentID)
		}
		if c.Deleted {
			return fmt.Errorf("requests: comment %s is deleted", commentID)
		}
		if r.Head == "" || !shaRE.MatchString(r.Head) {
			return fmt.Errorf("requests: %s has no head commit to record with the resolution", requestID)
		}
		if existing, ok := r.Threads[commentID]; ok && existing.State == state {
			out = r
			return ErrNoChange
		}
		ts := ThreadState{Thread: commentID, State: state, By: actor, Head: r.Head, Created: now.UTC()}
		raw, err := renderThreadState(ts)
		if err != nil {
			return err
		}
		if r.Threads == nil {
			r.Threads = map[string]ThreadState{}
		}
		r.Threads[commentID] = ts
		files[path] = raw
		out = r
		return nil
	}, fmt.Sprintf("request: comment %s %s on %s", commentID, state, requestID), actor)
	if errors.Is(err, ErrNoChange) {
		return out, nil
	}
	return out, err
}

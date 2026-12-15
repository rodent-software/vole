package web

// What one page reads twice.
//
// A page and its header are built from the same facts: the repository, how many
// issues and change requests are open, and the change requests themselves. Each
// of those reads is git work, and the metadata branch grows with the number of
// issues and changes, so asking for the same list twice is the difference
// between a page that costs one read and one that costs two.
//
// The memo is per request and only for reads. A request that writes metadata
// answers with a redirect, so it has nothing to memoise and cannot be served a
// list it just invalidated; the next request sees the write. Nothing is cached
// across requests, which is why a push is visible on the next page load without
// a hook, a TTL, or an invalidation protocol.

import (
	"context"
	"fmt"
	"net/http"
	"sync"

	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// memoKey is the context key for the request's memo. It is a private type so no
// other package can install a value under it.
type memoKey struct{}

type memoCounts struct {
	issues, requests int
}

type memoRequests struct {
	list []*metadata.Request
	err  error
}

// memoHead is the metadata branch's commit as resolved for this request. The
// index and the request list both need it, and it cannot move under a read
// request without a push arriving mid-render.
type memoHead struct {
	sha string
	err error
}

type requestMemo struct {
	mu      sync.Mutex
	repos   map[string]*repo.Meta
	counts  map[string]memoCounts
	lists   map[string]memoRequests
	ensured map[string]error
	heads   map[string]memoHead
}

func newRequestMemo() *requestMemo {
	return &requestMemo{
		repos:   map[string]*repo.Meta{},
		counts:  map[string]memoCounts{},
		lists:   map[string]memoRequests{},
		ensured: map[string]error{},
		heads:   map[string]memoHead{},
	}
}

// withMemo gives a read request one memo. A mutating request gets none: it may
// have just changed what it would be reading.
func withMemo(r *http.Request) *http.Request {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), memoKey{}, newRequestMemo()))
}

// memoOf returns the request's memo, or nil when the request has none. Callers
// treat nil as "read it directly", so a helper can be used from a write handler
// that has no memo.
func memoOf(r *http.Request) *requestMemo {
	memo, _ := r.Context().Value(memoKey{}).(*requestMemo)
	return memo
}

// repo opens a repository by name, once per request. Opening it resolves HEAD's
// branch with a git call, and a page opens the same repository for its header,
// its body and its ACL: the same fact does not need three processes.
func (w *Web) repo(memo *requestMemo, name string) (*repo.Meta, error) {
	if memo != nil {
		memo.mu.Lock()
		m, ok := memo.repos[name]
		memo.mu.Unlock()
		if ok {
			return m, nil
		}
	}
	m, err := w.Repos.Open(name)
	if err != nil {
		return nil, err
	}
	if memo != nil {
		memo.mu.Lock()
		memo.repos[name] = m
		memo.mu.Unlock()
	}
	return m, nil
}

// metadataHead resolves the metadata branch once per request. Both the index
// refresh and the change-request read start by resolving it, and a page needs
// both.
func (w *Web) metadataHead(memo *requestMemo, m *repo.Meta) (string, error) {
	if memo == nil {
		return m.Git().RefCommit(metadata.Ref)
	}
	memo.mu.Lock()
	h, ok := memo.heads[m.Name]
	memo.mu.Unlock()
	if ok {
		return h.sha, h.err
	}
	sha, err := m.Git().RefCommit(metadata.Ref)
	memo.mu.Lock()
	memo.heads[m.Name] = memoHead{sha: sha, err: err}
	memo.mu.Unlock()
	return sha, err
}

// ensureIndex refreshes the rows the repository derives from its metadata branch
// at most once per request. Every surface that shows a number or a count asks
// for it, and the refresh starts with a git call to see whether the branch
// moved: the header, the issue list and the number in a URL should not each pay
// for the same check on one page.
func (w *Web) ensureIndex(memo *requestMemo, m *repo.Meta) error {
	if memo == nil {
		return w.Index.Ensure(m)
	}
	memo.mu.Lock()
	err, ok := memo.ensured[m.Name]
	memo.mu.Unlock()
	if ok {
		return err
	}
	head, err := w.metadataHead(memo, m)
	if err == nil {
		err = w.Index.EnsureAt(m, head)
	}
	memo.mu.Lock()
	memo.ensured[m.Name] = err
	memo.mu.Unlock()
	return err
}

// requestsAt returns the change requests on the metadata branch, reading them
// once per request. The list is the whole branch, so the header's open count and
// the page's rows share one read rather than paying for the tree twice.
func (w *Web) requestsAt(memo *requestMemo, m *repo.Meta) ([]*metadata.Request, error) {
	if memo == nil {
		return metadata.LoadRequests(m.Git(), metadata.Ref)
	}
	memo.mu.Lock()
	entry, ok := memo.lists[m.Name]
	memo.mu.Unlock()
	if ok {
		return entry.list, entry.err
	}
	head, err := w.metadataHead(memo, m)
	var list []*metadata.Request
	if err == nil {
		list, err = metadata.LoadRequestsAt(m.Git(), head)
	}
	memo.mu.Lock()
	memo.lists[m.Name] = memoRequests{list: list, err: err}
	memo.mu.Unlock()
	return list, err
}

// requestAt returns one change request for rendering. A read request uses the
// index, which ensureIndex refreshes to the branch's current commit. A write
// request reads git instead: it has no memo because it may have just changed the
// record, and it must not be answered by the version it replaced.
func (w *Web) requestAt(memo *requestMemo, m *repo.Meta, id string) (*metadata.Request, error) {
	if w.Index != nil && memo != nil {
		if err := w.ensureIndex(memo, m); err != nil {
			return nil, err
		}
		req, err := w.Index.Request(m.ID, id)
		if err == nil {
			w.enrichRequestAttachments(m, req)
		}
		return req, err
	}
	head, err := w.metadataHead(memo, m)
	if err != nil {
		return nil, err
	}
	req, found, err := metadata.LoadRequestAt(m.Git(), head, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("requests: no request %s", id)
	}
	return req, nil
}

// issueAt returns one issue for rendering, on the same rule: the index for a
// read request, git for a write or a Web without an index.
func (w *Web) issueAt(memo *requestMemo, m *repo.Meta, id string) (*metadata.Issue, error) {
	if w.Index != nil && memo != nil {
		if err := w.ensureIndex(memo, m); err != nil {
			return nil, err
		}
		iss, err := w.Index.Issue(m.ID, id)
		if err == nil {
			w.enrichIssueAttachments(m, iss)
		}
		return iss, err
	}
	iss, err := index.LoadIssue(m, id)
	if err == nil {
		w.enrichIssueAttachments(m, iss)
	}
	return iss, err
}

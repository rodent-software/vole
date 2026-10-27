package web

// Bounds for the pages that shell out to git.
//
// Search, compare, blame, history and archives each start a git process against a
// repository somebody else controls. A repository can be large, a diff can be
// quadratic, and a blame walks history: none of these is bounded by anything the
// instance configured, and all of them are reachable by an anonymous reader on a
// public repository. So each one takes a slot from a fixed-size pool and runs under
// a deadline; past the wait the reader is told to come back rather than queued
// behind an unbounded number of other readers.

import (
	"context"
	"net/http"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/repo"
)

const (
	// webGitConcurrent bounds how many of these pages run git at once.
	webGitConcurrent = 8
	// webGitTimeout bounds one page's git work. A read of a repository this size
	// takes milliseconds; a minute means something is wrong, and the process is
	// killed rather than left to finish after the reader has gone.
	webGitTimeout = 30 * time.Second
	// webGitWait is how long a page waits for a slot before answering 503.
	webGitWait = 5 * time.Second
)

// gitSlot takes one of the bounded slots, waiting a short while so a burst of page
// loads queues instead of failing. It answers the request itself when there is no
// slot, and reports whether the handler should continue.
func (w *Web) gitSlot(rw http.ResponseWriter, r *http.Request) (func(), bool) {
	if w.gitSem == nil {
		return func() {}, true
	}
	select {
	case w.gitSem <- struct{}{}:
		return func() { <-w.gitSem }, true
	default:
	}
	wait := w.gitWait
	if wait <= 0 {
		wait = webGitWait
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case w.gitSem <- struct{}{}:
		return func() { <-w.gitSem }, true
	case <-t.C:
		rw.Header().Set("Retry-After", "5")
		http.Error(rw, "the server is busy running other repository queries; try again shortly", http.StatusServiceUnavailable)
		return nil, false
	}
}

// gitRepo returns the repository handle with this page's deadline attached, so a
// git process that outlives it is killed instead of holding a slot. The caller must
// call cancel when the handler is done.
func gitRepo(r *http.Request, m *repo.Meta) (*git.Repo, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(r.Context(), webGitTimeout)
	return m.Git().WithContext(ctx), cancel
}

package web

// The locks page.
//
// A lock is a claim on a path, held by one account until released — the thing a team
// agrees on before editing a file git cannot merge. What makes it worth a page is that
// the whole protocol is invisible from outside: `git lfs lock` succeeds, and then the
// next person to push that path is refused with no way to find out why without asking
// somebody. "Who is holding what" is the question, and it is a read-only one, which is
// exactly what an anonymous web can answer.
//
// Visibility follows the clone rule like every other page: a lock is only shown for a
// repository the reader could clone, because a path name is repository content.

import (
	"net/http"
	"sort"
	"time"

	"github.com/rodent-software/vole/core/lfs"
)

// locksFilterAll is "every lock in the repository", one page. A forge has tens of locks;
// the API's paging exists for clients, not for this page.
var locksFilterAll = lfs.LockFilter{Limit: lfs.LockMaxLimit}

// lockView is one row: the path, who holds it, and since when.
type lockView struct {
	Path  string
	Owner string
	Since time.Time
	Ref   string
}

// LocksPage serves GET /r/<name>/locks.
func (w *Web) LocksPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	var (
		held    []lockView
		total   int
		problem string
	)
	if w.Locks != nil {
		found, _, err := w.Locks.List(m.ID, locksFilterAll)
		if err != nil {
			w.Logger("locks page %s: %v", m.Name, err)
			problem = "the lock table could not be read"
		}
		total = len(found)
		for _, l := range found {
			name := l.Owner
			if w.Ident != nil {
				if n := w.Ident.Label(l.Owner); n != "" {
					name = n
				}
			}
			held = append(held, lockView{Path: l.Path, Owner: name, Since: l.LockedAt, Ref: l.Ref})
		}
		// Newest first: a lock somebody just took is the one being asked about.
		sort.Slice(held, func(i, j int) bool { return held[i].Since.After(held[j].Since) })
	}
	w.render(rw, "locks", struct {
		Page
		Name    string
		Locks   []lockView
		Count   int
		Problem string
	}{
		Page:    w.page(r, m.Name+" · locks"),
		Name:    m.Name,
		Locks:   held,
		Count:   total,
		Problem: problem,
	}, 0)
}

package web

// The Commits tab lists the commits a change request carries, oldest first, so
// a reviewer can read the branch the way it was written and open any commit on
// its own page. It is a list, not a second diff: the commit page already owns
// the files and the patch.

import (
	"net/http"
	"strconv"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

// requestCommitPageSize is how many commits one page of the change shows. A
// commit row is one line, so a page can hold more than the issue and change
// lists without becoming a scroll.
const requestCommitPageSize = 50

// requestCommitsView is the Commits tab: the page of commits and the pager that
// says where in the branch they sit.
type requestCommitsView struct {
	requestSidebarView
	Tab     string
	Commits []git.Commit
	Pager   pager
}

// RequestCommits serves the Commits tab for one change. Pagination swaps only
// the list, so a reviewer keeps the request header, tabs, and sidebar in place
// while stepping through the branch.
func (w *Web) RequestCommits(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	req, err := w.requestAt(memoOf(r), m, r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}

	change := w.reviewDiff(m, req)
	commits, err := requestCommits(m.Git(), req, change)
	if err != nil {
		w.Logger("request commits %s: %v", req.ID, err)
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pg := newPager(len(commits), requestCommitPageSize, page, func(n int) string {
		return requestCommitsURL(m.Name, req.ID, n)
	}).forSwap("Commit pages", "#request-commits")
	from, to := pg.rows()
	commits = commits[from:to]

	view := requestCommitsView{
		requestSidebarView: w.requestSidebar(r, m, req, "commits", "").withLanding(w.landingFrom(m, req, change)),
		Tab:                "commits",
		Commits:            commits,
		Pager:              pg,
	}
	if htmxRequest(r) {
		w.render(rw, "request_commit_list", view, 0)
		return
	}
	w.render(rw, "request_commits", view, 0)
}

// requestCommits lists the commits a request carries, oldest first. While the
// request is open that is the base..head range; once it has merged, the range
// starts at the recorded pre-landing base and stops at the head, so the landing
// merge commit is not shown as part of what was reviewed.
func requestCommits(g *git.Repo, req *metadata.Request, change reviewChange) ([]git.Commit, error) {
	from, to, ok := requestCommitRange(req, change)
	if !ok {
		return nil, nil
	}
	return g.LogRange(from, to)
}

// requestCommitRange names the ends of the range the Commits tab lists. An open
// request's inventory is the three-dot range string; a landed one keeps the base
// tip that was the "before" side of the landing. A landed request written before
// merged_base existed has no range to show: the whole history is not its change.
func requestCommitRange(req *metadata.Request, change reviewChange) (from, to string, ok bool) {
	if req.Head == "" {
		return "", "", false
	}
	if base, head, cut := strings.Cut(change.From, "..."); cut {
		return base, head, true
	}
	if change.From == "" || change.To == "" {
		return "", "", false
	}
	return change.From, req.Head, true
}

func requestCommitsURL(name, id string, page int) string {
	u := "/" + name + "/changes/" + id + "/commits"
	if page > 1 {
		u += "?page=" + strconv.Itoa(page)
	}
	return u
}

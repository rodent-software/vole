package web

// Commit pages: metadata plus the patch the commit introduced. This is the view
// a reviewer needs before approving anything, and it is read-only like the rest
// of the web — the review itself is a git artifact, not a web session.

import (
	"net/http"

	"github.com/rodent-software/vole/core/git"
)

// diffCap bounds what a single view renders. A patch is parsed in memory and
// shown in full; a generated 50 MiB diff is not a review, so it is cut and
// labelled as cut.
const diffCap = 512 << 10

func (w *Web) CommitView(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	g := m.Git()
	sha, err := g.RevParse(r.PathValue("sha"))
	if err != nil || sha == "" {
		http.NotFound(rw, r)
		return
	}
	log, err := g.Log(sha, 1)
	if err != nil || len(log) == 0 {
		http.NotFound(rw, r)
		return
	}
	patch, truncated, err := g.ShowPatch(sha, diffCap)
	if err != nil {
		http.Error(rw, "vole: cannot read that commit", http.StatusInternalServerError)
		return
	}
	body, _ := g.CommitBody(sha)
	files := parseDiff(patch)
	added, removed := diffSummary(files)
	parents, _ := g.CommitParents(sha)

	w.render(rw, "commit", struct {
		Page
		Name           string
		Commit         git.Commit
		Body           string
		Files          []diffFile
		Added          int
		Removed        int
		Truncated      bool
		Parents        []string
		LineCommentURL string
	}{
		Page:    w.page(r, m.Name+" · "+log[0].Subject),
		Name:    m.Name,
		Commit:  log[0],
		Body:    body,
		Files:   files,
		Added:   added,
		Removed: removed,
		// A cut patch and a patch with nothing in it look the same to a parser;
		// the flag is what tells the reader which one they have.
		Truncated:      truncated,
		Parents:        parents,
		LineCommentURL: "",
	}, 0)
}

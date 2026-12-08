package web

// Compare is the read-only answer to "what would land if this branch moved onto
// that one". Three-dot ranges use the merge base, like a change request; a
// two-dot range diffs the two endpoints directly. The patch parser is the same
// one the commit and review views use.

import (
	"net/http"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/images"
	"rodent.software/vole/metadata"
)

type compareView struct {
	Page
	Name           string
	Base           string
	Head           string
	BaseCommit     string
	HeadCommit     string
	TwoDot         bool
	Commits        []git.Commit
	Files          []diffFile
	Added          int
	Removed        int
	Refs           []string
	Error          string
	Compared       bool
	LineCommentURL string
}

func (w *Web) Compare(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	release, ok := w.gitSlot(rw, r)
	if !ok {
		return
	}
	defer release()
	g, cancel := gitRepo(r, m)
	defer cancel()
	base, head := r.URL.Query().Get("base"), r.URL.Query().Get("head")
	twoDot := false
	if span := r.PathValue("range"); span != "" {
		if b, h, ok := strings.Cut(span, "..."); ok {
			base, head = b, h
		} else if b, h, ok := strings.Cut(span, ".."); ok {
			base, head, twoDot = b, h, true
		}
	}
	base, head = strings.TrimSpace(base), strings.TrimSpace(head)
	view := compareView{
		Page: w.page(r, m.Name+" · compare"), Name: m.Name,
		Base: base, Head: head, TwoDot: twoDot, Refs: compareRefs(g),
	}
	if base == "" || head == "" {
		w.render(rw, "compare", view, 0)
		return
	}
	view.Compared = true
	baseCommit, _ := g.RevParse(base)
	headCommit, _ := g.RevParse(head)
	view.BaseCommit, view.HeadCommit = baseCommit, headCommit
	if baseCommit == "" || headCommit == "" {
		view.Error = "One of those revisions does not exist."
		w.render(rw, "compare", view, http.StatusBadRequest)
		return
	}

	from := baseCommit
	if !twoDot {
		mb, err := g.MergeBase(baseCommit, headCommit)
		if err != nil {
			view.Error = "Those branches do not share a merge base."
			w.render(rw, "compare", view, http.StatusBadRequest)
			return
		}
		from = mb
	}
	view.Commits, _ = g.CommitsBetween(from, headCommit, 50)
	rangeSpec := baseCommit + ".." + headCommit
	if !twoDot {
		rangeSpec = baseCommit + "..." + headCommit
	}
	patch, err := g.Diff(rangeSpec, "")
	if err != nil {
		w.serverError(rw, r, "cannot compare those revisions: "+err.Error())
		return
	}
	view.Files = parseDiff(patch)
	// The old side is the merge base a three-dot range diffs from, not the base
	// branch tip: that is what the patch's old lines actually are.
	withDiffMedia(m.Name, from, headCommit, view.Files)
	view.Added, view.Removed = diffSummary(view.Files)
	w.render(rw, "compare", view, 0)
}

func compareRefs(g *git.Repo) []string {
	seen := map[string]bool{}
	var refs []string
	internal := strings.TrimPrefix(metadata.Ref, "refs/heads/")
	entries, err := g.Refs("refs/heads/", "refs/tags/")
	if err != nil {
		return nil
	}
	for _, e := range entries {
		var name string
		branch := false
		switch {
		case strings.HasPrefix(e.Name, "refs/heads/"):
			name = strings.TrimPrefix(e.Name, "refs/heads/")
			branch = true
		case strings.HasPrefix(e.Name, "refs/tags/"):
			name = strings.TrimPrefix(e.Name, "refs/tags/")
		}
		if name == "" || name == internal || (branch && images.IsBranch(name)) || seen[name] {
			continue
		}
		seen[name] = true
		refs = append(refs, name)
	}
	sort.Strings(refs)
	return refs
}

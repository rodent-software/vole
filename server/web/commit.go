package web

// Commit pages: a commit's metadata above a tree of the files it touched, and
// the diff of the one file that is open. A broad commit is reviewed file by
// file, because rendering every patch at once turns one page load into every
// blob the commit touched. This is read-only like the rest of the web — the
// review itself is a git artifact, not a web session.

import (
	"net/http"

	"rodent.software/vole/core/git"
)

// commitView is the commit page: the metadata, the changed-file tree, and the
// pane the selected file's diff renders in.
type commitView struct {
	Page
	Name           string
	Commit         git.Commit
	Body           string
	Parents        []string
	FileCount      int
	FilesTruncated bool
	Tree           []*treeNode
	Main           commitMainView
}

// commitMainView is the diff pane, both as the page's main column and as the
// HTMX fragment a tree click swaps in.
type commitMainView struct {
	Path    string
	Files   []diffFile
	Added   int
	Removed int
	// A commit page is read-only, so a diff line has nowhere to attach a review
	// comment; the diff component reads this and draws no comment control.
	LineCommentURL string
}

// CommitView renders one commit, opening the first file it touched. A path
// deep-links one file, and tree clicks fetch only the diff pane over HTMX.
func (w *Web) CommitView(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	g := m.Git()
	sha, err := g.RevParse(r.PathValue("sha"))
	if err != nil || sha == "" {
		w.notFound(rw, r)
		return
	}
	log, err := g.Log(sha, 1)
	if err != nil || len(log) == 0 {
		w.notFound(rw, r)
		return
	}
	// The tree is built from the names alone: reading every file's hunks to find
	// out which files the commit touched is what makes a commit page expensive.
	changes, err := g.ShowNameStatus(sha)
	if err != nil {
		w.serverError(rw, r, "cannot read that commit: "+err.Error())
		return
	}
	files := changedFiles(changes)
	truncated := false
	if len(files) > maxTreeFiles {
		files = files[:maxTreeFiles]
		truncated = true
	}

	selected := r.PathValue("path")
	if selected == "" && len(files) > 0 {
		selected = diffFilePath(files[0])
	}
	chosen := -1
	for i := range files {
		if diffFilePath(files[i]) == selected {
			chosen = i
			break
		}
	}
	if selected != "" && chosen < 0 {
		w.notFound(rw, r)
		return
	}
	parents, _ := g.CommitParents(sha)
	main, err := commitDiff(g, sha, selected, files, chosen)
	if err != nil {
		w.serverError(rw, r, "cannot read that commit: "+err.Error())
		return
	}
	// A picture's two sides are the parent and this commit. A root commit has no
	// parent, so only the added side can be shown.
	oldRef := ""
	if len(parents) > 0 {
		oldRef = parents[0]
	}
	withDiffMedia(m.Name, oldRef, sha, main.Files)
	if htmxRequest(r) {
		w.render(rw, "commit_main", main, 0)
		return
	}
	body, _ := g.CommitBody(sha)
	w.render(rw, "commit", commitView{
		Page:           w.page(r, m.Name+" · "+log[0].Subject),
		Name:           m.Name,
		Commit:         log[0],
		Body:           body,
		Parents:        parents,
		FileCount:      len(files),
		FilesTruncated: truncated,
		Tree:           buildReviewTree(files, selected),
		Main:           main,
	}, 0)
}

// commitDiff reads the patch of the one file being shown, and only that file's.
func commitDiff(g *git.Repo, sha, selected string, files []diffFile, chosen int) (commitMainView, error) {
	main := commitMainView{Path: selected}
	if chosen < 0 {
		return main, nil
	}
	f := files[chosen]
	patch := ""
	if len(f.pathspec()) > 0 {
		var err error
		if patch, err = g.ShowPatchPath(sha, f.pathspec()); err != nil {
			return main, err
		}
	}
	for _, p := range parseDiff(patch) {
		if diffFilePath(p) == selected {
			main.Files = []diffFile{p}
			break
		}
	}
	if main.Files == nil {
		// A patch git printed nothing for (a mode change, for instance) still
		// belongs in the pane: the tree lists it, so the pane can never pretend
		// it is not there.
		f.Language = prismLanguage(f.Label())
		main.Files = []diffFile{f}
	}
	main.Added, main.Removed = diffSummary(main.Files)
	return main, nil
}

// changedFiles turns a name-status list, or a change's inventory, into the rows a
// changed-file tree and its pane need: the same shape a parsed diff produces, so
// the status mark, the label and the line counts are derived the same way
// whichever read built them.
func changedFiles(changes []git.PathChange) []diffFile {
	files := make([]diffFile, 0, len(changes))
	for _, c := range changes {
		f := diffFile{OldPath: c.Old, NewPath: c.New, Added: c.Added, Removed: c.Removed, Binary: c.Binary}
		f.Language = prismLanguage(f.Label())
		files = append(files, f)
	}
	return files
}

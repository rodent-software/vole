package web

// The Files tab is the review counterpart of the code browser: a tree of the
// files this change touches beside the diff for the selected file. The change
// conversation stays on its own page, so neither surface has to share width
// with the other.
//
// The inline review comment lives here too: its composer opens beneath a diff
// line, and the anchor it carries is what ties a comment to the code the reviewer
// was looking at.

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// diffFilePath is the path a changed file is known by in a changed-file tree.
// Deleted files only have their old path; everything else uses the new one.
func diffFilePath(f diffFile) string {
	if f.NewPath != "" {
		return f.NewPath
	}
	return f.OldPath
}

// reviewFileStatus is the one-letter mark shown beside a file in the tree.
func reviewFileStatus(f diffFile) string {
	switch {
	case f.OldPath == "":
		return "A"
	case f.NewPath == "":
		return "D"
	case f.OldPath != f.NewPath:
		return "R"
	default:
		return "M"
	}
}

// reviewFileMarker is the review state of one changed file for the tree:
// open and resolved findings, outdated anchored comments and the total number
// of anchored comments on the file.
type reviewFileMarker struct {
	Open     int
	Resolved int
	Outdated int
	Comments int
}

// reviewFileMarkers folds the review comments into per-file tree markers. A
// comment on the old side of a rename still marks the file under its new path,
// because that is the row the Files tree shows.
func reviewFileMarkers(files []diffFile, comments []commentView) map[string]reviewFileMarker {
	byPath := make(map[string]string, len(files)*2)
	for _, f := range files {
		key := diffFilePath(f)
		if key == "" {
			continue
		}
		if f.OldPath != "" {
			byPath[f.OldPath] = key
		}
		if f.NewPath != "" {
			byPath[f.NewPath] = key
		}
	}
	marks := make(map[string]reviewFileMarker)
	for _, c := range comments {
		if c.Anchor == nil || c.Deleted {
			continue
		}
		key, ok := byPath[c.Anchor.Path]
		if !ok {
			continue
		}
		m := marks[key]
		m.Comments++
		if !c.Current {
			m.Outdated++
		}
		if c.Finding {
			if c.Resolved {
				m.Resolved++
			} else {
				m.Open++
			}
		}
		marks[key] = m
	}
	return marks
}

// buildReviewTree folds the changed paths into the same nested shape the code
// browser uses. Only changed files are present, so the tree stays an index of
// the review rather than a second copy of the repository.
//
// Every directory starts open. The tree is an index of what the change touches, and
// a reviewer looking for a file should not have to unfold each folder to find out
// whether something is in it; a folder can still be collapsed by hand, and the tree
// opens the way back to the selected file when a link moves it.
func buildReviewTree(files []diffFile, active string) []*treeNode {
	return buildReviewTreeMarked(files, active, nil)
}

// buildReviewTreeMarked is buildReviewTree with the per-file review comment
// markers attached. The commit view and the plain builder pass no markers.
func buildReviewTreeMarked(files []diffFile, active string, marks map[string]reviewFileMarker) []*treeNode {
	root := &treeNode{Type: "tree"}
	for _, f := range files {
		path := diffFilePath(f)
		if path == "" {
			continue
		}
		mark := marks[path]
		parts := strings.Split(path, "/")
		cur := root
		for i, part := range parts {
			nodePath := strings.Join(parts[:i+1], "/")
			last := i == len(parts)-1
			if last {
				cur.Children = append(cur.Children, &treeNode{
					Name: part, Path: nodePath, Type: "blob",
					Status: reviewFileStatus(f), Active: nodePath == active,
					ReviewOpen: mark.Open, ReviewResolved: mark.Resolved,
					ReviewOutdated: mark.Outdated, ReviewComments: mark.Comments,
				})
				continue
			}
			var next *treeNode
			for _, child := range cur.Children {
				if child.Type == "tree" && child.Name == part {
					next = child
					break
				}
			}
			if next == nil {
				next = &treeNode{Name: part, Path: nodePath, Type: "tree", Open: true}
				cur.Children = append(cur.Children, next)
			}
			cur = next
		}
	}
	sortTree(root)
	return root.Children
}

// orderReviewFiles returns files in the same depth-first order the changed-file
// tree renders them: directories before files at each level, case-insensitive
// names, matching sortTree. Previous/Next and the position counter use this so
// they agree with the rows reviewers see.
func orderReviewFiles(files []diffFile, tree []*treeNode) []diffFile {
	byPath := make(map[string][]diffFile, len(files))
	for _, f := range files {
		path := diffFilePath(f)
		byPath[path] = append(byPath[path], f)
	}
	ordered := make([]diffFile, 0, len(files))
	var walk func([]*treeNode)
	walk = func(nodes []*treeNode) {
		for _, n := range nodes {
			if n.Type == "tree" {
				walk(n.Children)
				continue
			}
			if rows := byPath[n.Path]; len(rows) > 0 {
				ordered = append(ordered, rows...)
				delete(byPath, n.Path)
			}
		}
	}
	walk(tree)
	// A file with no path is not in the tree; keep it in navigation anyway rather
	// than silently shrinking the total.
	for _, f := range files {
		path := diffFilePath(f)
		if rows := byPath[path]; len(rows) > 0 {
			ordered = append(ordered, rows...)
			delete(byPath, path)
		}
	}
	return ordered
}

// reviewFileDiff reads the patch of the one file the pane shows, and only that
// file's. Reading every file's hunks to display one is what made a broad change
// expensive, and cutting the result to fit is what hid the files that came after
// the cut.
func reviewFileDiff(g *git.Repo, change reviewChange, f diffFile) ([]diffFile, error) {
	if len(f.pathspec()) == 0 {
		return []diffFile{f}, nil
	}
	patch, err := g.DiffPaths(change.From, change.To, f.pathspec())
	if err != nil {
		return nil, err
	}
	for _, p := range parseDiff(patch) {
		if diffFilePath(p) == diffFilePath(f) {
			return []diffFile{p}, nil
		}
	}
	// A file git prints no patch for (a mode change, for instance) still belongs
	// in the pane: the tree lists it, so the pane cannot pretend it is not there.
	return []diffFile{f}, nil
}

// reviewMainView is what the Files pane renders, both as the full page's main
// column and as the HTMX fragment a tree click swaps in.
type reviewMainView struct {
	Name           string
	Request        *metadata.Request
	Path           string
	Files          []diffFile
	Added          int
	Removed        int
	Coverage       *changedCoverageView
	AlreadyMerged  bool
	LineCommentURL string
	Nav            reviewNavView
}

// reviewNavView is the Files tab progress and previous/next controls. Viewed
// state is browser-local, so the server supplies the key scope and the file
// order; app.js reads and writes the marks under that key.
type reviewNavView struct {
	Position  int
	Total     int
	PrevURL   string
	PrevPath  string
	NextURL   string
	NextPath  string
	ViewedKey string
}

type requestFilesView struct {
	requestSidebarView
	Tab       string
	FileCount int
	Tree      []*treeNode
	Main      reviewMainView
}

// RequestFiles serves the Files tab for one change. /files opens the first
// changed file; /files/<path> deep-links one file, and tree clicks fetch only
// the diff pane over HTMX.
func (w *Web) RequestFiles(rw http.ResponseWriter, r *http.Request) {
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
	comments := w.requestReviewComments(m, req)
	marks := reviewFileMarkers(change.Files, comments)
	files := orderReviewFiles(change.Files, buildReviewTreeMarked(change.Files, "", marks))

	selected := r.PathValue("path")
	if selected == "" && len(files) > 0 {
		selected = diffFilePath(files[0])
	}
	var chosen *diffFile
	for i := range files {
		if diffFilePath(files[i]) == selected {
			chosen = &files[i]
			break
		}
	}
	if selected != "" && chosen == nil {
		w.notFound(rw, r)
		return
	}

	active := ""
	if chosen != nil {
		active = diffFilePath(*chosen)
	}
	main := reviewMainView{
		Name:           m.Name,
		Request:        req,
		Path:           active,
		AlreadyMerged:  change.Merged,
		LineCommentURL: "/" + m.Name + "/changes/" + req.ID,
	}
	fileURL := func(f diffFile) string {
		return "/" + m.Name + "/changes/" + req.ID + "/files/" + pathURL(diffFilePath(f))
	}
	main.Nav = reviewNavView{
		Total:     len(files),
		ViewedKey: "vole-viewed:" + m.Name + ":" + req.ID + ":" + w.accountName(r) + ":" + req.Head,
	}
	if chosen != nil {
		idx := 0
		for i := range files {
			if diffFilePath(files[i]) == active {
				idx = i
				break
			}
		}
		main.Nav.Position = idx + 1
		if idx > 0 {
			prev := files[idx-1]
			main.Nav.PrevPath = diffFilePath(prev)
			main.Nav.PrevURL = fileURL(prev)
		}
		if idx+1 < len(files) {
			next := files[idx+1]
			main.Nav.NextPath = diffFilePath(next)
			main.Nav.NextURL = fileURL(next)
		}
	}
	if chosen != nil {
		main.Files, err = reviewFileDiff(m.Git(), change, *chosen)
		if err != nil {
			w.serverError(rw, r, "cannot read that change: "+err.Error())
			return
		}
		// Only a picture or a model needs the commits behind the range; resolving
		// them costs a merge-base call the rest of the Files tab does not owe.
		if diffHasMedia(main.Files) {
			oldRef, newRef := change.sides(m.Git())
			withDiffMedia(m.Name, oldRef, newRef, main.Files)
		}
		threads := w.reviewFileThreads(r, m, req, active, comments)
		attachRequestComments(main.Files, threads)
		main.Added, main.Removed = diffSummary(main.Files)
		if reports := w.coverageForCommit(m.Name, req.Head); len(reports) > 0 {
			cov := annotateDiffCoverage(main.Files, reports)
			if cov.Added > 0 {
				main.Coverage = &cov
			}
		}
	}
	if htmxRequest(r) {
		w.render(rw, "review_main", main, 0)
		return
	}
	w.render(rw, "request_files", requestFilesView{
		requestSidebarView: w.requestSidebar(r, m, req, "changes", ""),
		Tab:                "files",
		FileCount:          len(files),
		Tree:               buildReviewTreeMarked(files, active, marks),
		Main:               main,
	}, 0)
}

type commentTarget struct {
	Path string
	Line int
	Side string
}

// requestInlineCommentView is the row-shaped composer inserted under a diff
// line. It carries the anchor in hidden fields so the posted comment lands on
// the same line the reviewer clicked.
type requestInlineCommentView struct {
	Page
	Name    string
	Request *metadata.Request
	Target  *commentTarget
}

func commentTargetFromQuery(r *http.Request) *commentTarget {
	q := r.URL.Query()
	path := strings.TrimSpace(q.Get("path"))
	side := strings.TrimSpace(q.Get("side"))
	if side == "" {
		side = "new"
	}
	line, _ := strconv.Atoi(q.Get("line"))
	if path == "" || line <= 0 || (side != "new" && side != "old") || !safePath(path) {
		return nil
	}
	return &commentTarget{Path: path, Line: line, Side: side}
}

// RequestCommentForm returns the inline composer for one diff line. The link in
// the diff is a normal request fallback; with HTMX the row is inserted directly
// beneath the line instead of sending the reviewer to the bottom of the page.
func (w *Web) RequestCommentForm(rw http.ResponseWriter, r *http.Request) {
	pr, ok := w.requireHTMLUser(rw, r)
	if !ok {
		return
	}
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	acl, err := m.ACL()
	if err != nil || !acl.CanDiscuss(pr.account.Name) {
		http.Error(rw, "you do not have permission to comment here", http.StatusForbidden)
		return
	}
	req, err := w.requestAt(memoOf(r), m, r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	target := commentTargetFromQuery(r)
	if target == nil {
		http.Error(rw, "choose a line to comment on", http.StatusBadRequest)
		return
	}
	if _, err := w.commentAnchor(m, req, target.Path, target.Line, target.Side); err != nil {
		http.Error(rw, err.Error(), http.StatusBadRequest)
		return
	}
	w.render(rw, "request_inline_comment", requestInlineCommentView{
		Page: w.page(r, ""), Name: m.Name, Request: req, Target: target,
	}, 0)
}

// commentAnchor resolves a line anchor against the content the reviewer saw.
// The blob is what later answers "has this comment gone stale?"; storing only a
// path and line would make the comment slide to whatever now occupies that line.
func (w *Web) commentAnchor(m *repo.Meta, req *metadata.Request, path string, line int, side string) (*metadata.Anchor, error) {
	if !safePath(path) {
		return nil, fmt.Errorf("invalid anchor path")
	}
	if line <= 0 {
		return nil, fmt.Errorf("invalid anchor line")
	}
	commit := req.Head
	if side == "old" {
		baseTip, err := m.Git().RevParse("refs/heads/" + req.Base)
		if err != nil || baseTip == "" {
			return nil, fmt.Errorf("the base branch is not available")
		}
		mergeBase, err := m.Git().MergeBase(baseTip, req.Head)
		if err != nil || mergeBase == "" {
			return nil, fmt.Errorf("cannot find the merge base for this change")
		}
		commit = mergeBase
	} else if side != "new" {
		return nil, fmt.Errorf("anchor side must be new or old")
	}
	if commit == "" {
		return nil, fmt.Errorf("this change has no head commit to comment on")
	}
	blob, err := m.Git().RevParseAny(commit + ":" + path)
	if err != nil || blob == "" {
		return nil, fmt.Errorf("that file is not part of this change")
	}
	return &metadata.Anchor{Path: path, Line: line, Side: side, Blob: blob}, nil
}

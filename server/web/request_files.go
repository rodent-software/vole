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

	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// reviewFilePath is the path a changed file is known by in the review tree.
// Deleted files only have their old path; everything else uses the new one.
func reviewFilePath(f diffFile) string {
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

// buildReviewTree folds the changed paths into the same nested shape the code
// browser uses. Only changed files are present, so the tree stays an index of
// the review rather than a second copy of the repository.
//
// Every directory starts open. The tree is an index of what the change touches, and
// a reviewer looking for a file should not have to unfold each folder to find out
// whether something is in it; a folder can still be collapsed by hand, and the tree
// opens the way back to the selected file when a link moves it.
func buildReviewTree(files []diffFile, active string) []*treeNode {
	root := &treeNode{Type: "tree"}
	for _, f := range files {
		path := reviewFilePath(f)
		if path == "" {
			continue
		}
		parts := strings.Split(path, "/")
		cur := root
		for i, part := range parts {
			nodePath := strings.Join(parts[:i+1], "/")
			last := i == len(parts)-1
			if last {
				cur.Children = append(cur.Children, &treeNode{
					Name: part, Path: nodePath, Type: "blob",
					Status: reviewFileStatus(f), Active: nodePath == active,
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

// reviewMainView is what the Files pane renders, both as the full page's main
// column and as the HTMX fragment a tree click swaps in.
type reviewMainView struct {
	Name           string
	Request        *metadata.Request
	Path           string
	Files          []diffFile
	Added          int
	Removed        int
	Truncated      bool
	AlreadyMerged  bool
	LineCommentURL string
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
	req, err := metadata.GetRequest(m.Git(), r.PathValue("id"))
	if err != nil {
		w.notFound(rw, r)
		return
	}
	files, truncated, alreadyMerged := w.requestDiff(m, req)
	comments := w.requestComments(m, req)
	attachRequestComments(files, comments)

	selected := r.PathValue("path")
	if selected == "" && len(files) > 0 {
		selected = reviewFilePath(files[0])
	}
	var chosen *diffFile
	for i := range files {
		if reviewFilePath(files[i]) == selected {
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
		active = reviewFilePath(*chosen)
	}
	main := reviewMainView{
		Name:           m.Name,
		Request:        req,
		Path:           active,
		Truncated:      truncated,
		AlreadyMerged:  alreadyMerged,
		LineCommentURL: "/r/" + m.Name + "/requests/" + req.ID,
	}
	if chosen != nil {
		main.Files = []diffFile{*chosen}
		main.Added = chosen.Added
		main.Removed = chosen.Removed
	}
	if htmxRequest(r) {
		w.render(rw, "review_main", main, 0)
		return
	}
	w.render(rw, "request_files", requestFilesView{
		requestSidebarView: w.requestSidebar(r, m, req, m.Name+" · "+req.Title+" · changes", ""),
		Tab:                "files",
		FileCount:          len(files),
		Tree:               buildReviewTree(files, active),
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
	req, err := metadata.GetRequest(m.Git(), r.PathValue("id"))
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

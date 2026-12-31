package web

import (
	"net/url"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
)

// maxTreeFiles bounds the server-rendered file tree. A repository larger than
// this still browses, but the tree shows the first slice rather than turning a
// page load into a very large DOM.
const maxTreeFiles = 4000

// treeNode is one directory or file in the code browser's left column. Path is
// always repository-relative; Open and Active are resolved against the file the
// main pane is showing so a deep link arrives with its ancestors expanded.
type treeNode struct {
	Name     string
	Path     string
	Type     string
	Children []*treeNode
	Open     bool
	Active   bool
	// Status is A, M, D or R on review-tree file rows. The code browser leaves
	// it empty.
	Status string
	// Review comment markers on changed-file rows. ReviewOpen and ReviewResolved
	// count top-level review threads, ReviewOutdated counts anchored comments
	// whose blob has moved on, and ReviewComments counts every anchored comment
	// on the file. The code browser and commit view leave them zero.
	ReviewOpen     int
	ReviewResolved int
	ReviewOutdated int
	ReviewComments int
}

// treeView is the context passed to the recursive tree template. Templates
// cannot build a struct literal, so this carries the repository, the ref and the
// change down the recursion.
//
// One context serves every tree because they are the same widget: the code
// browser leaves Review and Commit empty, a change's Files tab names the request,
// and a commit page names the commit. That field is all the difference between
// "open this blob" and "open this changed file".
type treeView struct {
	Name   string
	Ref    string
	Review string
	Commit string
	Nodes  []*treeNode
}

func treeContext(name, ref, review string, nodes []*treeNode) treeView {
	return treeView{Name: name, Ref: ref, Review: review, Nodes: nodes}
}

// commitTreeContext is the tree of the files one commit touched. A row opens that
// file's diff in the commit's own pane rather than a blob at the commit.
func commitTreeContext(name, commit string, nodes []*treeNode) treeView {
	return treeView{Name: name, Commit: commit, Nodes: nodes}
}

// Branch re-roots the same tree one level down. The recursive template passes its
// own context back so a child row keeps the repository and the change it belongs
// to instead of rebuilding them from a subset of the fields.
func (t treeView) Branch(nodes []*treeNode) treeView {
	t.Nodes = nodes
	return t
}

// Diff reports whether the rows are changed files rather than repository blobs: a
// review or a commit opens a diff pane and marks each row with its change status.
func (t treeView) Diff() bool { return t.Review != "" || t.Commit != "" }

// Href is where a row points: a blob at this ref, the file's diff inside the
// change whose id is Review, or the file's diff inside a commit. The tree and the
// pane it swaps share it so a link and its hx-get can never disagree.
func (t treeView) Href(path string) string {
	switch {
	case t.Review != "":
		return "/" + t.Name + "/changes/" + t.Review + "/files/" + pathURL(path)
	case t.Commit != "":
		return "/" + t.Name + "/commit/" + t.Commit + "/" + pathURL(path)
	}
	return "/" + t.Name + "/blob/" + url.PathEscape(t.Ref) + "/" + pathURL(path)
}

// buildFileTree flattens the repository's blobs and folds them back into the
// nested shape a file browser needs. Git has no empty directories to show.
func buildFileTree(g *git.Repo, commit, active string) ([]*treeNode, bool) {
	entries, err := g.LsTreeR(commit)
	if err != nil {
		return nil, false
	}
	truncated := false
	if len(entries) > maxTreeFiles {
		entries = entries[:maxTreeFiles]
		truncated = true
	}
	root := &treeNode{Type: "tree"}
	for _, e := range entries {
		if e.Type != "blob" {
			continue
		}
		parts := strings.Split(e.Name, "/")
		cur := root
		for i, part := range parts {
			path := strings.Join(parts[:i+1], "/")
			last := i == len(parts)-1
			if last {
				cur.Children = append(cur.Children, &treeNode{
					Name: part, Path: path, Type: "blob", Active: path == active,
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
				next = &treeNode{Name: part, Path: path, Type: "tree"}
				cur.Children = append(cur.Children, next)
			}
			if active == path || strings.HasPrefix(active, path+"/") {
				next.Open = true
			}
			if active == path {
				next.Active = true
				next.Open = true
			}
			cur = next
		}
	}
	sortTree(root)
	return root.Children, truncated
}

// sortEntries puts directories before files, then names in the same order the
// tree uses, so the branch root and the tree read alike.
func sortEntries(entries []git.Entry) {
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.Type != b.Type {
			return a.Type == "tree"
		}
		an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if an != bn {
			return an < bn
		}
		return a.Name < b.Name
	})
}

func sortTree(n *treeNode) {
	sort.Slice(n.Children, func(i, j int) bool {
		a, b := n.Children[i], n.Children[j]
		if a.Type != b.Type {
			return a.Type == "tree"
		}
		an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if an != bn {
			return an < bn
		}
		return a.Name < b.Name
	})
	for _, child := range n.Children {
		if child.Type == "tree" {
			sortTree(child)
		}
	}
}

// pathURL escapes each segment of a repository path while keeping the slashes
// that make it a path. url.PathEscape alone would encode the separators.
func pathURL(p string) string {
	if p == "" {
		return ""
	}
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// joinPath appends a directory entry to the current path.
func joinPath(base, name string) string {
	if base == "" {
		return name
	}
	return base + "/" + name
}

// parentPath returns the directory above p, or "" when p is already at the root.
func parentPath(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return ""
	}
	return p[:i]
}

package web

import (
	"net/url"
	"sort"
	"strings"

	"github.com/rodent-software/vole/core/git"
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
}

// treeView is the context passed to the recursive tree template. Templates
// cannot build a struct literal, so this carries the repository, the ref and the
// change down the recursion.
//
// One context serves both trees because they are the same widget: the code
// browser writes Review empty, and a change's Files tab names the request, which
// is all the difference between "open this blob" and "open this changed file".
type treeView struct {
	Name   string
	Ref    string
	Review string
	Nodes  []*treeNode
}

func treeContext(name, ref, review string, nodes []*treeNode) treeView {
	return treeView{Name: name, Ref: ref, Review: review, Nodes: nodes}
}

// treeHref is where a row points: a blob at this ref, or the file's diff inside
// the change whose id is Review. The tree and the pane it swaps share it so a
// link and its hx-get can never disagree.
func treeHref(name, ref, review, path string) string {
	if review != "" {
		return "/r/" + name + "/requests/" + review + "/files/" + pathURL(path)
	}
	return "/r/" + name + "/blob/" + url.PathEscape(ref) + "/" + pathURL(path)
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

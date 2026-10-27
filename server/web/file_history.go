package web

// File history and blame are the two answers a blob page cannot give: how this
// path changed over time, and which commit last touched each line.

import (
	"net/http"

	"github.com/rodent-software/vole/core/git"
)

func (w *Web) FileHistory(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref, path := r.PathValue("ref"), r.PathValue("path")
	if !safePath(path) {
		w.notFound(rw, r)
		return
	}
	release, ok := w.gitSlot(rw, r)
	if !ok {
		return
	}
	defer release()
	g, cancel := gitRepo(r, m)
	defer cancel()
	commit, _ := g.RevParse(ref)
	if commit == "" {
		w.notFound(rw, r)
		return
	}
	kind, err := g.ObjectType(commit + ":" + path)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	commits, err := g.LogPath(commit, path, 100, kind == "blob")
	if err != nil {
		w.serverError(rw, r, "cannot read file history: "+err.Error())
		return
	}
	w.render(rw, "file_history", struct {
		Page
		Name    string
		Ref     string
		Path    string
		Commit  string
		Commits []git.Commit
		IsBlob  bool
	}{
		Page: w.page(r, m.Name+" · history · "+path), Name: m.Name, Ref: ref,
		Path: path, Commit: commit, Commits: commits, IsBlob: kind == "blob",
	}, 0)
}

type blameBlock struct {
	SHA    string
	Author string
	When   int64
	Lines  []git.BlameLine
}

func (w *Web) Blame(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref, path := r.PathValue("ref"), r.PathValue("path")
	if !safePath(path) {
		w.notFound(rw, r)
		return
	}
	release, ok := w.gitSlot(rw, r)
	if !ok {
		return
	}
	defer release()
	g, cancel := gitRepo(r, m)
	defer cancel()
	commit, _ := g.RevParse(ref)
	if commit == "" {
		w.notFound(rw, r)
		return
	}
	if kind, err := g.ObjectType(commit + ":" + path); err != nil || kind != "blob" {
		w.notFound(rw, r)
		return
	}
	lines, truncated, err := g.Blame(commit, path, 1<<20)
	if err != nil {
		w.serverError(rw, r, "cannot blame that file: "+err.Error())
		return
	}
	var blocks []blameBlock
	for _, line := range lines {
		if len(blocks) == 0 || blocks[len(blocks)-1].SHA != line.SHA {
			blocks = append(blocks, blameBlock{SHA: line.SHA, Author: line.Author, When: line.When})
		}
		last := &blocks[len(blocks)-1]
		last.Lines = append(last.Lines, line)
	}
	w.render(rw, "blame", struct {
		Page
		Name      string
		Ref       string
		Path      string
		Commit    string
		Blocks    []blameBlock
		Lines     int
		Truncated bool
	}{
		Page: w.page(r, m.Name+" · blame · "+path), Name: m.Name, Ref: ref,
		Path: path, Commit: commit, Blocks: blocks, Lines: len(lines), Truncated: truncated,
	}, 0)
}

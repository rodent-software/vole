package web

// The code browser: a persistent file tree beside the file, directory or README
// it has open, plus the commit history for a ref. Only the main pane is replaced
// on navigation; the tree, branch list and latest commit belong to the full page.
//
// The repository overview (overview.go) is the page that summarises a repository;
// this is the page that reads it.

import (
	"fmt"
	"html/template"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/repo"
)

const maxInlineBytes = 1 << 20

// codeView is the data shared by the full code page and the HTMX fragment that
// replaces its main pane. Fields under the blob section are only populated for
// blob views; the tree and shell fields are only populated for full pages.
type codeView struct {
	Page
	Name          string
	Ref           string
	Commit        string
	CloneURL      string
	SSHURL        string
	Site          string
	Count         int
	Branches      []string
	Latest        []git.Commit
	Tree          []*treeNode
	TreeTruncated bool

	Mode    string
	Path    string
	Parent  string
	Crumbs  []crumb
	Entries []git.Entry

	Readme     template.HTML
	ReadmeName string

	Content    string
	Markdown   template.HTML
	Binary     bool
	Truncated  bool
	LineCut    bool
	Lines      []string
	Highlight  template.HTML
	Size       int64
	IsMarkdown bool
	Preview    bool
}

// Code is the file browser: a persistent tree beside the file it has open. The
// repository overview (Overview) is the page that summarises the repository.
func (w *Web) Code(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref := r.URL.Query().Get("ref")
	if ref == "" {
		ref = m.DefaultBranch
	}
	g := m.Git()
	commit, _ := g.RevParse(ref)
	var readme template.HTML
	readmeName := ""
	if commit != "" {
		readme, readmeName = w.readmeAt(m, ref, commit)
	}
	// The README is what the main pane opens with, so it is also the tree row
	// that should look current when no file has been selected yet.
	full := !htmxRequest(r)
	view := w.codeShell(r, m, ref, commit, readmeName, full)
	view.Mode = "overview"
	if commit != "" {
		view.Entries, _ = g.LsTree(commit)
		sortEntries(view.Entries)
		view.Readme, view.ReadmeName = readme, readmeName
		if readmeName != "" {
			view.Path = readmeName
			view.Crumbs = crumbs(readmeName)
		}
	}
	if !full {
		w.render(rw, "code_main", view, 0)
		return
	}
	w.render(rw, "code", view, 0)
}

// codeShell gathers everything the full code page keeps outside the main pane:
// the branch list, the file tree, the latest commit, and contributor-branch
// state. HTMX fragment requests skip the work they will not render.
func (w *Web) codeShell(r *http.Request, m *repo.Meta, ref, commit, active string, full bool) codeView {
	g := m.Git()
	v := codeView{
		Page:     w.page(r, m.Name+" · code"),
		Name:     m.Name,
		Ref:      ref,
		Commit:   commit,
		CloneURL: cloneURL(r, m.Name),
		SSHURL:   sshURL(w.Cfg.SSHAddr, m.Name),
	}
	if w.Cfg.PagesDomain != "" {
		v.Site = "http://" + m.Name + "." + w.Cfg.PagesDomain
	}
	if !full {
		return v
	}
	if commit != "" {
		v.Latest, _ = g.Log(commit, 1)
		v.Count, _ = g.CountCommits(commit)
		v.Tree, v.TreeTruncated = buildFileTree(g, commit, active)
	}
	branches, _ := g.ListRefs("refs/heads/")
	names := make([]string, 0, len(branches))
	for k := range branches {
		names = append(names, strings.TrimPrefix(k, "refs/heads/"))
	}
	sort.Strings(names)
	v.Branches = names
	return v
}

func (w *Web) Tree(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref, p := r.PathValue("ref"), r.PathValue("path")
	if !safePath(p) {
		http.Error(rw, "invalid path", http.StatusBadRequest)
		return
	}
	g := m.Git()
	commit, _ := g.RevParse(ref)
	if commit == "" {
		w.notFound(rw, r)
		return
	}
	treeish := commit
	if p != "" {
		treeish = commit + ":" + p
	}
	entries, err := g.LsTree(treeish)
	if err != nil {
		http.Error(rw, "not a directory", http.StatusBadRequest)
		return
	}
	sortEntries(entries)
	full := !htmxRequest(r)
	view := w.codeShell(r, m, ref, commit, p, full)
	view.Mode = "tree"
	view.Path = p
	view.Parent = parentPath(p)
	view.Entries = entries
	view.Crumbs = crumbs(p)
	if !full {
		w.render(rw, "code_main", view, 0)
		return
	}
	view.Page = w.page(r, m.Name+" · "+ref)
	w.render(rw, "code", view, 0)
}

func (w *Web) Blob(rw http.ResponseWriter, r *http.Request) { w.blob(rw, r, false) }

func (w *Web) Raw(rw http.ResponseWriter, r *http.Request) { w.blob(rw, r, true) }

func (w *Web) blob(rw http.ResponseWriter, r *http.Request, raw bool) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref, p := r.PathValue("ref"), r.PathValue("path")
	if !safePath(p) {
		http.Error(rw, "invalid path", http.StatusBadRequest)
		return
	}
	g := m.Git()
	commit, _ := g.RevParse(ref)
	if commit == "" {
		w.notFound(rw, r)
		return
	}
	stream, err := g.OpenBlobAt(commit, p)
	if err != nil {
		w.notFound(rw, r)
		return
	}
	defer stream.Close()
	if raw {
		// The download is the one place that should carry every byte, so it is
		// streamed rather than read and written: a 100 MiB asset costs one copy
		// buffer per request, not 100 MiB of heap.
		h := rw.Header()
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("Content-Length", strconv.FormatInt(stream.Size, 10))
		if _, err := io.Copy(rw, stream); err != nil {
			// The client hung up mid-download; headers are already out.
			w.Logger("raw %s %s: %v", m.Name, p, err)
		}
		return
	}
	// Everything the page shows is a preview: the tree, the line numbers and the
	// highlighter are all bounded, so there is no reason to hold the whole file.
	data, truncated, err := stream.ReadPrefix(maxInlineBytes)
	if err != nil {
		w.serverError(rw, r, "cannot read "+p+": "+err.Error())
		return
	}
	content := string(data)
	binary := !utf8.Valid(data)
	// A table row per line is pleasant to read and cheap for a source file, but a
	// million blank lines would be neither. Past the cap the page falls back to a
	// preformatted block.
	const maxNumberedLines = 5000
	lines := strings.Split(content, "\n")
	lineCut := false
	if len(lines) > maxNumberedLines {
		lines = lines[:maxNumberedLines]
		lineCut = true
	}
	// Highlight the same bytes the table would show. A language we cannot name
	// stays plain, which is better than guessing wrong about its grammar.
	var highlighted template.HTML
	if !binary {
		highlighted = highlightCode(p, strings.Join(lines, "\n"))
	}
	markdown := !binary && isMarkdown(p)
	// A markdown file opens as source like any other file. Rendering it is an
	// explicit choice, so the code browser never hides the bytes by default.
	preview := markdown && !truncated && r.URL.Query().Get("preview") == "1"
	var rendered template.HTML
	if preview {
		// The document knows where it lives, so a relative link in it can be
		// resolved against its directory instead of the URL it is being read at.
		rendered = w.renderTreeMarkdown(treeDoc{Repo: m.Name, Ref: ref, Path: p}, content)
	}
	full := !htmxRequest(r)
	view := w.codeShell(r, m, ref, commit, p, full)
	view.Mode = "blob"
	view.Path = p
	view.Parent = parentPath(p)
	view.Crumbs = crumbs(p)
	view.Content = content
	view.Markdown = rendered
	view.Binary = binary
	view.Truncated = truncated
	view.LineCut = lineCut
	view.Lines = lines
	view.Highlight = highlighted
	view.Size = stream.Size
	view.IsMarkdown = markdown
	view.Preview = preview
	if !full {
		w.render(rw, "code_main", view, 0)
		return
	}
	view.Page = w.page(r, m.Name+" · "+p)
	w.render(rw, "code", view, 0)
}

func (w *Web) Commits(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref := r.PathValue("ref")
	g := m.Git()
	commit, _ := g.RevParse(ref)
	if commit == "" {
		w.notFound(rw, r)
		return
	}
	commits, err := g.Log(commit, 100)
	if err != nil {
		w.serverError(rw, r, "cannot read commit history: "+err.Error())
		return
	}
	w.render(rw, "commits", struct {
		Page
		Name    string
		Ref     string
		Commits []git.Commit
	}{w.page(r, m.Name+" · history"), m.Name, ref, commits}, 0)
}

// cloneBase is the read-only HTTP transport root for this instance, as the
// browser reached it. It is what the landing page shows an anonymous visitor
// who wants to clone without an account.
func cloneBase(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		scheme = p
	}
	return fmt.Sprintf("%s://%s/git/", scheme, r.Host)
}

func cloneURL(r *http.Request, name string) string {
	return cloneBase(r) + name + ".git"
}

func sshURL(addr, name string) string {
	host, port, ok := strings.Cut(addr, ":")
	if !ok {
		host = addr
	}
	return fmt.Sprintf("ssh://git@%s/%s.git", netJoin(host, port), name)
}

func netJoin(host, port string) string {
	if port == "" || port == "22" {
		return host
	}
	return host + ":" + port
}

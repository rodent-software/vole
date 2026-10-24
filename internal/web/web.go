// Package web is Vole's read-only HTML surface.
//
// There is no login: everything the web serves already has to be readable by an
// anonymous principal, which is the same rule the HTTP git transport enforces.
// Repositories that are not public answer 404 rather than 403, so the web never
// confirms that a private repository exists.
package web

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/identity"
	"github.com/rodent-software/vole/internal/index"
	"github.com/rodent-software/vole/internal/lfs"
	"github.com/rodent-software/vole/internal/locks"
	"github.com/rodent-software/vole/internal/repo"
	"github.com/rodent-software/vole/internal/runs"
)

type Web struct {
	Repos  *repo.Store
	Index  *index.Store
	Ident  *identity.Store
	Runs   *runs.Store
	LFS    *lfs.Store
	Locks  *locks.Store
	Cfg    *config.Config
	Tmpl   *template.Template
	Logger func(format string, args ...any)

	// sem bounds compressed archive streams; see releases.go.
	sem chan struct{}
}

func New(repos *repo.Store, ix *index.Store, ident *identity.Store, rs *runs.Store, cfg *config.Config) (*Web, error) {
	t, err := template.New("vole").Funcs(template.FuncMap{
		"since": humanSince,
		"short": shortSHA,
		"esc":   url.PathEscape,
		"bytes": humanBytes,
	}).Parse(templates)
	if err != nil {
		return nil, err
	}
	w := &Web{Repos: repos, Index: ix, Ident: ident, Runs: rs, Cfg: cfg, Tmpl: t,
		sem: make(chan struct{}, archiveConc)}
	w.Logger = func(string, ...any) {}
	return w, nil
}

// Page is embedded by every view. Exported so html/template can promote its
// fields; an unexported embedded type is not reachable from a template.
type Page struct {
	Title string
	Error string
}

// public reports whether the repository may be served to an anonymous reader.
func (w *Web) public(m *repo.Meta) bool {
	a, err := m.ACL()
	if err != nil {
		return false
	}
	return a.Can("", acl.Read)
}

func (w *Web) render(rw http.ResponseWriter, name string, data any, status int) {
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status != 0 {
		rw.WriteHeader(status)
	}
	if err := w.Tmpl.ExecuteTemplate(rw, name, data); err != nil {
		w.Logger("render %s: %v", name, err)
	}
}

func (w *Web) base(title string) Page { return Page{Title: title} }

// ---------- handlers ----------

func (w *Web) IndexPage(rw http.ResponseWriter, r *http.Request) {
	entries, err := w.Index.List()
	if err != nil {
		http.Error(rw, "index unavailable: "+err.Error(), 500)
		return
	}
	var visible []index.Entry
	for _, e := range entries {
		m, err := w.Repos.Open(e.Name)
		if err != nil {
			continue
		}
		if w.public(m) {
			visible = append(visible, e)
		}
	}
	w.render(rw, "index", struct {
		Page
		Repos []index.Entry
	}{w.base("Repositories"), visible}, 0)
}

// open resolves a repository for an anonymous reader, answering 404 when it is
// missing or not public.
func (w *Web) open(rw http.ResponseWriter, r *http.Request) (*repo.Meta, bool) {
	m, err := w.Repos.Open(r.PathValue("name"))
	if err != nil || !w.public(m) {
		http.NotFound(rw, r)
		return nil, false
	}
	return m, true
}

func (w *Web) Repo(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	g := m.Git()
	ref := r.URL.Query().Get("ref")
	if ref == "" {
		ref = m.DefaultBranch
	}
	commit, _ := g.RevParse(ref)
	var entries []gitx.Entry
	var commits []gitx.Commit
	count := 0
	if commit != "" {
		entries, _ = g.LsTree(commit)
		commits, _ = g.Log(commit, 10)
		count, _ = g.CountCommits(commit)
	}
	issueCount := 0
	if err := w.Index.EnsureIssues(m); err == nil {
		issueCount, _ = w.Index.IssueCount(m.ID)
	}
	// Locks are worth a count on the front page: a held lock is the reason somebody's
	// push was refused, and it is the last place they would think to look.
	lockCount := 0
	if w.Locks != nil {
		if held, err := w.Locks.Paths(m.ID); err == nil {
			lockCount = len(held)
		}
	}
	var recentRuns []*runs.Run
	if w.Runs != nil {
		recentRuns, _ = w.Runs.Recent(m.Name, 8)
	}
	// A repository's README is the front page of most projects; showing the file
	// list without it makes the repo page look like a directory listing.
	var readme template.HTML
	if commit != "" {
		for _, name := range []string{"README.md", "readme.md", "Readme.md", "README.markdown"} {
			if data, err := g.BlobAt(commit, name); err == nil {
				readme = w.renderMarkdown(m.Name, string(data))
				break
			}
		}
	}
	// A site is a branch, so the page can link to it whether or not the branch
	// exists yet: pushing it makes the link true, and until then it 404s.
	site := ""
	if w.Cfg.PagesDomain != "" {
		site = "http://" + m.Name + "." + w.Cfg.PagesDomain
	}
	// A release is an annotated tag, so the count comes from the tag list rather
	// than from anything the web has to maintain.
	releaseCount := 0
	if tags, err := g.Tags(); err == nil {
		for _, t := range tags {
			if t.Annotated {
				releaseCount++
			}
		}
	}
	branches, _ := g.ListRefs("refs/heads/")
	names := make([]string, 0, len(branches))
	for k := range branches {
		names = append(names, strings.TrimPrefix(k, "refs/heads/"))
	}
	w.render(rw, "repo", struct {
		Page
		Name         string
		Description  string
		Ref          string
		CloneURL     string
		SSHURL       string
		Entries      []gitx.Entry
		Commits      []gitx.Commit
		Commit       string
		Count        int
		Branches     []string
		IssueCount   int
		ReleaseCount int
		LockCount    int
		Site         string
		Readme       template.HTML
		Runs         []*runs.Run
	}{
		Page:         w.base(m.Name),
		Name:         m.Name,
		Description:  m.Description,
		Ref:          ref,
		CloneURL:     cloneURL(r, m.Name),
		SSHURL:       sshURL(w.Cfg.SSHAddr, m.Name),
		Entries:      entries,
		Commits:      commits,
		Commit:       commit,
		Count:        count,
		Branches:     names,
		IssueCount:   issueCount,
		ReleaseCount: releaseCount,
		LockCount:    lockCount,
		Site:         site,
		Readme:       readme,
		Runs:         recentRuns,
	}, 0)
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
		http.NotFound(rw, r)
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
	w.render(rw, "tree", struct {
		Page
		Name    string
		Ref     string
		Path    string
		Entries []gitx.Entry
		Crumbs  []crumb
	}{w.base(m.Name + " · " + ref), m.Name, ref, p, entries, crumbs(p)}, 0)
}

func (w *Web) Blob(rw http.ResponseWriter, r *http.Request) { w.blob(rw, r, false) }

func (w *Web) Raw(rw http.ResponseWriter, r *http.Request) { w.blob(rw, r, true) }

const maxInlineBytes = 1 << 20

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
		http.NotFound(rw, r)
		return
	}
	data, err := g.BlobAt(commit, p)
	if err != nil {
		http.NotFound(rw, r)
		return
	}
	if raw {
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.Write(data)
		return
	}
	content := string(data)
	binary := !utf8.Valid(data)
	truncated := false
	if len(data) > maxInlineBytes {
		content = string(data[:maxInlineBytes])
		truncated = true
	}
	// Markdown is the one thing a reader expects to see rendered; everything else
	// is shown as bytes in a <pre>, which is what a source file is.
	var rendered template.HTML
	if !binary && !truncated && isMarkdown(p) {
		rendered = w.renderMarkdown(m.Name, content)
	}
	w.render(rw, "blob", struct {
		Page
		Name      string
		Ref       string
		Path      string
		Content   string
		Markdown  template.HTML
		Binary    bool
		Truncated bool
		Size      int64
		Crumbs    []crumb
	}{w.base(m.Name + " · " + p), m.Name, ref, p, content, rendered, binary, truncated, int64(len(data)), crumbs(p)}, 0)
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
		http.NotFound(rw, r)
		return
	}
	commits, err := g.Log(commit, 100)
	if err != nil {
		http.Error(rw, err.Error(), 500)
		return
	}
	w.render(rw, "commits", struct {
		Page
		Name    string
		Ref     string
		Commits []gitx.Commit
	}{w.base(m.Name + " · history"), m.Name, ref, commits}, 0)
}

// ---------- helpers ----------

func cloneURL(r *http.Request, name string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		scheme = p
	}
	return fmt.Sprintf("%s://%s/git/%s.git", scheme, r.Host, name)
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

func safePath(p string) bool {
	if strings.Contains(p, "\x00") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

type crumb struct {
	Name string
	Path string
}

func crumbs(p string) []crumb {
	var out []crumb
	cur := ""
	for _, seg := range strings.Split(p, "/") {
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur += "/" + seg
		}
		out = append(out, crumb{Name: seg, Path: cur})
	}
	return out
}

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// humanBytes renders a size for a table cell. A reader comparing two artifacts
// wants "1.4 MiB", not 1468006.
func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func humanSince(t int64) string {
	if t == 0 {
		return ""
	}
	d := time.Since(time.Unix(t, 0))
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// isMarkdown names the extensions the web renders instead of showing as source.
func isMarkdown(path string) bool {
	switch strings.ToLower(path[strings.LastIndexByte(path, '.')+1:]) {
	case "md", "markdown", "mdown", "mkd":
		return true
	}
	return false
}

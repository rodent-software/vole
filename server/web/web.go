// Package web is Vole's HTML surface. Reads are filtered by the viewer's role;
// writes are the same typed metadata changes a push makes, performed by the
// account whose passkey opened the session.
//
// Anonymous readers still get 404 for a private repository rather than 403, so
// the web never confirms that a private repository exists.
package web

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/config"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/forge/session"
	"github.com/rodent-software/vole/internal/format"
)

type Web struct {
	Repos      *repo.Store
	Index      *index.Store
	Ident      *identity.Store
	Sessions   *session.Store
	Runs       *runs.Store
	LFS        *lfs.Store
	Locks      *lfs.LockStore
	Cfg        *config.Config
	Tmpl       *template.Template
	Auth       *Auth
	Ceremonies *ceremonyStore
	// AllowCI is the server's queue-side operation: record a maintainer's approval
	// for one contributor tip and enqueue it. The web owns the form and ACL check.
	AllowCI func(repo, ref, sha, approver string) error
	Logger  func(format string, args ...any)

	// sem bounds compressed archive streams; see releases.go.
	sem chan struct{}

	// Development login, configured by dev_login. It is resolved once at startup
	// and only ever used for loopback requests; the session is created lazily.
	devAccount *identity.Account
	devSess    *session.Session
	devMu      sync.Mutex
}

func New(repos *repo.Store, ix *index.Store, ident *identity.Store, rs *runs.Store, cfg *config.Config) (*Web, error) {
	auth, err := newAuth(cfg)
	if err != nil {
		return nil, err
	}
	w := &Web{Repos: repos, Index: ix, Ident: ident, Runs: rs, Cfg: cfg,
		Auth: auth, Ceremonies: newCeremonyStore(), sem: make(chan struct{}, archiveConc)}
	// The templates are parsed after the Web exists so the roster-backed helper
	// below can be a method: metadata files carry account names and approvals are
	// keyed by ids, and a page should show the display label for either.
	w.Tmpl, err = template.New("vole").Funcs(template.FuncMap{
		"since":       humanSince,
		"short":       format.SHA,
		"esc":         url.PathEscape,
		"bytes":       format.Bytes,
		"credid":      identity.CredentialIDString,
		"who":         w.who,
		"nav":         repoNav,
		"inc":         func(i int) int { return i + 1 },
		"initial":     initial,
		"tone":        tone,
		"urlquery":    url.QueryEscape,
		"join":        strings.Join,
		"tokenPicker": tokenPicker,
		"icon":        icon,
	}).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	w.Logger = func(string, ...any) {}
	if err := w.enableDevLogin(cfg); err != nil {
		return nil, err
	}
	return w, nil
}

// who renders the account an id or name refers to as its display label. It is a
// presentation helper only: authors on disk stay account names and approvals
// stay ids, and nothing is authorized by what this returns.
func (w *Web) who(idOrName string) string {
	if w.Ident == nil || idOrName == "" {
		return idOrName
	}
	a, err := w.Ident.Find(idOrName)
	if err != nil {
		return idOrName
	}
	return a.Label()
}

// repoNav is the repository header's data: which repository, and which tab is
// current. Templates call it as {{template "repohead" (nav .Name "issues")}}.
func repoNav(name, tab string) repoNavData { return repoNavData{Name: name, Tab: tab} }

type repoNavData struct {
	Name string
	Tab  string
}

// Page is embedded by every view. Exported so html/template can promote its
// fields; an unexported embedded type is not reachable from a template.
type Page struct {
	Title     string
	Error     string
	LoggedIn  bool
	User      string
	AccountID string
	// CSRF is derived from the session token and must be on every state-changing
	// form or fetch.
	CSRF string
	// DevLogin names the account a loopback browser is signed in as. Empty on a
	// normal instance; the header uses it to make the development state visible.
	DevLogin string
}

// canRead reports whether the viewer may see the repository. An anonymous
// viewer is the empty principal, which is the same rule the git HTTP transport
// uses; a logged-in account gets its ACL role.
func (w *Web) canRead(r *http.Request, m *repo.Meta) bool {
	a, err := m.ACL()
	if err != nil {
		return false
	}
	accountID := ""
	if p := w.principal(r); p != nil {
		accountID = p.account.ID
	}
	return a.Can(accountID, access.Read)
}

// htmxRequest reports whether a request came from HTMX. The same handler still
// supports the ordinary form POST; the header only changes the response shape.
func htmxRequest(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// notFound is the one answer for a missing page and for a repository the viewer
// may not see: the two must be indistinguishable or a private repository leaks.
func (w *Web) notFound(rw http.ResponseWriter, r *http.Request) {
	w.render(rw, "notfound", struct {
		Page
		Message string
	}{w.page(r, "Not found"), "That page does not exist, or you do not have access to it."}, http.StatusNotFound)
}

// NotFoundPage is the catch-all route. It uses the same view as every other 404.
func (w *Web) NotFoundPage(rw http.ResponseWriter, r *http.Request) { w.notFound(rw, r) }

func (w *Web) render(rw http.ResponseWriter, name string, data any, status int) {
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status != 0 {
		rw.WriteHeader(status)
	}
	if err := w.Tmpl.ExecuteTemplate(rw, name, data); err != nil {
		w.Logger("render %s: %v", name, err)
	}
}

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
		if w.canRead(r, m) {
			visible = append(visible, e)
		}
	}
	w.render(rw, "index", struct {
		Page
		Repos []index.Entry
	}{w.page(r, "Repositories"), visible}, 0)
}

// open resolves a repository for the viewer, answering 404 when it is missing
// or not readable. A private repository is indistinguishable from a missing one.
func (w *Web) open(rw http.ResponseWriter, r *http.Request) (*repo.Meta, bool) {
	m, err := w.Repos.Open(r.PathValue("name"))
	if err != nil || !w.canRead(r, m) {
		w.notFound(rw, r)
		return nil, false
	}
	return m, true
}

// Code is the file browser: the branch, its tree, and the README at the tip.
// The repository overview (Overview) is the page that summarises the project.
func (w *Web) Code(rw http.ResponseWriter, r *http.Request) {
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
	var entries []git.Entry
	var latest []git.Commit
	count := 0
	if commit != "" {
		entries, _ = g.LsTree(commit)
		latest, _ = g.Log(commit, 1)
		count, _ = g.CountCommits(commit)
	}
	readme, readmeName := w.readmeAt(m, commit)
	// A site is a branch, so the page can link to it whether or not the branch
	// exists yet: pushing it makes the link true, and until then it 404s.
	site := ""
	if w.Cfg.PagesDomain != "" {
		site = "http://" + m.Name + "." + w.Cfg.PagesDomain
	}
	branches, _ := g.ListRefs("refs/heads/")
	names := make([]string, 0, len(branches))
	for k := range branches {
		names = append(names, strings.TrimPrefix(k, "refs/heads/"))
	}
	sort.Strings(names)
	var contributorBranches []string
	for _, name := range names {
		if _, ok := access.ContributorRefName("refs/heads/" + name); ok {
			contributorBranches = append(contributorBranches, name)
		}
	}
	canAllowCI := false
	if acl, err := m.ACL(); err == nil {
		if id := w.accountID(r); id != "" && acl.CanApprove(id) {
			canAllowCI = true
		}
	}
	w.render(rw, "code", struct {
		Page
		Name                string
		Ref                 string
		CloneURL            string
		SSHURL              string
		Entries             []git.Entry
		Latest              []git.Commit
		Commit              string
		Count               int
		Branches            []string
		Site                string
		Readme              template.HTML
		ReadmeName          string
		ContributorBranches []string
		CanAllowCI          bool
	}{
		Page:                w.page(r, m.Name+" · code"),
		Name:                m.Name,
		Ref:                 ref,
		CloneURL:            cloneURL(r, m.Name),
		SSHURL:              sshURL(w.Cfg.SSHAddr, m.Name),
		Entries:             entries,
		Latest:              latest,
		Commit:              commit,
		Count:               count,
		Branches:            names,
		Site:                site,
		Readme:              readme,
		ReadmeName:          readmeName,
		ContributorBranches: contributorBranches,
		CanAllowCI:          canAllowCI,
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
		Entries []git.Entry
		Crumbs  []crumb
	}{w.page(r, m.Name+" · "+ref), m.Name, ref, p, entries, crumbs(p)}, 0)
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
	if !binary && !isMarkdown(p) {
		highlighted = highlightCode(p, strings.Join(lines, "\n"))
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
		LineCut   bool
		Lines     []string
		Highlight template.HTML
		Size      int64
		Crumbs    []crumb
	}{w.page(r, m.Name+" · "+p), m.Name, ref, p, content, rendered, binary, truncated, lineCut, lines, highlighted, int64(len(data)), crumbs(p)}, 0)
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
		Commits []git.Commit
	}{w.page(r, m.Name+" · history"), m.Name, ref, commits}, 0)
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

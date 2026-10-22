// Package web is Vole's HTML surface: repo list, browse, settings and login.
// Read paths all go through git, never through the derived index, so what you
// see is what is actually committed.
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
	"github.com/rodent-software/vole/internal/auth"
	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/index"
	"github.com/rodent-software/vole/internal/repo"
)

const SessionCookie = "vole_session"

type Web struct {
	Repos  *repo.Store
	Auth   *auth.Store
	Index  *index.Store
	Cfg    *config.Config
	Tmpl   *template.Template
	Logger func(format string, args ...any)
}

func New(repos *repo.Store, a *auth.Store, ix *index.Store, cfg *config.Config) (*Web, error) {
	t, err := template.New("vole").Funcs(template.FuncMap{
		"since": humanSince,
		"short": shortSHA,
		"esc":   url.PathEscape,
		"join":  func(v []string) string { return strings.Join(v, "\n") },
		"list":  func(v ...string) []string { return v },
	}).Parse(templates)
	if err != nil {
		return nil, err
	}
	w := &Web{Repos: repos, Auth: a, Index: ix, Cfg: cfg, Tmpl: t}
	w.Logger = func(string, ...any) {}
	return w, nil
}

// ---------- request context helpers ----------

func (w *Web) user(r *http.Request) *auth.User {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return nil
	}
	u, err := w.Auth.SessionUser(c.Value)
	if err != nil {
		return nil
	}
	return u
}

func (w *Web) IsInstanceAdmin(u *auth.User) bool {
	if u == nil {
		return false
	}
	if w.Cfg.IsAdmin(u.Username) {
		return true
	}
	// Bootstrap rule: on a single-user instance that user is the admin, so a
	// fresh install is usable without hand-editing config.
	if n, err := w.Auth.CountUsers(); err == nil && n == 1 {
		return true
	}
	return false
}

func (w *Web) roleFor(m *repo.Meta, u *auth.User) acl.Role {
	a, err := m.ACL()
	if err != nil {
		return acl.None
	}
	if u == nil {
		return a.RoleFor("")
	}
	return a.RoleFor(u.Username)
}

// Page is exported because html/template cannot evaluate promoted fields
// through an unexported embedded type.
type Page struct {
	Title string
	User  *auth.User
	Admin bool
	Flash string
	Error string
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

func (w *Web) base(r *http.Request, title string) Page {
	u := w.user(r)
	p := Page{Title: title, User: u, Admin: w.IsInstanceAdmin(u)}
	if f := r.URL.Query().Get("ok"); f != "" {
		p.Flash = f
	}
	if e := r.URL.Query().Get("err"); e != "" {
		p.Error = e
	}
	return p
}

// requireUser redirects to the login page when unauthenticated.
func (w *Web) requireUser(rw http.ResponseWriter, r *http.Request) *auth.User {
	u := w.user(r)
	if u == nil {
		next := url.QueryEscape(r.URL.RequestURI())
		http.Redirect(rw, r, "/login?next="+next, http.StatusSeeOther)
		return nil
	}
	return u
}

// ---------- handlers ----------

func (w *Web) IndexPage(rw http.ResponseWriter, r *http.Request) {
	u := w.requireUser(rw, r)
	if u == nil {
		return
	}
	repos, err := w.Index.List()
	if err != nil {
		http.Error(rw, "index unavailable: "+err.Error(), 500)
		return
	}
	// Only show repos the user can read.
	var visible []index.Entry
	for _, e := range repos {
		m, err := w.Repos.Open(e.Name)
		if err != nil {
			continue
		}
		if w.roleFor(m, u).AtLeast(acl.Read) {
			visible = append(visible, e)
		}
	}
	w.render(rw, "index", struct {
		Page
		Repos []index.Entry
	}{w.base(r, "Repositories"), visible}, 0)
}

func (w *Web) NewRepo(rw http.ResponseWriter, r *http.Request) {
	u := w.requireUser(rw, r)
	if u == nil {
		return
	}
	if !w.IsInstanceAdmin(u) {
		http.Error(rw, "only instance admins can create repositories", http.StatusForbidden)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	desc := strings.TrimSpace(r.FormValue("description"))
	m, err := w.Repos.Create(name, u.Username, desc)
	if err != nil {
		http.Redirect(rw, r, "/?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	if err := w.Index.Upsert(m); err != nil {
		w.Logger("index upsert %s: %v", name, err)
	}
	http.Redirect(rw, r, "/r/"+url.PathEscape(m.Name)+"?ok="+url.QueryEscape("repository created"), http.StatusSeeOther)
}

func (w *Web) repo(rw http.ResponseWriter, r *http.Request) (*repo.Meta, *auth.User, acl.Role, bool) {
	u := w.requireUser(rw, r)
	if u == nil {
		return nil, nil, acl.None, false
	}
	name := r.PathValue("name")
	m, err := w.Repos.Open(name)
	if err != nil {
		http.NotFound(rw, r)
		return nil, nil, acl.None, false
	}
	role := w.roleFor(m, u)
	if !role.AtLeast(acl.Read) {
		http.Error(rw, fmt.Sprintf("you do not have read access to %s", name), http.StatusForbidden)
		return nil, nil, acl.None, false
	}
	return m, u, role, true
}

func (w *Web) Repo(rw http.ResponseWriter, r *http.Request) {
	m, _, role, ok := w.repo(rw, r)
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
	branches, _ := g.ListRefs("refs/heads/")
	names := make([]string, 0, len(branches))
	for k := range branches {
		names = append(names, strings.TrimPrefix(k, "refs/heads/"))
	}
	w.render(rw, "repo", struct {
		Page
		Name        string
		Description string
		Ref         string
		Role        acl.Role
		RepoAdmin   bool
		CloneURL    string
		Entries     []gitx.Entry
		Commits     []gitx.Commit
		Commit      string
		Count       int
		Branches    []string
	}{
		Page:        w.base(r, m.Name),
		Name:        m.Name,
		Description: m.Description,
		Ref:         ref,
		Role:        role,
		RepoAdmin:   role.AtLeast(acl.Admin),
		CloneURL:    cloneURL(r, m.Name),
		Entries:     entries,
		Commits:     commits,
		Commit:      commit,
		Count:       count,
		Branches:    names,
	}, 0)
}

func (w *Web) Tree(rw http.ResponseWriter, r *http.Request) {
	m, _, _, ok := w.repo(rw, r)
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
		http.Error(rw, "not a directory: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.render(rw, "tree", struct {
		Page
		Name    string
		Ref     string
		Path    string
		Entries []gitx.Entry
		Crumbs  []crumb
	}{w.base(r, m.Name+" · "+ref), m.Name, ref, p, entries, crumbs(ref, p)}, 0)
}

func (w *Web) Blob(rw http.ResponseWriter, r *http.Request) {
	w.blob(rw, r, false)
}

func (w *Web) Raw(rw http.ResponseWriter, r *http.Request) {
	w.blob(rw, r, true)
}

const maxInlineBytes = 1 << 20

func (w *Web) blob(rw http.ResponseWriter, r *http.Request, raw bool) {
	m, _, _, ok := w.repo(rw, r)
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
	w.render(rw, "blob", struct {
		Page
		Name      string
		Ref       string
		Path      string
		Content   string
		Binary    bool
		Truncated bool
		Size      int64
		Crumbs    []crumb
	}{w.base(r, m.Name+" · "+p), m.Name, ref, p, content, binary, truncated, int64(len(data)), crumbs(ref, p)}, 0)
}

func (w *Web) Commits(rw http.ResponseWriter, r *http.Request) {
	m, _, _, ok := w.repo(rw, r)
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
	}{w.base(r, m.Name+" · history"), m.Name, ref, commits}, 0)
}

func (w *Web) Settings(rw http.ResponseWriter, r *http.Request) {
	m, _, role, ok := w.repo(rw, r)
	if !ok {
		return
	}
	if !role.AtLeast(acl.Admin) {
		http.Error(rw, "repository settings require admin access", http.StatusForbidden)
		return
	}
	a, err := m.ACL()
	if err != nil {
		http.Error(rw, err.Error(), 500)
		return
	}
	var all []string
	if users, err := w.Auth.ListUsers(); err == nil {
		for _, x := range users {
			all = append(all, x.Username)
		}
	}
	w.render(rw, "settings", struct {
		Page
		Name       string
		ACL        *acl.ACL
		Principals []string
		Users      []string
	}{
		Page:       w.base(r, m.Name+" · settings"),
		Name:       m.Name,
		ACL:        a,
		Principals: a.Principals(),
		Users:      all,
	}, 0)
}

func (w *Web) UpdateACL(rw http.ResponseWriter, r *http.Request) {
	m, u, role, ok := w.repo(rw, r)
	if !ok {
		return
	}
	if !role.AtLeast(acl.Admin) {
		http.Error(rw, "repository settings require admin access", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(rw, err.Error(), 400)
		return
	}
	a, err := m.ACL()
	if err != nil {
		http.Error(rw, err.Error(), 500)
		return
	}
	if d := r.FormValue("default"); d != "" {
		if _, err := acl.ParseRole(d); err != nil {
			http.Redirect(rw, r, settingsURL(m.Name, err.Error()), http.StatusSeeOther)
			return
		}
		a.Default = strings.ToLower(d)
	}
	for k, vals := range r.Form {
		if !strings.HasPrefix(k, "role_") || len(vals) == 0 {
			continue
		}
		principal := strings.TrimPrefix(k, "role_")
		if err := a.SetEntry(principal, vals[0]); err != nil {
			http.Redirect(rw, r, settingsURL(m.Name, err.Error()), http.StatusSeeOther)
			return
		}
	}
	if prot := r.FormValue("protected"); prot != "" || r.Form.Has("protected") {
		var lines []string
		for _, line := range strings.Split(prot, "\n") {
			if l := strings.TrimSpace(line); l != "" {
				lines = append(lines, l)
			}
		}
		a.Protected = lines
	}
	if err := m.SetACL(a, u.Username); err != nil {
		http.Redirect(rw, r, settingsURL(m.Name, err.Error()), http.StatusSeeOther)
		return
	}
	if err := w.Index.Upsert(m); err != nil {
		w.Logger("index upsert: %v", err)
	}
	http.Redirect(rw, r, settingsURL(m.Name, ""), http.StatusSeeOther)
}

func (w *Web) RenameRepo(rw http.ResponseWriter, r *http.Request) {
	m, u, role, ok := w.repo(rw, r)
	if !ok {
		return
	}
	if !role.AtLeast(acl.Admin) || !w.IsInstanceAdmin(u) {
		http.Error(rw, "renaming requires repository admin and instance admin", http.StatusForbidden)
		return
	}
	newName := strings.TrimSpace(r.FormValue("name"))
	oldID := m.ID
	if err := w.Repos.Rename(m.Name, newName); err != nil {
		http.Redirect(rw, r, settingsURL(m.Name, err.Error()), http.StatusSeeOther)
		return
	}
	_ = w.Index.Remove(oldID)
	if nm, err := w.Repos.Open(newName); err == nil {
		_ = w.Index.Upsert(nm)
	}
	http.Redirect(rw, r, "/r/"+url.PathEscape(newName)+"?ok="+url.QueryEscape("repository renamed"), http.StatusSeeOther)
}

func (w *Web) DeleteRepo(rw http.ResponseWriter, r *http.Request) {
	m, u, role, ok := w.repo(rw, r)
	if !ok {
		return
	}
	if !role.AtLeast(acl.Admin) || !w.IsInstanceAdmin(u) {
		http.Error(rw, "deleting requires repository admin and instance admin", http.StatusForbidden)
		return
	}
	if r.FormValue("confirm") != m.Name {
		http.Redirect(rw, r, settingsURL(m.Name, "type the repository name to confirm deletion"), http.StatusSeeOther)
		return
	}
	if err := w.Repos.Delete(m.Name); err != nil {
		http.Redirect(rw, r, settingsURL(m.Name, err.Error()), http.StatusSeeOther)
		return
	}
	_ = w.Index.Remove(m.ID)
	http.Redirect(rw, r, "/?ok="+url.QueryEscape("repository deleted"), http.StatusSeeOther)
}

// ---------- login ----------

func (w *Web) LoginPage(rw http.ResponseWriter, r *http.Request) {
	if w.user(r) != nil {
		http.Redirect(rw, r, "/", http.StatusSeeOther)
		return
	}
	p := w.base(r, "Sign in")
	w.render(rw, "login", struct {
		Page
		Next string
	}{p, r.URL.Query().Get("next")}, 0)
}

func (w *Web) Login(rw http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(rw, err.Error(), 400)
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	next := r.FormValue("next")
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		next = "/"
	}
	u, err := w.Auth.Authenticate(username, password)
	if err != nil {
		p := w.base(r, "Sign in")
		p.Error = "invalid username or password"
		w.render(rw, "login", struct {
			Page
			Next string
		}{p, next}, http.StatusUnauthorized)
		return
	}
	sid, err := w.Auth.CreateSession(u.ID, w.Cfg.SessionTTLDur)
	if err != nil {
		http.Error(rw, "cannot create session: "+err.Error(), 500)
		return
	}
	http.SetCookie(rw, &http.Cookie{
		Name:     SessionCookie,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
		Expires:  time.Now().Add(w.Cfg.SessionTTLDur),
	})
	http.Redirect(rw, r, next, http.StatusSeeOther)
}

func (w *Web) Logout(rw http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookie); err == nil {
		_ = w.Auth.DeleteSession(c.Value)
	}
	http.SetCookie(rw, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.Redirect(rw, r, "/login", http.StatusSeeOther)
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
	host := r.Host
	return fmt.Sprintf("%s://%s/git/%s.git", scheme, host, name)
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

func crumbs(ref, p string) []crumb {
	out := []crumb{{Name: strings.SplitN(ref, "/", 2)[0], Path: ""}}
	cur := ""
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur += "/" + seg
		}
		if i == len(parts)-1 {
			out = append(out, crumb{Name: seg, Path: cur})
		} else {
			out = append(out, crumb{Name: seg, Path: cur})
		}
	}
	return out
}

func settingsURL(name, errMsg string) string {
	u := "/r/" + url.PathEscape(name) + "/settings"
	if errMsg != "" {
		u += "?err=" + url.QueryEscape(errMsg)
	}
	return u
}

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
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

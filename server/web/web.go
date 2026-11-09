// Package web is Vole's HTML surface. Reads are filtered by the viewer's role;
// writes are the same typed metadata changes a push makes, performed by the
// account whose passkey opened the session.
//
// Anonymous readers still get 404 for a private repository rather than 403, so
// the web never confirms that a private repository exists.
//
// Files are grouped by what they answer, not by layer: web.go is the Web type and
// the request plumbing, page.go is the data every page starts from, and there is
// one file per destination (issues.go, requests.go, codebrowser.go, home.go, ...).
// Read surfaces answer a page or an HTMX fragment; writes.go and the *_actions
// files answer a form POST.
package web

import (
	"bytes"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"time"

	"rodent.software/vole/ci/logs"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/instancerepo"
	"rodent.software/vole/forge/pageview"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/forge/secret"
	"rodent.software/vole/forge/session"
)

type Web struct {
	Repos     *repo.Store
	Index     *index.Store
	Ident     *identity.Store
	Sessions  *session.Store
	Runs      *runs.Store
	Logs      *logs.Store
	LFS       *lfs.Store
	Locks     *lfs.LockStore
	PageViews *pageview.Store
	// InstanceRepo is the repository whose tree supplies the landing page
	// introduction, CSS, favicon, and assets. Nil keeps the built-in presentation.
	InstanceRepo *instancerepo.Store
	// Secrets is the per-repository store the settings page writes to. The page
	// never reads a value back: it shows names, versions and read times.
	Secrets    *secret.Store
	Cfg        *config.Config
	Tmpl       *template.Template
	Auth       *Auth
	Ceremonies *ceremonyStore
	// AllowCI is the server's queue-side operation: record a maintainer's approval
	// for one contributor tip and enqueue it. The web owns the form and ACL check.
	AllowCI func(repo, ref, sha, approver string) error
	// EnsureCandidate publishes and queues the combined result for a request. The
	// merge handler calls it before arming so the first look does not wait for the
	// reconciler, and so a Merge click is useful even before the next tick.
	EnsureCandidate func(repo, request string) error
	// MetadataChanged wakes the metadata event loop after a browser write, which does
	// not go through a Git push and therefore has no spool entry.
	MetadataChanged func(repo string)
	// DispatchWorkflow queues a manual run of a workflow that declares
	// workflow-dispatch. The web owns the form and the ACL check.
	DispatchWorkflow func(repo, workflow, ref string, inputs map[string]string, actor string) (int, error)
	// RenameRepo and DeleteRepo are the instance operations that also move the
	// index, queue, LFS namespace, and locks. The web owns the form and ACL check.
	// DeleteRepo takes the account so the deletion is recorded against it.
	RenameRepo func(oldName, newName string) error
	DeleteRepo func(name, actor string) error
	Logger     func(format string, args ...any)

	// Started is the process start, shown on the Admin page as uptime.
	Started time.Time

	// sem bounds archive streams; see releases.go.
	sem chan struct{}
	// gitSem bounds the pages that shell out to git, and gitWait is how long a page
	// waits for a slot; see gitbounds.go.
	gitSem  chan struct{}
	gitWait time.Duration

	// Development login, configured by dev_login. It is resolved once at startup
	// and only ever used for loopback requests; the session is created lazily.
	devAccount *identity.Account
	devSess    *session.Session
	devMu      sync.Mutex

	// statusCache holds the last filesystem walk shown on the Admin page.
	statusCache statusCache

	// History summaries, keyed by repository and commit. They are properties of
	// the commit graph, so they cannot go stale while the id stays the same; see
	// cache.go.
	commitCounts    commitCache[int]
	commitLanguages commitCache[[]languageShare]
	readmes         readmeCache

	// limits bounds the authentication ceremonies; see ratelimit.go.
	limits authLimits
}

func New(repos *repo.Store, ix *index.Store, ident *identity.Store, rs *runs.Store, cfg *config.Config) (*Web, error) {
	auth, err := newAuth(cfg)
	if err != nil {
		return nil, err
	}
	w := &Web{Repos: repos, Index: ix, Ident: ident, Runs: rs, Cfg: cfg,
		Auth: auth, Ceremonies: newCeremonyStore(), Started: time.Now().UTC(),
		sem: make(chan struct{}, archiveConc), gitSem: make(chan struct{}, webGitConcurrent),
		gitWait: webGitWait, limits: newAuthLimits(cfg.ContributorWritesPerHour)}
	// The templates are parsed after the Web exists because two of the functions
	// they call (who, nav) read the roster through the Web: metadata files carry
	// account names, and a page should show the account name for either.
	w.Tmpl, err = template.New("vole").Funcs(w.templateFuncs()).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	w.Logger = func(string, ...any) {}
	if err := w.enableDevLogin(cfg); err != nil {
		return nil, err
	}
	return w, nil
}

// canRead reports whether the viewer may see the repository. An anonymous
// viewer is the empty principal, which is the same rule the git HTTP transport
// uses; a logged-in account gets its ACL role, and an instance admin may
// read anything they can already change the rules for.
func (w *Web) canRead(r *http.Request, m *repo.Meta) bool {
	a, err := m.ACL()
	if err != nil {
		return false
	}
	name := ""
	if p := w.principal(r); p != nil {
		name = p.account.Name
	}
	instanceAdmin := name != "" && w.Ident != nil && w.Ident.IsAdmin(name)
	return a.EffectiveRole(name, instanceAdmin).AtLeast(access.Read)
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

// NotFoundPage is the catch-all route. A Go module lookup arrives here, because
// <host>/<repository> is a module path rather than a page the forge serves; the
// discovery probe is answered before the path falls through to the styled 404.
func (w *Web) NotFoundPage(rw http.ResponseWriter, r *http.Request) {
	if w.goModuleMeta(rw, r) {
		return
	}
	w.notFound(rw, r)
}

// loggablePath is a request path with any secret in it removed. An enrollment
// link used to carry its token as a path segment, and a log is read by far more
// people than a link is sent to; a client following an old link must not be able
// to put that secret in the log by making the page fail.
func loggablePath(p string) string {
	if strings.HasPrefix(p, "/invite/") {
		return "/invite/[redacted]"
	}
	return p
}

// serverError is the styled 500. The detail goes to the log rather than the
// page: a store path or a stack trace is not something a browser should learn.
func (w *Web) serverError(rw http.ResponseWriter, r *http.Request, detail string) {
	if detail != "" && w.Logger != nil {
		w.Logger("server error %s %s: %s", r.Method, loggablePath(r.URL.Path), detail)
	}
	w.render(rw, "servererror", struct {
		Page
		Message string
	}{w.page(r, "Server error"), "The server could not complete this request. The problem has been logged."}, http.StatusInternalServerError)
}

func (w *Web) render(rw http.ResponseWriter, name string, data any, status int) {
	// Pages are rendered for the viewer who asked for them. Only the explicit
	// no-store pages set their own directive; everything else is private and
	// revalidated, so a shared cache cannot hand one account's page to another.
	if rw.Header().Get("Cache-Control") == "" {
		rw.Header().Set("Cache-Control", "private, no-cache")
	}
	// Render into a buffer first. html/template stops at the first execution error
	// and keeps everything it already wrote, which used to leave a page that looked
	// complete up to the row that failed and silently dropped the rest. A failed
	// page is a 500, not a short one.
	var out bytes.Buffer
	if err := w.Tmpl.ExecuteTemplate(&out, name, data); err != nil {
		if w.Logger != nil {
			w.Logger("render %s: %v", name, err)
		}
		http.Error(rw, "This page could not be rendered.", http.StatusInternalServerError)
		return
	}
	rw.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status != 0 {
		rw.WriteHeader(status)
	}
	_, _ = out.WriteTo(rw)
}

// open resolves a repository for the viewer, answering 404 when it is missing
// or not readable. A private repository is indistinguishable from a missing one.
func (w *Web) open(rw http.ResponseWriter, r *http.Request) (*repo.Meta, bool) {
	m, err := w.repo(memoOf(r), r.PathValue("name"))
	if err != nil || !w.canRead(r, m) {
		w.notFound(rw, r)
		return nil, false
	}
	return m, true
}

// downloadCacheControl is the Cache-Control for bytes that belong to m. A shared
// cache may keep what an anonymous reader could fetch; it may not keep a private
// repository's artifact or archive just because the current request happens to
// be authenticated.
func (w *Web) downloadCacheControl(m *repo.Meta) string {
	acl, err := m.ACL()
	if err == nil && acl.Can("", access.Read) {
		return "public, max-age=300"
	}
	return "private, no-store"
}

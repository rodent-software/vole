package server

// The HTTP route table, grouped by the surface each route belongs to.
//
// The table is split into one function per area rather than written in one list
// because Go's ServeMux ranks patterns by specificity, not by registration
// order: when two patterns overlap (`/r/{name}/releases/{tag...}` and
// `/r/{name}/releases/{tag}/archive.tar`, say) they have to be read together to
// know which one wins. Grouping keeps a route next to the routes it competes
// with.

import (
	"fmt"
	"net/http"
)

// routes builds the forge's HTTP surface. The catch-all is registered last for
// the benefit of the reader; the router itself does not care where it appears.
func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	s.assetRoutes(mux)
	s.globalRoutes(mux)
	s.authRoutes(mux)
	s.adminRoutes(mux)
	s.repoRoutes(mux)
	s.gitRoutes(mux)
	// Unknown paths get the same styled 404 as a missing or private repository.
	mux.HandleFunc("/{path...}", s.Web.NotFoundPage)
	return mux
}

// assetRoutes serves the embedded stylesheet, scripts, and favicon. Assets are
// compiled into the binary, so there is no directory to deploy beside it.
func (s *Server) assetRoutes(mux *http.ServeMux) {
	mux.Handle("GET /static/", s.Web.Static())
}

// globalRoutes are the destinations that are not scoped to a repository:
// the repository list, the instance feed, the redirects to the Admin page, and the
// probes a reverse proxy or a monitor calls.
func (s *Server) globalRoutes(mux *http.ServeMux) {
	w := s.Web
	mux.HandleFunc("GET /{$}", w.IndexPage)
	mux.HandleFunc("GET /activity", w.InstanceActivity)
	// Crawlers discover the public repositories and pages through the sitemap.
	// robots.txt names the paths worth fetching and points at the index; the
	// per-repository files are below /r/{name}, where their URLs belong.
	mux.HandleFunc("GET /robots.txt", w.Robots)
	mux.HandleFunc("GET /sitemap.xml", w.SitemapIndex)
	mux.HandleFunc("GET /sitemap-pages.xml", w.SitemapPages)
	// Accounts are public on this instance: the directory lists everybody, and a
	// profile answers for any name in it. Their activity is not public — every
	// count on those pages follows the same read rule as the repository it came
	// from — so these are ordinary global reads, not an admin surface. The
	// directory answers both spellings so `/u` does not redirect to `/u/`.
	mux.HandleFunc("GET /u", w.PeoplePage)
	mux.HandleFunc("GET /u/{$}", w.PeoplePage)
	mux.HandleFunc("GET /u/{name}", w.ProfilePage)
	mux.HandleFunc("GET /search/palette", w.SearchPalette)
	// The status tabs moved onto the Admin page; old links redirect to the tab they
	// named so a bookmark lands where it used to.
	mux.HandleFunc("GET /status", w.StatusRedirect)
	mux.HandleFunc("GET /healthz", func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(rw, "ok\n")
	})
	// Runner presence moved to the Admin page's Runners tab; the old URL is
	// linked from notes and scripts, so it redirects rather than 404s.
	mux.HandleFunc("GET /runners", func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, "/admin?tab=runners", http.StatusMovedPermanently)
	})
}

// authRoutes cover the passkey ceremonies, the session, and the account page.
// The JSON ceremony endpoints answer only POST because the browser posts the
// credential there; the pages they belong to are GETs.
func (s *Server) authRoutes(mux *http.ServeMux) {
	w := s.Web
	mux.HandleFunc("GET /login", w.LoginPage)
	mux.HandleFunc("GET /dev/login", w.DevLogin)
	mux.HandleFunc("GET /register", w.RegisterPage)
	mux.HandleFunc("POST /auth/register/begin", w.RegisterBegin)
	mux.HandleFunc("POST /auth/register/finish", w.RegisterFinish)
	mux.HandleFunc("POST /auth/login/begin", w.LoginBegin)
	mux.HandleFunc("POST /auth/login/finish", w.LoginFinish)
	mux.HandleFunc("POST /logout", w.Logout)
	mux.HandleFunc("GET /invite", w.InvitePage)
	// Enrollment links used to carry the token in the path. They still work, but the
	// token is moved into the fragment on the way, where no log can see it.
	mux.HandleFunc("GET /invite/{token}", w.LegacyInvitePage)
	mux.HandleFunc("POST /auth/invite/begin", w.InviteBegin)
	mux.HandleFunc("POST /auth/invite/finish", w.InviteFinish)
	mux.HandleFunc("GET /account", w.AccountPage)
	mux.HandleFunc("POST /account/keys", w.AddAccountKey)
	mux.HandleFunc("POST /account/keys/remove", w.RemoveAccountKey)
	mux.HandleFunc("POST /account/passkeys/begin", w.AddPasskeyBegin)
	mux.HandleFunc("POST /account/passkeys/finish", w.AddPasskeyFinish)
}

// adminRoutes are the instance-wide pages. Every handler checks the instance
// admin role itself; hiding a link is presentation, never authorization.
func (s *Server) adminRoutes(mux *http.ServeMux) {
	w := s.Web
	mux.HandleFunc("GET /admin", w.AdminPage)
	mux.HandleFunc("POST /admin/instance/repo", w.CreateInstanceRepo)
	mux.HandleFunc("GET /repos/new", w.AdminNewRepoPage)
	mux.HandleFunc("POST /repos", w.CreateAdminRepo)
	// The roster is the Accounts tab now; /users stays as the URL the account
	// detail pages are still below.
	mux.HandleFunc("GET /users", w.AdminUsersPage)
	mux.HandleFunc("POST /users", w.CreateAdminUser)
	mux.HandleFunc("POST /users/bots", w.CreateAdminBot)
	mux.HandleFunc("GET /users/{name}", w.AdminUserPage)
	mux.HandleFunc("POST /users/{name}/role", w.SetAdminUserRole)
	mux.HandleFunc("POST /users/{name}/retire", w.RetireAdminUser)
	mux.HandleFunc("POST /users/{name}/invite", w.InviteAdminUser)
	mux.HandleFunc("POST /users/{name}/sessions/revoke", w.RevokeAdminUserSessions)
	mux.HandleFunc("POST /users/{name}/keys/remove", w.RemoveAdminUserKey)
}

// repoRoutes are every page and write below /r/{name}. A private repository
// answers 404 here exactly as a missing one does; the handlers share that rule
// through web.open.
func (s *Server) repoRoutes(mux *http.ServeMux) {
	w := s.Web

	// Repository summary and feed, and the header's open counts. The tabs poll
	// the counts while the page is visible.
	mux.HandleFunc("GET /r/{name}", w.Overview)
	mux.HandleFunc("GET /r/{name}/counts", w.RepoCounts)
	mux.HandleFunc("GET /r/{name}/activity", w.Activity)
	mux.HandleFunc("GET /r/{name}/sitemap.xml", w.RepoSitemap)

	// Code browsing: one route per view of a ref, with the path as a wildcard
	// because a branch name may contain "/" and so may a file path.
	mux.HandleFunc("GET /r/{name}/code", w.Code)
	mux.HandleFunc("GET /r/{name}/search", w.CodeSearch)
	mux.HandleFunc("GET /r/{name}/compare", w.Compare)
	mux.HandleFunc("GET /r/{name}/compare/{range...}", w.Compare)
	mux.HandleFunc("GET /r/{name}/tree/{ref}", w.Tree)
	mux.HandleFunc("GET /r/{name}/tree/{ref}/{path...}", w.Tree)
	mux.HandleFunc("GET /r/{name}/blob/{ref}/{path...}", w.Blob)
	mux.HandleFunc("GET /r/{name}/raw/{ref}/{path...}", w.Raw)
	mux.HandleFunc("GET /r/{name}/commits/{ref}", w.Commits)
	mux.HandleFunc("GET /r/{name}/commits/{ref}/{path...}", w.FileHistory)
	mux.HandleFunc("GET /r/{name}/blame/{ref}/{path...}", w.Blame)
	mux.HandleFunc("GET /r/{name}/commit/{sha}", w.CommitView)
	mux.HandleFunc("GET /r/{name}/commit/{sha}/{path...}", w.CommitView)

	// Issues: the list and detail pages, then the writes that replace a section
	// of the detail page rather than navigating.
	mux.HandleFunc("GET /r/{name}/issues", w.Issues)
	mux.HandleFunc("GET /r/{name}/issues/new", w.NewIssuePage)
	mux.HandleFunc("POST /r/{name}/issues", w.CreateIssue)
	mux.HandleFunc("GET /r/{name}/issues/{id}", w.IssueView)
	mux.HandleFunc("GET /r/{name}/issues/{id}/edit", w.IssueEditPage)
	mux.HandleFunc("POST /r/{name}/issues/{id}/edit", w.UpdateIssueDetails)
	// One alias route for both kinds. `#42` in a body may name an issue or a
	// change request, and the index is what knows which.
	mux.HandleFunc("GET /r/{name}/n/{num}", w.NumberAlias)
	mux.HandleFunc("POST /r/{name}/issues/{id}/comments", w.AddIssueComment)
	mux.HandleFunc("POST /r/{name}/issues/{id}/comments/{comment}/edit", w.EditIssueComment)
	mux.HandleFunc("POST /r/{name}/issues/{id}/comments/{comment}/delete", w.DeleteIssueComment)
	mux.HandleFunc("POST /r/{name}/issues/{id}/state", w.ChangeIssueState)
	mux.HandleFunc("POST /r/{name}/issues/{id}/labels", w.SetIssueLabels)
	mux.HandleFunc("POST /r/{name}/issues/{id}/assignees", w.SetIssueAssignees)

	// Change requests: conversation, the Files tab, the Runs tab, and the
	// approval and comment writes.
	mux.HandleFunc("GET /r/{name}/changes", w.Requests)
	mux.HandleFunc("GET /r/{name}/changes/new", w.NewChangePage)
	mux.HandleFunc("POST /r/{name}/changes", w.CreateChangeRequest)
	mux.HandleFunc("GET /r/{name}/changes/{id}", w.RequestView)
	mux.HandleFunc("GET /r/{name}/changes/{id}/edit", w.RequestEditPage)
	mux.HandleFunc("POST /r/{name}/changes/{id}/edit", w.UpdateRequestDetails)
	mux.HandleFunc("GET /r/{name}/changes/{id}/files", w.RequestFiles)
	mux.HandleFunc("GET /r/{name}/changes/{id}/files/{path...}", w.RequestFiles)
	mux.HandleFunc("GET /r/{name}/changes/{id}/runs", w.RequestRuns)
	mux.HandleFunc("GET /r/{name}/changes/{id}/live", w.RequestLive)
	mux.HandleFunc("GET /r/{name}/changes/{id}/issues/search", w.SearchRequestIssues)
	mux.HandleFunc("GET /r/{name}/changes/{id}/comment-form", w.RequestCommentForm)
	mux.HandleFunc("POST /r/{name}/changes/{id}/approve", w.ApproveRequest)
	mux.HandleFunc("POST /r/{name}/changes/{id}/merge", w.MergeRequest)
	mux.HandleFunc("POST /r/{name}/changes/{id}/merge/cancel", w.CancelMerge)
	mux.HandleFunc("POST /r/{name}/changes/{id}/comments", w.AddRequestComment)
	mux.HandleFunc("POST /r/{name}/changes/{id}/comments/{comment}/edit", w.EditRequestComment)
	mux.HandleFunc("POST /r/{name}/changes/{id}/comments/{comment}/delete", w.DeleteRequestComment)
	mux.HandleFunc("POST /r/{name}/changes/{id}/state", w.ChangeRequestState)
	mux.HandleFunc("POST /r/{name}/changes/{id}/target", w.UpdateRequestTarget)
	mux.HandleFunc("POST /r/{name}/changes/{id}/issues", w.UpdateRequestIssues)
	mux.HandleFunc("POST /r/{name}/ci/allow", w.AllowContributorCI)

	// Releases. A tag may contain "/", so the detail route takes the rest of the
	// path; the archive routes are more specific and win for their suffixes.
	mux.HandleFunc("GET /r/{name}/releases", w.Releases)
	mux.HandleFunc("GET /r/{name}/releases/new", w.ReleaseNewPage)
	mux.HandleFunc("POST /r/{name}/releases", w.CreateRelease)
	mux.HandleFunc("GET /r/{name}/releases/edit", w.ReleaseEditPage)
	mux.HandleFunc("POST /r/{name}/releases/edit", w.UpdateRelease)
	mux.HandleFunc("GET /r/{name}/releases/{tag...}", w.ReleaseView)
	mux.HandleFunc("GET /r/{name}/releases/{tag}/archive.tar", w.ReleaseTar)
	mux.HandleFunc("GET /r/{name}/releases/{tag}/archive.tar.gz", w.ReleaseTarGz)
	mux.HandleFunc("GET /r/{name}/releases/{tag}/artifacts/{artifact}", w.ReleaseArtifact)

	// CI: the run list and one run with its log and artifacts. Cancel and rerun
	// are the only writes.
	mux.HandleFunc("GET /r/{name}/runs", w.RunsPage)
	mux.HandleFunc("GET /r/{name}/workflows/dispatch", w.WorkflowDispatchPage)
	mux.HandleFunc("POST /r/{name}/workflows/dispatch", w.WorkflowDispatch)
	mux.HandleFunc("GET /r/{name}/runs/{id}", w.RunPage)
	mux.HandleFunc("POST /r/{name}/runs/{id}/cancel", w.CancelRun)
	mux.HandleFunc("POST /r/{name}/runs/{id}/rerun", w.Rerun)
	mux.HandleFunc("GET /r/{name}/runs/{id}/log", w.RunLog)
	mux.HandleFunc("GET /r/{name}/runs/{id}/artifacts/{artifact}", w.RunArtifact)

	// Locks and settings. Settings carries both the repository's own settings
	// and, for an instance admin, the access rules.
	mux.HandleFunc("GET /r/{name}/locks", w.LocksPage)
	mux.HandleFunc("GET /r/{name}/settings", w.SettingsPage)
	mux.HandleFunc("POST /r/{name}/settings", w.SaveSettings)
	mux.HandleFunc("POST /r/{name}/settings/secrets", w.SaveSecret)
	mux.HandleFunc("POST /r/{name}/settings/secrets/delete", w.DeleteSecret)
	mux.HandleFunc("POST /r/{name}/settings/access", w.SaveRepositoryAccess)
	mux.HandleFunc("POST /r/{name}/settings/access/add", w.AddRepositoryAccess)
	mux.HandleFunc("POST /r/{name}/settings/rename", w.RenameRepository)
	mux.HandleFunc("POST /r/{name}/settings/delete", w.DeleteRepository)
}

// gitRoutes are the Git transports. Reads are anonymous and filtered by the same
// visibility rule the pages use; writes never arrive here, they come over SSH.
func (s *Server) gitRoutes(mux *http.ServeMux) {
	// An instance that only serves internal repositories can turn the anonymous
	// transport off entirely: the endpoints then do not exist, so there is no
	// behaviour to reason about rather than a handler that refuses.
	if !s.Cfg.GitHTTP {
		return
	}
	// Registered without a method so git's POSTs reach the proxy.
	mux.Handle("/git/", s.Proxy)
	// LFS reads share the same read rule and the same URLs as clone; uploads are
	// refused here and happen over SSH.
	mux.HandleFunc("POST /git/{name}/info/lfs/objects/batch", s.LFSBatch)
	mux.HandleFunc("GET /git/{name}/info/lfs/objects/{oid}", s.LFSObject)
	mux.HandleFunc("HEAD /git/{name}/info/lfs/objects/{oid}", s.LFSObject)
}

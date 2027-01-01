package server

// The HTTP route table, grouped by the surface each route belongs to.
//
// A repository owns the root of the URL space: `/<repository>/issues/12` is a
// page, `/<repository>.git` is its Git transport. The forge's own pages live
// under `/-/`, a prefix no repository name can start with, so the two spaces can
// never collide and no route has to know about repository names.
//
// The table is split into one function per area rather than written in one list
// because Go's ServeMux ranks patterns by specificity, not by registration
// order: when two patterns overlap (`/{name}/releases/{tag...}` and
// `/{name}/releases/{tag}/archive.tar`, say) they have to be read together to
// know which one wins. Grouping keeps a route next to the routes it competes
// with.

import (
	"fmt"
	"net/http"

	"rodent.software/vole/server/web"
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
	// Unknown paths get the same styled 404 as a missing or private repository.
	mux.HandleFunc("/{path...}", s.Web.NotFoundPage)
	return mux
}

// assetRoutes serves the embedded stylesheet, scripts, and favicon. Assets are
// compiled into the binary, so there is no directory to deploy beside it.
func (s *Server) assetRoutes(mux *http.ServeMux) {
	mux.Handle("GET /-/static/", web.Static())
}

// globalRoutes are the destinations that are not scoped to a repository:
// the repository list, the instance feed, the redirects to the Admin page, and the
// probes a reverse proxy or a monitor calls.
func (s *Server) globalRoutes(mux *http.ServeMux) {
	w := s.Web
	mux.HandleFunc("GET /{$}", w.IndexPage)
	mux.HandleFunc("GET /-/repos", w.ReposPage)
	mux.HandleFunc("GET /-/activity", w.InstanceActivity)
	// Crawlers discover the public repositories and pages through the sitemap.
	// robots.txt names the paths worth fetching and points at the index; the
	// per-repository files are below /{name}, where their URLs belong. The two
	// crawler files stay at the root because a crawler only looks there, which
	// also makes those three names unavailable to a repository.
	mux.HandleFunc("GET /robots.txt", w.Robots)
	mux.HandleFunc("GET /sitemap.xml", w.SitemapIndex)
	mux.HandleFunc("GET /sitemap-pages.xml", w.SitemapPages)
	// Accounts are public on this instance: the directory lists everybody, and a
	// profile answers for any name in it. Their activity is not public — every
	// count on those pages follows the same read rule as the repository it came
	// from — so these are ordinary global reads, not an admin surface. The
	// directory answers both spellings so `/-/u` does not redirect to `/-/u/`.
	mux.HandleFunc("GET /-/u", w.PeoplePage)
	mux.HandleFunc("GET /-/u/{$}", w.PeoplePage)
	mux.HandleFunc("GET /-/u/{name}", w.ProfilePage)
	mux.HandleFunc("GET /-/search/palette", w.SearchPalette)
	// The status tabs moved onto the Admin page; old links redirect to the tab they
	// named so a bookmark lands where it used to.
	mux.HandleFunc("GET /-/status", w.StatusRedirect)
	mux.HandleFunc("GET /-/healthz", func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(rw, "ok\n")
	})
	// Runner presence moved to the Admin page's Runners tab; the old URL is
	// linked from notes and scripts, so it redirects rather than 404s.
	mux.HandleFunc("GET /-/runners", func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, "/-/admin?tab=runners", http.StatusMovedPermanently)
	})
}

// authRoutes cover the passkey ceremonies, the session, and the account page.
// The JSON ceremony endpoints answer only POST because the browser posts the
// credential there; the pages they belong to are GETs.
func (s *Server) authRoutes(mux *http.ServeMux) {
	w := s.Web
	mux.HandleFunc("GET /-/login", w.LoginPage)
	mux.HandleFunc("GET /-/dev/login", w.DevLogin)
	mux.HandleFunc("GET /-/register", w.RegisterPage)
	mux.HandleFunc("POST /-/auth/register/begin", w.RegisterBegin)
	mux.HandleFunc("POST /-/auth/register/finish", w.RegisterFinish)
	mux.HandleFunc("POST /-/auth/login/begin", w.LoginBegin)
	mux.HandleFunc("POST /-/auth/login/finish", w.LoginFinish)
	mux.HandleFunc("POST /-/logout", w.Logout)
	mux.HandleFunc("GET /-/invite", w.InvitePage)
	// Enrollment links used to carry the token in the path. They still work, but the
	// token is moved into the fragment on the way, where no log can see it.
	mux.HandleFunc("GET /-/invite/{token}", w.LegacyInvitePage)
	mux.HandleFunc("POST /-/auth/invite/begin", w.InviteBegin)
	mux.HandleFunc("POST /-/auth/invite/finish", w.InviteFinish)
	mux.HandleFunc("GET /-/account", w.AccountPage)
	mux.HandleFunc("GET /-/welcome", w.WelcomePage)
	mux.HandleFunc("POST /-/account/bio", w.SaveAccountBio)
	mux.HandleFunc("POST /-/account/bio/preview", w.PreviewAccountBio)
	mux.HandleFunc("POST /-/account/keys", w.AddAccountKey)
	mux.HandleFunc("POST /-/account/keys/remove", w.RemoveAccountKey)
	mux.HandleFunc("POST /-/account/keys/rename", w.RenameAccountKey)
	mux.HandleFunc("POST /-/account/passkeys/rename", w.RenameAccountPasskey)
	mux.HandleFunc("POST /-/account/passkeys/remove", w.RemoveAccountPasskey)
	mux.HandleFunc("POST /-/account/passkeys/begin", w.AddPasskeyBegin)
	mux.HandleFunc("POST /-/account/passkeys/finish", w.AddPasskeyFinish)
	mux.HandleFunc("POST /-/account/passkeys/device/begin", w.DeviceLinkBegin)
	mux.HandleFunc("POST /-/account/passkeys/device/finish", w.DeviceLinkFinish)
	mux.HandleFunc("POST /-/account/sessions/revoke", w.RemoveAccountSession)
	mux.HandleFunc("POST /-/account/sessions/revoke-others", w.RemoveOtherAccountSessions)
}

// adminRoutes are the instance-wide pages. Every handler checks the instance
// admin role itself; hiding a link is presentation, never authorization.
func (s *Server) adminRoutes(mux *http.ServeMux) {
	w := s.Web
	mux.HandleFunc("GET /-/admin", w.AdminPage)
	mux.HandleFunc("GET /-/repos/new", w.AdminNewRepoPage)
	mux.HandleFunc("POST /-/repos", w.CreateAdminRepo)
	mux.HandleFunc("POST /-/repos/{name}/pin", w.PinRepo)
	mux.HandleFunc("POST /-/repos/{name}/unpin", w.UnpinRepo)
	// The roster is the Accounts tab now; /users stays as the URL the account
	// detail pages are still below.
	mux.HandleFunc("GET /-/users", w.AdminUsersPage)
	mux.HandleFunc("POST /-/users", w.CreateAdminUser)
	mux.HandleFunc("POST /-/users/bots", w.CreateAdminBot)
	mux.HandleFunc("GET /-/users/{name}", w.AdminUserPage)
	mux.HandleFunc("POST /-/users/{name}/role", w.SetAdminUserRole)
	mux.HandleFunc("POST /-/users/{name}/retire", w.RetireAdminUser)
	mux.HandleFunc("POST /-/users/{name}/invite", w.InviteAdminUser)
	mux.HandleFunc("POST /-/users/{name}/sessions/revoke", w.RevokeAdminUserSessions)
	mux.HandleFunc("POST /-/users/{name}/keys", w.AddAdminUserKey)
	mux.HandleFunc("POST /-/users/{name}/keys/remove", w.RemoveAdminUserKey)
}

// repoRoutes are every page and write below /{name}. A private repository
// answers 404 here exactly as a missing one does; the handlers share that rule
// through web.open. These patterns overlap the forge's `/-/` routes only in
// shape; the literal `-` prefix is more specific, so it always wins.
func (s *Server) repoRoutes(mux *http.ServeMux) {
	w := s.Web
	issuePath := func(redirect bool, h http.HandlerFunc) http.HandlerFunc {
		return w.IssueIDPath(redirect, h)
	}
	changePath := func(redirect bool, h http.HandlerFunc) http.HandlerFunc {
		return w.ChangeIDPath(redirect, h)
	}

	// Repository summary and feed. The overview's recent runs poll their own
	// rows.
	mux.HandleFunc("GET /{name}", w.Overview)
	mux.HandleFunc("GET /{name}/overview/runs", w.OverviewRuns)
	mux.HandleFunc("GET /{name}/activity", w.Activity)
	mux.HandleFunc("GET /{name}/sitemap.xml", w.RepoSitemap)

	// Code browsing: one route per view of a ref, with the path as a wildcard
	// because a branch name may contain "/" and so may a file path.
	mux.HandleFunc("GET /{name}/source", w.Source)
	mux.HandleFunc("GET /{name}/search", w.CodeSearch)
	mux.HandleFunc("GET /{name}/compare", w.Compare)
	mux.HandleFunc("GET /{name}/compare/{range...}", w.Compare)
	mux.HandleFunc("GET /{name}/tree/{ref}", w.Tree)
	mux.HandleFunc("GET /{name}/tree/{ref}/{path...}", w.Tree)
	mux.HandleFunc("GET /{name}/blob/{ref}/{path...}", w.Blob)
	mux.HandleFunc("GET /{name}/raw/{ref}/{path...}", w.Raw)
	mux.HandleFunc("GET /{name}/commits/{ref}", w.Commits)
	mux.HandleFunc("GET /{name}/commits/{ref}/{path...}", w.FileHistory)
	mux.HandleFunc("GET /{name}/blame/{ref}/{path...}", w.Blame)
	mux.HandleFunc("GET /{name}/commit/{sha}", w.CommitView)
	mux.HandleFunc("GET /{name}/commit/{sha}/{path...}", w.CommitView)

	// Markdown preview is a read-only render for the browser editors. It uses the
	// repository path so the page's own repo is checked for visibility.
	mux.HandleFunc("POST /{name}/markdown/preview", w.PreviewMarkdown)

	// Issues: the list and detail pages, then the writes that replace a section
	// of the detail page rather than navigating.
	mux.HandleFunc("GET /{name}/issues", w.Issues)
	mux.HandleFunc("GET /{name}/issues/new", w.NewIssuePage)
	mux.HandleFunc("POST /{name}/issues", w.CreateIssue)
	mux.HandleFunc("GET /{name}/issues/{id}", issuePath(true, w.IssueView))
	mux.HandleFunc("GET /{name}/issues/{id}/edit", issuePath(true, w.IssueEditPage))
	mux.HandleFunc("POST /{name}/issues/{id}/edit", issuePath(false, w.UpdateIssueDetails))
	// One alias route for both kinds. `#42` in a body may name an issue or a
	// change request, and the index is what knows which.
	mux.HandleFunc("GET /{name}/n/{num}", w.NumberAlias)
	mux.HandleFunc("POST /{name}/issues/{id}/comments", issuePath(false, w.AddIssueComment))
	mux.HandleFunc("POST /{name}/issues/{id}/comments/{comment}/edit", issuePath(false, w.EditIssueComment))
	mux.HandleFunc("POST /{name}/issues/{id}/comments/{comment}/delete", issuePath(false, w.DeleteIssueComment))
	mux.HandleFunc("POST /{name}/issues/{id}/state", issuePath(false, w.ChangeIssueState))
	mux.HandleFunc("POST /{name}/issues/{id}/labels", issuePath(false, w.SetIssueLabels))
	mux.HandleFunc("POST /{name}/issues/{id}/assignees", issuePath(false, w.SetIssueAssignees))
	mux.HandleFunc("GET /{name}/issues/{id}/attachments/{path...}", issuePath(true, w.IssueAttachment))
	mux.HandleFunc("GET /{name}/issues/{id}/comments/{comment}/attachments/{path...}", issuePath(true, w.IssueAttachment))

	// Change requests: conversation, the Commits, Files and Runs tabs, and the
	// approval and comment writes.
	mux.HandleFunc("GET /{name}/changes", w.Requests)
	mux.HandleFunc("GET /{name}/changes/new", w.NewChangePage)
	mux.HandleFunc("POST /{name}/changes", w.CreateChangeRequest)
	mux.HandleFunc("GET /{name}/changes/{id}", changePath(true, w.RequestView))
	mux.HandleFunc("GET /{name}/changes/{id}/edit", changePath(true, w.RequestEditPage))
	mux.HandleFunc("POST /{name}/changes/{id}/edit", changePath(false, w.UpdateRequestDetails))
	mux.HandleFunc("GET /{name}/changes/{id}/files", changePath(true, w.RequestFiles))
	mux.HandleFunc("GET /{name}/changes/{id}/files/{path...}", changePath(true, w.RequestFiles))
	mux.HandleFunc("GET /{name}/changes/{id}/commits", changePath(true, w.RequestCommits))
	mux.HandleFunc("GET /{name}/changes/{id}/runs", changePath(true, w.RequestRuns))
	mux.HandleFunc("GET /{name}/changes/{id}/live", changePath(true, w.RequestLive))
	mux.HandleFunc("GET /{name}/changes/{id}/issues/search", changePath(true, w.SearchRequestIssues))
	mux.HandleFunc("GET /{name}/changes/{id}/comment-form", changePath(true, w.RequestCommentForm))
	mux.HandleFunc("POST /{name}/changes/{id}/merge", changePath(false, w.MergeRequest))
	mux.HandleFunc("POST /{name}/changes/{id}/merge/cancel", changePath(false, w.CancelMerge))
	mux.HandleFunc("POST /{name}/changes/{id}/comments", changePath(false, w.AddRequestComment))
	mux.HandleFunc("POST /{name}/changes/{id}/review", changePath(false, w.SubmitRequestReview))
	mux.HandleFunc("GET /{name}/changes/{id}/draft", changePath(true, w.RequestReviewDraftPanel))
	mux.HandleFunc("POST /{name}/changes/{id}/draft", changePath(false, w.SaveReviewDraft))
	mux.HandleFunc("POST /{name}/changes/{id}/draft/comments", changePath(false, w.StageRequestReviewComment))
	mux.HandleFunc("POST /{name}/changes/{id}/draft/comments/{comment}", changePath(false, w.EditRequestReviewDraftComment))
	mux.HandleFunc("POST /{name}/changes/{id}/draft/comments/{comment}/delete", changePath(false, w.DeleteRequestReviewDraftComment))
	mux.HandleFunc("POST /{name}/changes/{id}/draft/comments/{comment}/attachments/delete", changePath(false, w.DeleteRequestReviewDraftAttachment))
	mux.HandleFunc("GET /{name}/changes/{id}/draft/comments/{comment}/attachments/{path...}", changePath(true, w.RequestDraftAttachment))
	mux.HandleFunc("POST /{name}/changes/{id}/draft/retarget", changePath(false, w.RetargetRequestReviewDraft))
	mux.HandleFunc("POST /{name}/changes/{id}/draft/discard", changePath(false, w.DiscardRequestReviewDraft))
	mux.HandleFunc("POST /{name}/changes/{id}/reviews/{review}/edit", changePath(false, w.EditRequestReview))
	mux.HandleFunc("POST /{name}/changes/{id}/comments/{comment}/edit", changePath(false, w.EditRequestComment))
	mux.HandleFunc("POST /{name}/changes/{id}/comments/{comment}/delete", changePath(false, w.DeleteRequestComment))
	mux.HandleFunc("POST /{name}/changes/{id}/comments/{comment}/resolve", changePath(false, w.ResolveRequestThread))
	mux.HandleFunc("POST /{name}/changes/{id}/comments/{comment}/unresolve", changePath(false, w.UnresolveRequestThread))
	mux.HandleFunc("GET /{name}/changes/{id}/attachments/{path...}", changePath(true, w.RequestAttachment))
	mux.HandleFunc("GET /{name}/changes/{id}/comments/{comment}/attachments/{path...}", changePath(true, w.RequestAttachment))
	mux.HandleFunc("POST /{name}/changes/{id}/state", changePath(false, w.ChangeRequestState))
	mux.HandleFunc("POST /{name}/changes/{id}/target", changePath(false, w.UpdateRequestTarget))
	mux.HandleFunc("POST /{name}/changes/{id}/issues", changePath(false, w.UpdateRequestIssues))
	mux.HandleFunc("POST /{name}/ci/allow", w.AllowContributorCI)

	// Releases. A tag may contain "/", so the detail route takes the rest of the
	// path; the archive routes are more specific and win for their suffixes.
	mux.HandleFunc("GET /{name}/releases", w.Releases)
	mux.HandleFunc("GET /{name}/releases/new", w.ReleaseNewPage)
	mux.HandleFunc("POST /{name}/releases", w.CreateRelease)
	mux.HandleFunc("GET /{name}/releases/edit", w.ReleaseEditPage)
	mux.HandleFunc("POST /{name}/releases/edit", w.UpdateRelease)
	// Channel create and edit are release subpages, not a channel listing.
	mux.HandleFunc("GET /{name}/releases/channels/new", w.ChannelNewPage)
	mux.HandleFunc("GET /{name}/releases/channels/edit", w.ChannelEditPage)
	mux.HandleFunc("GET /{name}/releases/{tag...}", w.ReleaseView)
	mux.HandleFunc("GET /{name}/releases/{tag}/archive.tar", w.ReleaseTar)
	mux.HandleFunc("GET /{name}/releases/{tag}/archive.tar.gz", w.ReleaseTarGz)
	mux.HandleFunc("GET /{name}/releases/{tag}/artifacts/{path...}", w.ReleaseArtifact)
	// File management is a release subpage, like the note and channel forms: the
	// attach form is no longer embedded in the release page, and one attached file
	// can be removed from the list there or on the release page.
	mux.HandleFunc("GET /{name}/releases/{tag}/attach", w.ReleaseAttachPage)
	mux.HandleFunc("POST /{name}/releases/{tag}/attach", w.AttachRelease)
	mux.HandleFunc("POST /{name}/releases/{tag}/files/delete", w.DeleteReleaseFile)

	// Channels. The channel name is one segment; the tree route takes the rest,
	// so apt/ or yum/ are just directories in the target release. The list and its
	// write form live on the releases page, so there is no listing route.
	mux.HandleFunc("POST /{name}/channels", w.SetChannel)
	mux.HandleFunc("POST /{name}/channels/{channel}/clear", w.ClearChannel)
	mux.HandleFunc("GET /{name}/channels/{channel}", w.ChannelView)
	mux.HandleFunc("GET /{name}/channels/{channel}/{path...}", w.ChannelFile)

	// CI: the run list and one run with its log and artifacts. The list answers
	// its poll with the counts, rows, and pager alone. Cancel and rerun are the
	// only writes.
	mux.HandleFunc("GET /{name}/runs", w.RunsPage)
	mux.HandleFunc("GET /{name}/runs/live", w.RunsLive)
	mux.HandleFunc("GET /{name}/workflows/dispatch", w.WorkflowDispatchPage)
	mux.HandleFunc("POST /{name}/workflows/dispatch", w.WorkflowDispatch)
	mux.HandleFunc("GET /{name}/runs/{id}", w.RunPage)
	mux.HandleFunc("GET /{name}/runs/{id}/live", w.RunLive)
	mux.HandleFunc("POST /{name}/runs/{id}/cancel", w.CancelRun)
	mux.HandleFunc("POST /{name}/runs/{id}/rerun", w.Rerun)
	mux.HandleFunc("GET /{name}/runs/{id}/log", w.RunLog)
	mux.HandleFunc("GET /{name}/runs/{id}/artifacts/{path...}", w.RunArtifact)
	mux.HandleFunc("GET /{name}/runs/{id}/coverage", w.RunCoverage)

	// Locks and settings. Settings carries both the repository's own settings
	// and, for an instance admin, the access rules.
	mux.HandleFunc("GET /{name}/locks", w.LocksPage)
	mux.HandleFunc("GET /{name}/settings", w.SettingsPage)
	mux.HandleFunc("POST /{name}/settings", w.SaveSettings)
	mux.HandleFunc("POST /{name}/settings/secrets", w.SaveSecret)
	mux.HandleFunc("POST /{name}/settings/secrets/delete", w.DeleteSecret)
	mux.HandleFunc("POST /{name}/settings/access", w.SaveRepositoryAccess)
	mux.HandleFunc("POST /{name}/settings/access/add", w.AddRepositoryAccess)
	mux.HandleFunc("POST /{name}/settings/rename", w.RenameRepository)
	mux.HandleFunc("POST /{name}/settings/delete", w.DeleteRepository)

	// Git LFS reads share the same read rule as clone. Uploads are refused here
	// and happen over SSH. The transport itself is not a route: <name>.git/… is
	// recognized before the mux (server/gittransport.go).
	mux.HandleFunc("POST /{name}/info/lfs/objects/batch", s.LFSBatch)
	mux.HandleFunc("GET /{name}/info/lfs/objects/{oid}", s.LFSObject)
	mux.HandleFunc("HEAD /{name}/info/lfs/objects/{oid}", s.LFSObject)
}

// Package server wires the components together and owns the listeners.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/forge/config"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/pageview"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/forge/session"
	"github.com/rodent-software/vole/server/githttp"
	"github.com/rodent-software/vole/server/pages"
	"github.com/rodent-software/vole/server/ssh"
	"github.com/rodent-software/vole/server/web"
)

type Server struct {
	ctx       context.Context
	cancel    context.CancelFunc
	Cfg       *config.Config
	Repos     *repo.Store
	Identity  *identity.Store
	Sessions  *session.Store
	Runs      *runs.Store
	Index     *index.Store
	LFS       *lfs.Store
	Locks     *lfs.LockStore
	PageViews *pageview.Store
	Pages     *pages.Server
	Proxy     *githttp.Proxy
	SSH       *ssh.Server
	Web       *web.Web
	Log       *slog.Logger
	mux       *http.ServeMux
	acme      *acmeSetup
}

func New(cfg *config.Config, binPath string, log *slog.Logger) (*Server, error) {
	if log == nil {
		log = slog.Default()
	}
	inst, err := forge.Open(cfg, binPath)
	if err != nil {
		return nil, err
	}
	if inst.ImportedACLs > 0 {
		log.Info("access rules imported", "repos", inst.ImportedACLs)
	}
	if n, err := inst.Repos.InstallAllHooks(); err != nil {
		log.Warn("install hooks", "err", err)
	} else if n > 0 {
		log.Info("hooks installed", "repos", n)
	}
	acme, err := newACME(cfg, inst.Repos.Public)
	if err != nil {
		inst.Close()
		return nil, err
	}
	if acme != nil {
		log.Info("automatic HTTPS enabled", "addr", cfg.HTTPSAddr, "hosts", strings.Join(acme.hostNames(), ", "), "cache", cfg.ACMECachePath())
		if cfg.PagesDomain != "" {
			log.Info("site certificates issued on demand", "domain", cfg.PagesDomain)
		}
	}
	proxy := githttp.New(githttp.Config{
		Root: cfg.ReposDir(),
		Open: inst.Repos.Open,
		Log:  log,
	})
	ssh, err := ssh.New(ssh.Config{
		Identity:       inst.Identity,
		Repos:          inst.Repos,
		Instance:       inst,
		LFS:            inst.LFS,
		LFSWarnBytes:   cfg.LFSWarnBytes,
		Log:            log,
		HostKeyPath:    cfg.SSHHostKey(),
		MaxBlobBytes:   cfg.MaxBlobBytes,
		AuditPath:      cfg.AuditLog(),
		SpoolDir:       cfg.SpoolDir(),
		RunsDB:         cfg.RunsDB(),
		Runs:           inst.Runs,
		Locks:          inst.Locks,
		Lease:          cfg.Lease(),
		MaxJobsPerRepo: cfg.MaxJobsPerRepo,
		PagesRef:       cfg.PagesRef,
		PublicURL:      cfg.BaseURL(),
	})
	if err != nil {
		inst.Close()
		return nil, fmt.Errorf("ssh: %w", err)
	}
	wp, err := web.New(inst.Repos, inst.Index, inst.Identity, inst.Runs, cfg)
	if err != nil {
		inst.Close()
		return nil, err
	}
	wp.LFS = inst.LFS
	wp.Locks = inst.Locks
	wp.Sessions = inst.Sessions
	wp.PageViews = inst.PageViews
	wp.Logger = func(format string, args ...any) { log.Warn(fmt.Sprintf(format, args...)) }
	if cfg.DevLogin != "" {
		log.Warn("development login enabled", "account", cfg.DevLogin, "http_addr", cfg.HTTPAddr)
	}
	if wp.Auth != nil && !wp.Auth.Enabled() {
		log.Info("browser login disabled", "reason", wp.Auth.Disabled)
	} else if cfg.OpenRegistration {
		log.Info("open registration enabled", "url", cfg.BaseURL()+"/register")
	}

	s := &Server{
		Cfg: cfg, Repos: inst.Repos, Identity: inst.Identity, Sessions: inst.Sessions,
		Runs: inst.Runs, Index: inst.Index, acme: acme,
		LFS: inst.LFS, Locks: inst.Locks, PageViews: inst.PageViews,
		Proxy: proxy, SSH: ssh, Web: wp, Log: log,
	}
	wp.AllowCI = s.allowContributorCI
	wp.RenameRepo = inst.RenameRepo
	wp.DeleteRepo = inst.DeleteRepo
	// Sites are opt-in: without a pages domain there is no host to serve them on,
	// and an instance that never wanted them pays no processes for the idea.
	if cfg.PagesDomain != "" {
		s.Pages = pages.New(pages.Config{
			Domain:     cfg.PagesDomain,
			Ref:        cfg.PagesRef,
			Procs:      cfg.PagesProcs,
			CacheBytes: cfg.PagesCacheBytes,
			Log:        log,
		}, inst.Repos)
	}
	s.mux = s.routes()
	// Background loops start here rather than in Run: a caller that serves the
	// listeners itself (the tests, an embedder) must still get roster reloads,
	// queue ingestion and lease expiry.
	s.ctx, s.cancel = context.WithCancel(context.Background())
	go s.watchRoster(s.ctx)
	go s.watchSpool(s.ctx)
	go s.watchRefs(s.ctx)
	go s.watchLeases(s.ctx)
	// An instance that stored objects before they were scoped by repository needs its
	// links, and nobody reads an upgrade note. This is idempotent and deletes nothing.
	s.scopeLFSStore()
	return s, nil
}

func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	w := s.Web

	mux.Handle("GET /static/", web.Static())
	mux.HandleFunc("GET /{$}", w.IndexPage)
	mux.HandleFunc("GET /activity", w.InstanceActivity)
	mux.HandleFunc("GET /login", w.LoginPage)
	mux.HandleFunc("GET /dev/login", w.DevLogin)
	mux.HandleFunc("GET /register", w.RegisterPage)
	mux.HandleFunc("POST /auth/register/begin", w.RegisterBegin)
	mux.HandleFunc("POST /auth/register/finish", w.RegisterFinish)
	mux.HandleFunc("POST /auth/login/begin", w.LoginBegin)
	mux.HandleFunc("POST /auth/login/finish", w.LoginFinish)
	mux.HandleFunc("POST /logout", w.Logout)
	mux.HandleFunc("GET /invite/{token}", w.InvitePage)
	mux.HandleFunc("POST /auth/invite/begin", w.InviteBegin)
	mux.HandleFunc("POST /auth/invite/finish", w.InviteFinish)
	mux.HandleFunc("GET /account", w.AccountPage)
	mux.HandleFunc("POST /account/keys", w.AddAccountKey)
	mux.HandleFunc("POST /account/keys/remove", w.RemoveAccountKey)
	mux.HandleFunc("POST /account/passkeys/begin", w.AddPasskeyBegin)
	mux.HandleFunc("POST /account/passkeys/finish", w.AddPasskeyFinish)
	mux.HandleFunc("GET /auth.js", w.AuthJS)
	mux.HandleFunc("GET /runners", func(rw http.ResponseWriter, r *http.Request) {
		http.Redirect(rw, r, "/status?tab=runners", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /repos/new", w.AdminNewRepoPage)
	mux.HandleFunc("POST /repos", w.CreateAdminRepo)
	mux.HandleFunc("GET /users", w.AdminUsersPage)
	mux.HandleFunc("POST /users", w.CreateAdminUser)
	mux.HandleFunc("GET /users/{name}", w.AdminUserPage)
	mux.HandleFunc("POST /users/{name}/role", w.SetAdminUserRole)
	mux.HandleFunc("POST /users/{name}/retire", w.RetireAdminUser)
	mux.HandleFunc("POST /users/{name}/invite", w.InviteAdminUser)
	mux.HandleFunc("POST /users/{name}/sessions/revoke", w.RevokeAdminUserSessions)
	mux.HandleFunc("POST /users/{name}/keys/remove", w.RemoveAdminUserKey)
	mux.HandleFunc("GET /r/{name}", w.Overview)
	mux.HandleFunc("GET /r/{name}/activity", w.Activity)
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
	mux.HandleFunc("GET /r/{name}/issues", w.Issues)
	mux.HandleFunc("GET /r/{name}/issues/new", w.NewIssuePage)
	mux.HandleFunc("POST /r/{name}/issues", w.CreateIssue)
	mux.HandleFunc("GET /r/{name}/issues/{id}", w.IssueView)
	mux.HandleFunc("POST /r/{name}/issues/{id}/comments", w.AddIssueComment)
	mux.HandleFunc("POST /r/{name}/issues/{id}/comments/{comment}/edit", w.EditIssueComment)
	mux.HandleFunc("POST /r/{name}/issues/{id}/comments/{comment}/delete", w.DeleteIssueComment)
	mux.HandleFunc("POST /r/{name}/issues/{id}/state", w.ChangeIssueState)
	mux.HandleFunc("POST /r/{name}/issues/{id}/labels", w.SetIssueLabels)
	mux.HandleFunc("POST /r/{name}/issues/{id}/assignees", w.SetIssueAssignees)
	mux.HandleFunc("GET /r/{name}/requests", w.Requests)
	mux.HandleFunc("GET /r/{name}/requests/new", w.NewChangePage)
	mux.HandleFunc("POST /r/{name}/requests", w.CreateChangeRequest)
	mux.HandleFunc("GET /r/{name}/requests/{id}", w.RequestView)
	mux.HandleFunc("GET /r/{name}/requests/{id}/files", w.RequestFiles)
	mux.HandleFunc("GET /r/{name}/requests/{id}/files/{path...}", w.RequestFiles)
	mux.HandleFunc("GET /r/{name}/requests/{id}/runs", w.RequestRuns)
	mux.HandleFunc("GET /r/{name}/requests/{id}/comment-form", w.RequestCommentForm)
	mux.HandleFunc("POST /r/{name}/requests/{id}/approve", w.ApproveRequest)
	mux.HandleFunc("POST /r/{name}/requests/{id}/comments", w.AddRequestComment)
	mux.HandleFunc("POST /r/{name}/requests/{id}/comments/{comment}/edit", w.EditRequestComment)
	mux.HandleFunc("POST /r/{name}/requests/{id}/comments/{comment}/delete", w.DeleteRequestComment)
	mux.HandleFunc("POST /r/{name}/requests/{id}/state", w.ChangeRequestState)
	mux.HandleFunc("POST /r/{name}/ci/allow", w.AllowContributorCI)
	// A tag may contain "/", so the detail route takes the rest of the path; the
	// two archive routes are more specific and win for their suffixes.
	mux.HandleFunc("GET /r/{name}/locks", w.LocksPage)
	mux.HandleFunc("GET /r/{name}/settings", w.SettingsPage)
	mux.HandleFunc("POST /r/{name}/settings", w.SaveSettings)
	mux.HandleFunc("POST /r/{name}/settings/access", w.SaveRepositoryAccess)
	mux.HandleFunc("POST /r/{name}/settings/access/add", w.AddRepositoryAccess)
	mux.HandleFunc("POST /r/{name}/settings/rename", w.RenameRepository)
	mux.HandleFunc("POST /r/{name}/settings/delete", w.DeleteRepository)
	mux.HandleFunc("GET /r/{name}/releases", w.Releases)
	mux.HandleFunc("GET /r/{name}/releases/new", w.ReleaseNewPage)
	mux.HandleFunc("POST /r/{name}/releases", w.CreateRelease)
	mux.HandleFunc("GET /r/{name}/releases/edit", w.ReleaseEditPage)
	mux.HandleFunc("POST /r/{name}/releases/edit", w.UpdateRelease)
	mux.HandleFunc("GET /r/{name}/releases/{tag...}", w.ReleaseView)
	mux.HandleFunc("GET /r/{name}/releases/{tag}/archive.tar", w.ReleaseTar)
	mux.HandleFunc("GET /r/{name}/releases/{tag}/archive.tar.gz", w.ReleaseTarGz)
	mux.HandleFunc("GET /r/{name}/releases/{tag}/artifacts/{artifact}", w.ReleaseArtifact)
	mux.HandleFunc("GET /r/{name}/runs", w.RunsPage)
	mux.HandleFunc("GET /r/{name}/workflows", w.WorkflowsPage)
	mux.HandleFunc("GET /r/{name}/runs/{id}", w.RunPage)
	mux.HandleFunc("POST /r/{name}/runs/{id}/cancel", w.CancelRun)
	mux.HandleFunc("POST /r/{name}/runs/{id}/rerun", w.Rerun)
	mux.HandleFunc("GET /r/{name}/runs/{id}/log", w.RunLog)
	mux.HandleFunc("GET /r/{name}/runs/{id}/artifacts/{artifact}", w.RunArtifact)

	// Unknown paths get the same styled 404 as a missing or private repository.
	// More specific patterns above still win; this only catches the rest.
	mux.HandleFunc("/{path...}", w.NotFoundPage)

	mux.HandleFunc("GET /status", w.StatusPage)
	mux.HandleFunc("GET /healthz", func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(rw, "ok\n")
	})

	// Anonymous, read-only git. Registered without a method so git's POSTs reach it.
	mux.Handle("/git/", s.Proxy)
	// LFS reads share the same read rule and the same URLs as clone; uploads are
	// refused here and happen over SSH.
	mux.HandleFunc("POST /git/{name}/info/lfs/objects/batch", s.LFSBatch)
	mux.HandleFunc("GET /git/{name}/info/lfs/objects/{oid}", s.LFSObject)
	mux.HandleFunc("HEAD /git/{name}/info/lfs/objects/{oid}", s.LFSObject)
	return mux
}

// Handler returns the HTTP surface. Site hosts are dispatched first: a request
// for <repo>.<pages_domain> is a page, and everything else is the forge UI.
func (s *Server) Handler() http.Handler {
	forge := s.Web.Middleware(s.mux)
	if s.Pages == nil {
		return forge
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.Pages.Host(r.Host); ok {
			s.Pages.ServeHTTP(w, r)
			return
		}
		forge.ServeHTTP(w, r)
	})
}

// Run starts the listeners and blocks until ctx is cancelled. With automatic
// HTTPS, the HTTP address only answers ACME challenges and redirects, and the
// forge is served over TLS on HTTPSAddr.
func (s *Server) Run(ctx context.Context) error {
	sshLn, err := net.Listen("tcp", s.Cfg.SSHAddr)
	if err != nil {
		return fmt.Errorf("ssh listen %s: %w", s.Cfg.SSHAddr, err)
	}
	httpLn, err := net.Listen("tcp", s.Cfg.HTTPAddr)
	if err != nil {
		sshLn.Close()
		return fmt.Errorf("http listen %s: %w", s.Cfg.HTTPAddr, err)
	}

	httpSrv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	var httpsLn net.Listener
	var httpsSrv *http.Server
	if s.acme != nil {
		httpSrv.Handler = s.acme.httpHandler()
		httpsLn, err = net.Listen("tcp", s.Cfg.HTTPSAddr)
		if err != nil {
			httpLn.Close()
			sshLn.Close()
			return fmt.Errorf("https listen %s: %w", s.Cfg.HTTPSAddr, err)
		}
		httpsSrv = &http.Server{
			Handler:           s.Handler(),
			TLSConfig:         s.acme.tlsConfig(),
			ReadHeaderTimeout: 15 * time.Second,
			IdleTimeout:       120 * time.Second,
		}
	}

	errCh := make(chan error, 3)
	go func() {
		if err := s.SSH.Serve(sshLn); err != nil {
			errCh <- fmt.Errorf("ssh serve: %w", err)
		}
	}()
	go func() {
		if err := httpSrv.Serve(httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("http serve: %w", err)
		}
	}()
	if httpsSrv != nil {
		go func() {
			if err := httpsSrv.ServeTLS(httpsLn, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- fmt.Errorf("https serve: %w", err)
			}
		}()
	}

	if httpsSrv != nil {
		s.Log.Info("listening", "ssh", sshLn.Addr().String(), "http", httpLn.Addr().String(),
			"https", httpsLn.Addr().String(), "data", s.Cfg.DataDir, "users", s.Identity.Snapshot().Count)
	} else {
		s.Log.Info("listening", "ssh", sshLn.Addr().String(), "http", httpLn.Addr().String(),
			"data", s.Cfg.DataDir, "users", s.Identity.Snapshot().Count)
	}

	select {
	case <-ctx.Done():
		sh, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		s.SSH.Close()
		httpSrv.Shutdown(sh)
		if httpsSrv != nil {
			httpsSrv.Shutdown(sh)
		}
		return nil
	case err := <-errCh:
		s.SSH.Close()
		httpSrv.Close()
		if httpsSrv != nil {
			httpsSrv.Close()
		}
		return err
	}
}

func (s *Server) watchRoster(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			before := s.Identity.Snapshot().Count
			if err := s.Identity.Reload(); err != nil {
				s.Log.Error("roster reload failed; keeping the previous snapshot", "err", err)
				continue
			}
			if after := s.Identity.Snapshot().Count; after != before {
				s.Log.Info("roster reloaded", "accounts", after)
			}
		}
	}
}

func (s *Server) Close() error {
	if s.cancel != nil {
		s.cancel()
	}
	if s.Pages != nil {
		s.Pages.Close()
	}
	if s.Runs != nil {
		_ = s.Runs.Close()
	}
	if s.Locks != nil {
		_ = s.Locks.Close()
	}
	if s.PageViews != nil {
		_ = s.PageViews.Close()
	}
	if s.Index != nil {
		if err := s.Index.Close(); err != nil {
			return err
		}
	}
	if s.Sessions != nil {
		_ = s.Sessions.Close()
	}
	if s.Identity != nil {
		return s.Identity.Close()
	}
	return nil
}

func (s *Server) RebuildIndex() (int, error) { return s.Index.Rebuild(s.Repos) }

// MaxInputLabel is used by logging to show the effective push cap.
func (s *Server) MaxInputLabel() string {
	return strconv.FormatInt(s.Cfg.ReceiveMaxBytes, 10)
}

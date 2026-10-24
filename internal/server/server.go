// Package server wires the components together and owns the listeners.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/rodent-software/vole/internal/access"
	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/identity"
	"github.com/rodent-software/vole/internal/index"
	"github.com/rodent-software/vole/internal/lfs"
	"github.com/rodent-software/vole/internal/locks"
	"github.com/rodent-software/vole/internal/pages"
	"github.com/rodent-software/vole/internal/repo"
	"github.com/rodent-software/vole/internal/runs"
	"github.com/rodent-software/vole/internal/sshserver"
	"github.com/rodent-software/vole/internal/transport"
	"github.com/rodent-software/vole/internal/web"
)

type Server struct {
	ctx      context.Context
	cancel   context.CancelFunc
	Cfg      *config.Config
	Repos    *repo.Store
	Identity *identity.Store
	Runs     *runs.Store
	Index    *index.Store
	LFS      *lfs.Store
	Locks    *locks.Store
	Pages    *pages.Server
	Proxy    *transport.Proxy
	SSH      *sshserver.Server
	Web      *web.Web
	Log      *slog.Logger
	mux      *http.ServeMux
}

func New(cfg *config.Config, binPath string, log *slog.Logger) (*Server, error) {
	if log == nil {
		log = slog.Default()
	}
	if err := os.MkdirAll(cfg.ReposDir(), 0o755); err != nil {
		return nil, err
	}
	ident, err := identity.Open(cfg.UsersDB())
	if err != nil {
		return nil, fmt.Errorf("%w\nrun `vole init` to create the instance", err)
	}
	ident.AuditPath = cfg.AuditLog()
	ix, err := index.Open(cfg.IndexDB())
	if err != nil {
		return nil, fmt.Errorf("open index: %w", err)
	}
	runStore, err := runs.Open(cfg.RunsDB())
	if err != nil {
		return nil, fmt.Errorf("open run queue: %w", err)
	}
	// Access rules live in the instance database beside the roster: only the instance
	// writes them, and they are keyed by account id, so a copy inside a repository
	// would be unreadable anyway.
	acls, err := access.Open(cfg.UsersDB())
	if err != nil {
		return nil, fmt.Errorf("open access rules: %w", err)
	}
	acls.AuditPath = cfg.AuditLog()
	// Locks live in the same database as the roster and the access rules: all three are
	// keyed by account id and none of them can be rebuilt from git, so they are backed
	// up and restored together or the ids stop resolving.
	lockStore, err := locks.Open(cfg.UsersDB())
	if err != nil {
		return nil, fmt.Errorf("open locks: %w", err)
	}
	lockStore.AuditPath = cfg.AuditLog()
	rs := repo.New(cfg.ReposDir(), binPath, acls)
	rs.MaxInputBytes = cfg.ReceiveMaxBytes
	if n, err := rs.ImportACLs(); err != nil {
		log.Warn("import access rules from refs/vole/acl", "err", err)
	} else if n > 0 {
		log.Info("access rules imported", "repos", n)
	}
	if n, err := rs.InstallAllHooks(); err != nil {
		log.Warn("install hooks", "err", err)
	} else if n > 0 {
		log.Info("hooks installed", "repos", n)
	}
	proxy := transport.New(transport.Config{
		Root: cfg.ReposDir(),
		Open: rs.Open,
		Log:  log,
	})
	lfsStore := lfs.New(cfg.LFSDir(), cfg.LFSObjectMaxBytes)
	ssh, err := sshserver.New(sshserver.Config{
		Identity:       ident,
		Repos:          rs,
		LFS:            lfsStore,
		LFSWarnBytes:   cfg.LFSWarnBytes,
		Log:            log,
		HostKeyPath:    cfg.SSHHostKey(),
		MaxBlobBytes:   cfg.MaxBlobBytes,
		AuditPath:      cfg.AuditLog(),
		SpoolDir:       cfg.SpoolDir(),
		RunsDB:         cfg.RunsDB(),
		Runs:           runStore,
		Locks:          lockStore,
		Lease:          cfg.Lease(),
		MaxJobsPerRepo: cfg.MaxJobsPerRepo,
		PagesRef:       cfg.PagesRef,
		PublicURL:      cfg.BaseURL(),
	})
	if err != nil {
		return nil, fmt.Errorf("ssh: %w", err)
	}
	wp, err := web.New(rs, ix, ident, runStore, cfg)
	if err != nil {
		return nil, err
	}
	wp.LFS = lfsStore
	wp.Locks = lockStore
	wp.Logger = func(format string, args ...any) { log.Warn(fmt.Sprintf(format, args...)) }

	s := &Server{
		Cfg: cfg, Repos: rs, Identity: ident, Runs: runStore, Index: ix, LFS: lfsStore, Locks: lockStore,
		Proxy: proxy, SSH: ssh, Web: wp, Log: log,
	}
	// Sites are opt-in: without a pages domain there is no host to serve them on,
	// and an instance that never wanted them pays no processes for the idea.
	if cfg.PagesDomain != "" {
		s.Pages = pages.New(pages.Config{
			Domain:     cfg.PagesDomain,
			Ref:        cfg.PagesRef,
			Procs:      cfg.PagesProcs,
			CacheBytes: cfg.PagesCacheBytes,
			Log:        log,
		}, rs)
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

	mux.HandleFunc("GET /{$}", w.IndexPage)
	mux.HandleFunc("GET /runners", w.RunnersPage)
	mux.HandleFunc("GET /r/{name}", w.Repo)
	mux.HandleFunc("GET /r/{name}/tree/{ref}/{path...}", w.Tree)
	mux.HandleFunc("GET /r/{name}/blob/{ref}/{path...}", w.Blob)
	mux.HandleFunc("GET /r/{name}/raw/{ref}/{path...}", w.Raw)
	mux.HandleFunc("GET /r/{name}/commits/{ref}", w.Commits)
	mux.HandleFunc("GET /r/{name}/commit/{sha}", w.CommitView)
	mux.HandleFunc("GET /r/{name}/issues", w.Issues)
	mux.HandleFunc("GET /r/{name}/issues/{id}", w.IssueView)
	mux.HandleFunc("GET /r/{name}/requests", w.Requests)
	mux.HandleFunc("GET /r/{name}/requests/{id}", w.RequestView)
	// A tag may contain "/", so the detail route takes the rest of the path; the
	// two archive routes are more specific and win for their suffixes.
	mux.HandleFunc("GET /r/{name}/locks", w.LocksPage)
	mux.HandleFunc("GET /r/{name}/releases", w.Releases)
	mux.HandleFunc("GET /r/{name}/releases/{tag...}", w.ReleaseView)
	mux.HandleFunc("GET /r/{name}/releases/{tag}/archive.tar", w.ReleaseTar)
	mux.HandleFunc("GET /r/{name}/releases/{tag}/archive.tar.gz", w.ReleaseTarGz)
	mux.HandleFunc("GET /r/{name}/releases/{tag}/artifacts/{artifact}", w.ReleaseArtifact)
	mux.HandleFunc("GET /r/{name}/runs/{id}", w.RunPage)
	mux.HandleFunc("GET /r/{name}/runs/{id}/log", w.RunLog)
	mux.HandleFunc("GET /r/{name}/runs/{id}/artifacts/{artifact}", w.RunArtifact)

	mux.HandleFunc("GET /healthz", func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(rw, "ok\nusers=%d\n", s.Identity.Snapshot().Count)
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
	if s.Pages == nil {
		return s.mux
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.Pages.Host(r.Host); ok {
			s.Pages.ServeHTTP(w, r)
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

// Run starts both listeners and blocks until ctx is cancelled.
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

	hs := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 2)
	go func() {
		if err := s.SSH.Serve(sshLn); err != nil {
			errCh <- fmt.Errorf("ssh serve: %w", err)
		}
	}()
	go func() {
		if err := hs.Serve(httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("http serve: %w", err)
		}
	}()

	s.Log.Info("listening", "ssh", sshLn.Addr().String(), "http", httpLn.Addr().String(),
		"data", s.Cfg.DataDir, "users", s.Identity.Snapshot().Count)

	select {
	case <-ctx.Done():
		sh, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		s.SSH.Close()
		hs.Shutdown(sh)
		return nil
	case err := <-errCh:
		s.SSH.Close()
		hs.Close()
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
	if s.Index != nil {
		if err := s.Index.Close(); err != nil {
			return err
		}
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

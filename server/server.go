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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/pin"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/forge/secret"
	"rodent.software/vole/forge/session"
	"rodent.software/vole/forge/sshsession"
	"rodent.software/vole/internal/compress"
	"rodent.software/vole/server/githttp"
	"rodent.software/vole/server/pages"
	"rodent.software/vole/server/ssh"
	"rodent.software/vole/server/web"
)

type Server struct {
	ctx      context.Context
	cancel   context.CancelFunc
	Cfg      *config.Config
	Repos    *repo.Store
	Identity *identity.Store
	Sessions *session.Store
	Runs     *runs.Store
	Index    *index.Store
	Channels *channel.Store
	Pins     *pin.Store
	LFS      *lfs.Store
	Locks    *lfs.LockStore
	// Secrets is the per-repository store behind the settings page and the
	// `vole secret` verbs. Values never leave it except to a caller it has audited.
	Secrets *secret.Store
	Pages   *pages.Server
	Proxy   *githttp.Proxy
	SSH     *ssh.Server
	// SSHSessions is the one-use token table behind the front door. It shares the
	// instance database with the roster.
	SSHSessions *sshsession.Store
	Web         *web.Web
	Log         *slog.Logger
	mux         *http.ServeMux
	acme        *acmeSetup
	// metadataWake nudges the metadata event loop after a browser write. Pushes
	// deliver the same information through the spool; this is the path a write made
	// without a push uses.
	metadataWake chan struct{}
	// autoMergeWake nudges the landing loop when a run finishes, because the run
	// that just ended may be the combined result an armed merge was waiting for.
	autoMergeWake chan struct{}
	// runTriggerWake nudges the workflow-run trigger loop after a result is stored.
	runTriggerWake chan struct{}
	// conflictMu guards conflictSeen, an in-memory cache of the last base/head
	// pair checked for each open change request. The durable occurrence on the
	// queued run is what prevents re-emitting a conflict after a restart; this
	// map only avoids re-checking the same pair on every reconciliation tick.
	conflictMu   sync.Mutex
	conflictSeen map[string]string
	// loops tracks the background watchers started by New, so Close can wait
	// for an in-flight write before the stores and the data directory go away.
	loops sync.WaitGroup
}

func New(cfg *config.Config, binPath string, log *slog.Logger) (*Server, error) {
	if log == nil {
		log = slog.Default()
	}
	// Refuse an unsafe configuration before anything is opened: a listener that
	// must not be reachable, a development login next to a public URL, a size that
	// cannot be satisfied. A warning here would be read by nobody.
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	inst, err := forge.Open(cfg, binPath)
	if err != nil {
		return nil, err
	}
	// A secret that is group- or world-readable is a secret already disclosed.
	// Tighten what an older install left, say so, and refuse to run when the mode
	// cannot be changed: an instance that cannot protect its keys must not serve.
	if tightened, err := forge.TightenSecrets(cfg); err != nil {
		inst.Close()
		return nil, err
	} else if len(tightened) > 0 {
		log.Warn("tightened permissions on secret files", "paths", strings.Join(tightened, ", "))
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
		Root:           cfg.ReposDir(),
		Open:           inst.Repos.Open,
		Log:            log,
		MaxConcurrent:  cfg.GitHTTPMaxConcurrent,
		MaxPerClient:   cfg.GitHTTPMaxPerClient,
		ClientIPHeader: cfg.GitHTTPClientIPHeader,
		RequestTimeout: time.Duration(cfg.GitHTTPTimeoutSeconds) * time.Second,
	})
	// The front door's tokens live in the instance database, beside the roster
	// they answer for. Opening it here, rather than inside the SSH server, keeps
	// one owner for the file and one place to close it.
	sshSessions, err := sshsession.Open(cfg.InstanceDB())
	if err != nil {
		inst.Close()
		return nil, fmt.Errorf("open ssh session tokens: %w", err)
	}
	// Tokens that expired while the front door was off are still rows. Dropping
	// them at startup is what keeps a mode switch from leaving them behind, and it
	// costs one indexed delete.
	if _, err := sshSessions.Prune(time.Now().UTC()); err != nil {
		log.Warn("cannot drop expired ssh session tokens", "err", err)
	}
	ssh, err := ssh.New(ssh.Config{
		Sessions:           sshSessions,
		PublicHostKeyPath:  cfg.SSHPublicHostKeyFile,
		Identity:           inst.Identity,
		Repos:              inst.Repos,
		Instance:           inst,
		Logs:               inst.Logs,
		LFS:                inst.LFS,
		LFSWarnBytes:       cfg.LFSWarnBytes,
		Log:                log,
		HostKeyPath:        cfg.SSHHostKey(),
		MaxBlobBytes:       cfg.MaxBlobBytes,
		MaxRefs:            cfg.RepoMaxRefs,
		MaxMetadataEntries: cfg.RepoMaxMetadataEntries,
		MaxMetadataBytes:   cfg.RepoMaxMetadataBytes,
		MaxRepoBytes:       cfg.RepoMaxBytes,
		MaxLFSBytes:        cfg.RepoMaxLFSBytes,
		AuditPath:          cfg.AuditLog(),
		SpoolDir:           cfg.SpoolDir(),
		IndexDB:            cfg.IndexDB(),
		Runs:               inst.Runs,
		Channels:           inst.Channels,
		Locks:              inst.Locks,
		Lease:              cfg.Lease(),
		MaxJobsPerRepo:     cfg.MaxJobsPerRepo,
		PagesRef:           cfg.PagesRef,
		PublicURL:          cfg.BaseURL(),
		MaxConnections:     cfg.SSHMaxConnections,
		MaxGitProcesses:    cfg.SSHMaxGitProcesses,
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
	wp.Secrets = inst.Secrets
	wp.ChannelStore = inst.Channels
	wp.Pins = inst.Pins
	wp.Logger = func(format string, args ...any) { log.Warn(fmt.Sprintf(format, args...)) }
	if cfg.DevLogin != "" {
		log.Warn("development login enabled", "account", cfg.DevLogin, "http_addr", cfg.HTTPAddr)
	}
	if wp.Auth != nil && !wp.Auth.Enabled() {
		log.Info("browser login disabled", "reason", wp.Auth.Disabled)
	} else if cfg.OpenRegistration {
		log.Info("open registration enabled", "url", cfg.BaseURL()+"/-/register")
	}

	s := &Server{
		Cfg: cfg, Repos: inst.Repos, Identity: inst.Identity, Sessions: inst.Sessions,
		Runs: inst.Runs, Index: inst.Index, Channels: inst.Channels, Pins: inst.Pins, acme: acme,
		LFS: inst.LFS, Locks: inst.Locks, Secrets: inst.Secrets,
		Proxy: proxy, SSH: ssh, SSHSessions: sshSessions, Web: wp, Log: log,
		metadataWake:   make(chan struct{}, 1),
		autoMergeWake:  make(chan struct{}, 1),
		runTriggerWake: make(chan struct{}, 1),
	}
	wp.Logs = inst.Logs
	wp.AllowCI = s.allowContributorCI
	wp.EnsureCandidate = s.ensureCandidateForWeb
	wp.MetadataChanged = s.wakeMetadata
	wp.DispatchWorkflow = s.dispatchWorkflow
	ssh.SetDispatchWorkflow(s.dispatchWorkflow)
	ssh.SetRunFinished(s.runFinished)
	// Arming a landing is a decision to act, so the worker looks at once rather
	// than on its next sweep.
	inst.Runs.OnArm = s.wakeAutoMerge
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
	for _, loop := range []func(context.Context){
		s.watchRoster, s.watchSpool, s.watchRefs, s.watchMetadata,
		s.watchSchedules, s.watchCandidates, s.watchAutoMerges, s.watchRunTriggers, s.watchLeases,
	} {
		s.loops.Add(1)
		go func(loop func(context.Context)) {
			defer s.loops.Done()
			loop(s.ctx)
		}(loop)
	}
	// An instance that stored objects before they were scoped by repository needs its
	// links, and nobody reads an upgrade note. This is idempotent and deletes nothing.
	s.scopeLFSStore()
	return s, nil
}

// Handler returns the HTTP surface. Site hosts are dispatched first: a request
// for <repo>.<pages_domain> is a page, and everything else is the forge UI.
//
// Sites are compressed here rather than inside the pages package because the
// dispatcher is the last point both surfaces pass through, and a site is a static
// file server: HTML, CSS and JavaScript, which is exactly what gzip is for. The
// forge UI does its own, inside its middleware, because the compressor has to sit
// under the status recorder there.
func (s *Server) Handler() http.Handler {
	forge := s.Web.Middleware(s.forgeHandler(s.mux))
	if s.Pages == nil {
		return forge
	}
	sites := compress.Handler(s.Pages)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.Pages.Host(r.Host); ok {
			sites.ServeHTTP(w, r)
			return
		}
		forge.ServeHTTP(w, r)
	})
}

// drainGrace is how long a clean shutdown lets an already-leased job finish before
// closing the listeners. It is shorter than systemd's default stop timeout, which
// leaves room for the HTTP server's own shutdown. Work that does not fit in the
// window is still lost on a restart; a result that arrives inside it is not.
const drainGrace = time.Minute

// drain stops new leases and waits for the jobs already running to report. It is
// best effort: a runner that died, or a build longer than the grace, is left for
// the next process, which can requeue it from the durable lease.
func (s *Server) drain() {
	if s.Runs == nil {
		return
	}
	s.Runs.Drain()
	n, err := s.Runs.Running()
	if err != nil {
		s.Log.Warn("drain: cannot count running jobs", "err", err)
		return
	}
	if n == 0 {
		return
	}
	s.Log.Info("draining running jobs", "jobs", n, "grace", drainGrace)
	deadline := time.Now().Add(drainGrace)
	for time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		n, err = s.Runs.Running()
		if err != nil {
			s.Log.Warn("drain: cannot count running jobs", "err", err)
			return
		}
		if n == 0 {
			s.Log.Info("running jobs finished; shutting down")
			return
		}
	}
	s.Log.Warn("drain grace expired with jobs still running", "jobs", n)
}

// Run starts the listeners and blocks until ctx is cancelled. With automatic
// HTTPS, the HTTP address only answers ACME challenges and redirects, and the
// forge is served over TLS on HTTPSAddr.
func (s *Server) Run(ctx context.Context) error {
	sshLn, err := s.sshListener()
	if err != nil {
		return err
	}
	closeSSH := func() {
		if sshLn != nil {
			sshLn.Close()
		}
	}
	// A launchd or systemd unit that owns port 80 and 443 hands those listeners
	// here; when it does, serve uses them instead of binding http_addr. Nothing
	// else changes.
	httpLn, httpsLn, err := httpListeners(os.Getenv, os.Getpid(), s.Cfg.HTTPAddr, s.Cfg.HTTPSAddr, s.acme != nil)
	if err != nil {
		closeSSH()
		return err
	}

	httpSrv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		// ReadTimeout bounds the request, body included. The only bodies on the
		// HTTP surface are a login form, a comment and a fetch negotiation, all of
		// which are small and arrive long before this.
		ReadTimeout: 60 * time.Second,
		// WriteTimeout is deliberately unset: a clone, a release tarball, an LFS
		// object and a site file are streamed, and a wall-clock limit on writing the
		// response would truncate a legitimate large download. Those streams are
		// bounded where they are produced instead — the git transport by its own
		// request deadline, archives by a concurrency bound, downloads by a size cap.
		MaxHeaderBytes: 64 << 10,
		IdleTimeout:    120 * time.Second,
	}
	var httpsSrv *http.Server
	if s.acme != nil {
		httpSrv.Handler = s.acme.httpHandler()
		httpsSrv = &http.Server{
			Handler:           s.Handler(),
			TLSConfig:         s.acme.tlsConfig(),
			ReadHeaderTimeout: 15 * time.Second,
			ReadTimeout:       60 * time.Second,
			MaxHeaderBytes:    64 << 10,
			IdleTimeout:       120 * time.Second,
		}
	}

	errCh := make(chan error, 3)
	if sshLn != nil {
		go func() {
			// The front door takes the same server and the same handlers; only the
			// transport and the authentication in front of it differ.
			serve := s.SSH.Serve
			if s.Cfg.SSHListen == config.SSHListenSocket {
				serve = s.SSH.ServeLocal
			}
			if err := serve(sshLn); err != nil {
				errCh <- fmt.Errorf("ssh serve: %w", err)
			}
		}()
	}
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

	sshDesc := "none"
	if sshLn != nil {
		sshDesc = sshLn.Addr().String()
	}
	if httpsSrv != nil {
		s.Log.Info("listening", "ssh", sshDesc, "ssh_mode", s.Cfg.SSHListen, "http", httpLn.Addr().String(),
			"https", httpsLn.Addr().String(), "data", s.Cfg.DataDir, "users", s.Identity.Snapshot().Count)
	} else {
		s.Log.Info("listening", "ssh", sshDesc, "ssh_mode", s.Cfg.SSHListen, "http", httpLn.Addr().String(),
			"data", s.Cfg.DataDir, "users", s.Identity.Snapshot().Count)
	}

	select {
	case <-ctx.Done():
		// Let the runners finish what they already hold before the sockets go away.
		// A deploy that cuts a job in its last step costs a whole second attempt.
		s.drain()
		sh, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		s.SSH.Close()
		if err := httpSrv.Shutdown(sh); err != nil {
			s.Log.Warn("http shutdown", "err", err)
		}
		if httpsSrv != nil {
			if err := httpsSrv.Shutdown(sh); err != nil {
				s.Log.Warn("https shutdown", "err", err)
			}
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

// sshListener opens the socket the configured SSH mode binds: the built-in
// listener on ssh_addr, the front door's Unix socket, or nothing at all.
func (s *Server) sshListener() (net.Listener, error) {
	switch s.Cfg.SSHListen {
	case config.SSHListenNone:
		return nil, nil
	case config.SSHListenSocket:
		created, err := ensureFrontDoorDir(s.Cfg.SSHSocket)
		if err != nil {
			return nil, err
		}
		if created {
			// The account sshd runs the forced command as is not this one, so a
			// directory private to the service account is not enough. Say so at the
			// moment it matters rather than at the first clone.
			s.Log.Warn("created the front-door socket directory; the sshd account needs access to it",
				"dir", filepath.Dir(s.Cfg.SSHSocket),
				"hint", "give the directory the group both accounts share, or see docs/deploy/linux.md#put-sshd-in-front-of-vole")
		}
		return listenFrontDoor(s.Cfg.SSHSocket)
	default:
		ln, err := net.Listen("tcp", s.Cfg.SSHAddr)
		if err != nil {
			return nil, fmt.Errorf("ssh listen %s: %w", s.Cfg.SSHAddr, err)
		}
		return ln, nil
	}
}

// ensureFrontDoorDir creates the directory the front-door socket lives in when it
// is missing, and reports whether it had to. A packaged Linux install creates it
// with the group both accounts share; a hand-run instance, including one on
// macOS, has nothing to do that, and failing with ENOENT tells the operator
// nothing. An existing directory is left exactly as it is: its group and its
// setgid bit are the installer's decision, not this process's.
func ensureFrontDoorDir(socket string) (bool, error) {
	dir := filepath.Dir(socket)
	if dir == "." || dir == string(filepath.Separator) {
		return false, nil
	}
	st, err := os.Stat(dir)
	switch {
	case err == nil:
		if !st.IsDir() {
			return false, fmt.Errorf("ssh socket directory %s is not a directory", dir)
		}
		return false, nil
	case !os.IsNotExist(err):
		return false, fmt.Errorf("ssh socket directory %s: %w", dir, err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return false, fmt.Errorf("ssh socket directory %s: %w", dir, err)
	}
	return true, nil
}

// listenFrontDoor opens the Unix socket the forced command connects to.
//
// A socket file outlives the process that made it, so a stale one is removed —
// but only after checking that nothing answers on it, because removing a live
// socket would leave a running instance unreachable.
func listenFrontDoor(path string) (net.Listener, error) {
	// Hold a lock in the socket directory across the check, removal, and bind.
	// Without it two starts could both see the same stale socket, one could bind
	// a fresh live socket, and the other could then remove that live socket
	// before binding its own.
	unlock, err := lockFrontDoor(path)
	if err != nil {
		return nil, fmt.Errorf("ssh socket %s: cannot lock for startup: %w", path, err)
	}
	defer unlock()
	for attempt := 0; ; attempt++ {
		st, err := os.Lstat(path)
		switch {
		case err == nil:
			if st.Mode()&os.ModeSocket == 0 {
				return nil, fmt.Errorf("ssh socket %s exists and is not a socket", path)
			}
			conn, dialErr := net.DialTimeout("unix", path, time.Second)
			if dialErr == nil {
				conn.Close()
				return nil, fmt.Errorf("ssh socket %s is in use by another vole serve", path)
			}
			switch {
			case errors.Is(dialErr, syscall.ECONNREFUSED), errors.Is(dialErr, syscall.ENOENT):
				// Nobody is listening: the file is stale and can be replaced.
			default:
				return nil, fmt.Errorf("ssh socket %s: cannot check whether it is in use: %w", path, dialErr)
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("ssh socket %s is stale and cannot be removed: %w", path, err)
			}
		case !errors.Is(err, os.ErrNotExist):
			return nil, fmt.Errorf("ssh socket %s: %w", path, err)
		}
		ln, err := net.Listen("unix", path)
		if err != nil {
			// Another start may have bound the path between the stale check and
			// ours. Check again instead of removing what may now be live.
			if attempt < 2 && errors.Is(err, syscall.EADDRINUSE) {
				continue
			}
			return nil, fmt.Errorf("ssh socket %s: %w", path, err)
		}
		// The service account creates it; the `git` group sshd runs the forced
		// command as connects to it. Nobody else on the host gets either.
		if err := os.Chmod(path, 0o660); err != nil {
			ln.Close()
			return nil, fmt.Errorf("ssh socket %s: %w", path, err)
		}
		return ln, nil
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
	// The watchers can be in the middle of a write when the context is cancelled;
	// let them return before closing the stores or letting a test remove the data
	// directory they were writing into.
	s.loops.Wait()
	if s.Pages != nil {
		s.Pages.Close()
	}
	if s.Runs != nil {
		_ = s.Runs.Close()
	}
	if s.Locks != nil {
		_ = s.Locks.Close()
	}
	if s.Pins != nil {
		_ = s.Pins.Close()
	}
	if s.Index != nil {
		if err := s.Index.Close(); err != nil {
			return err
		}
	}
	if s.SSHSessions != nil {
		_ = s.SSHSessions.Close()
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

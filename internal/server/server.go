// Package server wires the components together and owns the HTTP surface.
package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/rodent-software/vole/internal/auth"
	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/index"
	"github.com/rodent-software/vole/internal/repo"
	"github.com/rodent-software/vole/internal/signing"
	"github.com/rodent-software/vole/internal/transport"
	"github.com/rodent-software/vole/internal/web"
)

type Server struct {
	Cfg   *config.Config
	Repos *repo.Store
	Auth  *auth.Store
	Index *index.Store
	Proxy *transport.Proxy
	Key   *signing.Key
	Web   *web.Web
	Log   *slog.Logger
	mux   *http.ServeMux
}

func New(cfg *config.Config, binPath string, log *slog.Logger) (*Server, error) {
	if log == nil {
		log = slog.Default()
	}
	for _, d := range []string{cfg.ReposDir(), cfg.SpoolDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	as, err := auth.Open(cfg.AuthDB())
	if err != nil {
		return nil, fmt.Errorf("open auth db: %w", err)
	}
	if err := as.PruneSessions(); err != nil {
		log.Warn("prune sessions", "err", err)
	}
	ix, err := index.Open(cfg.IndexDB())
	if err != nil {
		as.Close()
		return nil, fmt.Errorf("open index: %w", err)
	}
	rs := repo.New(cfg.ReposDir(), binPath)
	key, err := signing.LoadOrCreate(cfg.InstanceKey())
	if err != nil {
		return nil, fmt.Errorf("instance key: %w", err)
	}
	if n, err := rs.InstallAllHooks(); err != nil {
		log.Warn("install hooks", "err", err)
	} else {
		log.Info("hooks installed", "repos", n)
	}

	proxy := transport.New(transport.Config{
		Root:            cfg.ReposDir(),
		Open:            rs.Open,
		Actor:           actorResolver(as),
		MaxPushBytes:    cfg.MaxPushBytes,
		MaxBlobBytes:    cfg.MaxBlobBytes,
		SpoolDir:        cfg.SpoolDir(),
		PushConcurrency: cfg.PushConcurrency,
		QueueTimeout:    cfg.QueueTimeoutDur,
		Log:             log,
	})

	wp, err := web.New(rs, as, ix, cfg)
	if err != nil {
		return nil, err
	}
	wp.Logger = func(format string, args ...any) { log.Warn(fmt.Sprintf(format, args...)) }

	s := &Server{Cfg: cfg, Repos: rs, Auth: as, Index: ix, Proxy: proxy, Key: key, Web: wp, Log: log}
	s.mux = s.routes()
	return s, nil
}

// actorResolver turns a Basic-auth pair into a username. A token may arrive as
// the password (the usual case) or as the username with an empty password,
// which some clients do.
func actorResolver(as *auth.Store) func(user, pass string) (string, error) {
	return func(user, pass string) (string, error) {
		switch {
		case len(user) > 5 && user[:5] == "vole_" && pass == "":
			u, _, err := as.AuthenticateToken(user)
			if err != nil {
				return "", err
			}
			return u.Username, nil
		case len(pass) > 5 && pass[:5] == "vole_":
			u, _, err := as.AuthenticateToken(pass)
			if err != nil {
				return "", err
			}
			return u.Username, nil
		default:
			u, err := as.Authenticate(user, pass)
			if err != nil {
				return "", err
			}
			return u.Username, nil
		}
	}
}

func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	w := s.Web

	mux.HandleFunc("GET /{$}", w.IndexPage)
	mux.HandleFunc("GET /login", w.LoginPage)
	mux.HandleFunc("POST /login", w.Login)
	mux.HandleFunc("POST /logout", w.Logout)

	mux.HandleFunc("POST /r/new", w.NewRepo)
	mux.HandleFunc("GET /r/{name}", w.Repo)
	mux.HandleFunc("GET /r/{name}/tree/{ref}/{path...}", w.Tree)
	mux.HandleFunc("GET /r/{name}/blob/{ref}/{path...}", w.Blob)
	mux.HandleFunc("GET /r/{name}/raw/{ref}/{path...}", w.Raw)
	mux.HandleFunc("GET /r/{name}/commits/{ref}", w.Commits)
	mux.HandleFunc("GET /r/{name}/settings", w.Settings)
	mux.HandleFunc("POST /r/{name}/acl", w.UpdateACL)
	mux.HandleFunc("POST /r/{name}/rename", w.RenameRepo)
	mux.HandleFunc("POST /r/{name}/delete", w.DeleteRepo)

	mux.HandleFunc("GET /healthz", func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(rw, "ok\nkey=%s\n", s.Key.Fingerprint())
	})

	// Git transport. Registered without a method so git's POSTs reach it.
	mux.Handle("/git/", s.Proxy)

	return mux
}

func (s *Server) Handler() http.Handler {
	return logging(s.Log, s.mux)
}

func (s *Server) Close() error {
	var first error
	if s.Auth != nil {
		if err := s.Auth.Close(); err != nil {
			first = err
		}
	}
	if s.Index != nil {
		if err := s.Index.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// RebuildIndex reconstructs the derived index from the repo store.
func (s *Server) RebuildIndex() (int, error) { return s.Index.Rebuild(s.Repos) }

func logging(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Git is chatty; only log the interesting requests.
		if !isGitNoise(r) {
			log.Debug("request", "method", r.Method, "path", r.URL.Path)
		}
		next.ServeHTTP(w, r)
	})
}

func isGitNoise(r *http.Request) bool {
	return len(r.URL.Path) > 5 && r.URL.Path[:5] == "/git/"
}

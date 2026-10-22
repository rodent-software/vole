// Command vole is a small software forge built on git.
//
// One binary, several modes: `serve` runs the forge, `runner` (phase 4) runs
// jobs, and `hook` is invoked by git itself on the server side.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rodent-software/vole/internal/auth"
	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/hook"
	"github.com/rodent-software/vole/internal/index"
	"github.com/rodent-software/vole/internal/repo"
	"github.com/rodent-software/vole/internal/server"
)

const version = "0.1.0-phase1"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "vole: "+err.Error())
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `vole - a small software forge built on git

Usage:
  vole serve [-config path] [-addr host:port]
  vole init [-dir path]
  vole user create <username> [-password pw]
  vole user list
  vole user token <username> [-name n] [-scope read|write] [-ttl 720h]
  vole user tokens <username>
  vole user revoke <username> <token-id>
  vole repo create <name> [-owner user] [-description text]
  vole repo list
  vole repo rename <old> <new>
  vole repo delete <name>
  vole acl show <repo>
  vole acl set <repo> <user> <none|read|write|admin>
  vole acl default <repo> <none|read|write|admin>
  vole acl protect <repo> <ref-pattern>...
  vole index rebuild
  vole hook pre-receive
  vole version
`)
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("no command given")
	}
	switch args[0] {
	case "serve":
		return cmdServe(args[1:])
	case "init":
		return cmdInit(args[1:])
	case "user":
		return cmdUser(args[1:])
	case "repo":
		return cmdRepo(args[1:])
	case "acl":
		return cmdACL(args[1:])
	case "index":
		return cmdIndex(args[1:])
	case "hook":
		return cmdHook(args[1:])
	case "version", "-v", "--version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		usage()
		return nil
	}
	usage()
	return fmt.Errorf("unknown command %q", args[0])
}

// ---------- flags ----------

type flags struct {
	cfgPath string
	rest    []string
	vals    map[string]string
}

func parseFlags(args []string, known ...string) (*flags, error) {
	f := &flags{cfgPath: "vole.toml", vals: map[string]string{}}
	set := map[string]bool{}
	for _, k := range known {
		set[k] = true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			f.rest = append(f.rest, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		val := ""
		if k, v, ok := strings.Cut(name, "="); ok {
			name, val = k, v
		} else if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			val = args[i+1]
			i++
		}
		if name == "config" {
			f.cfgPath = val
			continue
		}
		if !set[name] {
			return nil, fmt.Errorf("unknown flag -%s", name)
		}
		f.vals[name] = val
	}
	return f, nil
}

// ---------- serve ----------

func cmdServe(args []string) error {
	f, err := parseFlags(args, "addr", "log")
	if err != nil {
		return err
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		return err
	}
	if a := f.vals["addr"]; a != "" {
		cfg.Addr = a
	}
	level := slog.LevelInfo
	if f.vals["log"] == "debug" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)

	bin, err := os.Executable()
	if err != nil {
		return err
	}
	bin, _ = filepath.Abs(bin)

	srv, err := server.New(cfg, bin, log)
	if err != nil {
		return err
	}
	defer srv.Close()

	log.Info("instance key", "fingerprint", srv.Key.Fingerprint())
	if n, err := srv.Auth.CountUsers(); err == nil && n == 0 {
		log.Warn("no users yet; create one with: vole user create <name>")
	}

	// Spool files can only be orphaned by a crash, so a sweep at startup and a
	// slow sweep afterwards is enough.
	if n, err := srv.Proxy.Janitor(); err != nil {
		log.Warn("spool janitor", "err", err)
	} else if n > 0 {
		log.Info("removed orphaned spool files", "count", n)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if n, err := srv.Proxy.Janitor(); err == nil && n > 0 {
					log.Info("spool janitor", "removed", n)
				}
			}
		}
	}()

	hs := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		hs.Shutdown(sh)
	}()

	log.Info("listening", "addr", cfg.Addr, "data", cfg.DataDir)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("stopped")
	return nil
}

// ---------- init ----------

func cmdInit(args []string) error {
	f, err := parseFlags(args, "dir")
	if err != nil {
		return err
	}
	dir := f.vals["dir"]
	if dir == "" {
		dir = "."
	}
	path := filepath.Join(dir, "vole.toml")
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(config.Sample()), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s\n\nNext:\n  vole user create admin\n  vole serve\n", path)
	return nil
}

// ---------- shared open ----------

type stores struct {
	cfg   *config.Config
	repos *repo.Store
	auth  *auth.Store
	index *index.Store
}

func openStores(cfgPath string) (*stores, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	as, err := auth.Open(cfg.AuthDB())
	if err != nil {
		return nil, err
	}
	ix, err := index.Open(cfg.IndexDB())
	if err != nil {
		as.Close()
		return nil, err
	}
	bin, err := os.Executable()
	if err != nil {
		as.Close()
		ix.Close()
		return nil, err
	}
	return &stores{cfg: cfg, repos: repo.New(cfg.ReposDir(), bin), auth: as, index: ix}, nil
}

func (s *stores) Close() {
	if s.auth != nil {
		s.auth.Close()
	}
	if s.index != nil {
		s.index.Close()
	}
}

// ---------- user ----------

func cmdUser(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole user create|list|token|tokens|revoke")
	}
	sub := args[0]
	f, err := parseFlags(args[1:], "password", "name", "scope", "ttl")
	if err != nil {
		return err
	}
	st, err := openStores(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()

	switch sub {
	case "create":
		if len(f.rest) != 1 {
			return errors.New("usage: vole user create <username>")
		}
		pw := f.vals["password"]
		if pw == "" {
			pw = os.Getenv("VOLE_PASSWORD")
		}
		if pw == "" {
			return errors.New("provide a password with -password or VOLE_PASSWORD")
		}
		if _, err := st.auth.CreateUser(f.rest[0], pw); err != nil {
			return err
		}
		if st.cfg.IsAdmin(f.rest[0]) {
			fmt.Printf("created %s (instance admin)\n", f.rest[0])
		} else {
			fmt.Printf("created %s\n", f.rest[0])
		}
		return nil

	case "list":
		users, err := st.auth.ListUsers()
		if err != nil {
			return err
		}
		for _, u := range users {
			tag := ""
			if st.cfg.IsAdmin(u.Username) {
				tag = " (admin)"
			}
			if u.Disabled {
				tag += " (disabled)"
			}
			fmt.Printf("%-24s %s%s\n", u.Username, u.Created.Format(time.RFC3339), tag)
		}
		return nil

	case "token":
		if len(f.rest) != 1 {
			return errors.New("usage: vole user token <username> [-name n] [-scope read|write] [-ttl 720h]")
		}
		u, err := st.auth.UserByName(f.rest[0])
		if err != nil {
			return err
		}
		scope := f.vals["scope"]
		if scope == "" {
			scope = "write"
		}
		name := f.vals["name"]
		if name == "" {
			name = "default"
		}
		var ttl time.Duration
		if v := f.vals["ttl"]; v != "" {
			ttl, err = time.ParseDuration(v)
			if err != nil {
				return fmt.Errorf("ttl: %w", err)
			}
		}
		plain, tok, err := st.auth.CreateToken(u.ID, name, scope, ttl)
		if err != nil {
			return err
		}
		fmt.Printf("token: %s\n", plain)
		fmt.Printf("id:    %s (scope %s)\n", tok.ID, tok.Scope)
		fmt.Println("\nThis is the only time the token is shown. Use it as the password when pushing.")
		return nil

	case "tokens":
		if len(f.rest) != 1 {
			return errors.New("usage: vole user tokens <username>")
		}
		u, err := st.auth.UserByName(f.rest[0])
		if err != nil {
			return err
		}
		toks, err := st.auth.ListTokens(u.ID)
		if err != nil {
			return err
		}
		for _, t := range toks {
			exp := "never"
			if t.Expires != nil {
				exp = t.Expires.Format(time.RFC3339)
			}
			fmt.Printf("%-24s %-8s exp=%-20s %s\n", t.ID, t.Scope, exp, t.Name)
		}
		return nil

	case "revoke":
		if len(f.rest) != 2 {
			return errors.New("usage: vole user revoke <username> <token-id>")
		}
		u, err := st.auth.UserByName(f.rest[0])
		if err != nil {
			return err
		}
		if err := st.auth.RevokeToken(u.ID, f.rest[1]); err != nil {
			return err
		}
		fmt.Println("revoked")
		return nil
	}
	return fmt.Errorf("unknown user subcommand %q", sub)
}

// ---------- repo ----------

func cmdRepo(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole repo create|list|rename|delete")
	}
	sub := args[0]
	f, err := parseFlags(args[1:], "owner", "description")
	if err != nil {
		return err
	}
	st, err := openStores(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()

	switch sub {
	case "create":
		if len(f.rest) != 1 {
			return errors.New("usage: vole repo create <name> -owner <user>")
		}
		owner := f.vals["owner"]
		if owner == "" {
			return errors.New("-owner is required: it becomes the repository's first admin")
		}
		if _, err := st.auth.UserByName(owner); err != nil {
			return fmt.Errorf("owner %q: %w", owner, err)
		}
		m, err := st.repos.Create(f.rest[0], owner, f.vals["description"])
		if err != nil {
			return err
		}
		if err := st.index.Upsert(m); err != nil {
			return err
		}
		fmt.Printf("created %s (id %s)\n", m.Name, m.ID)
		return nil

	case "list":
		repos, err := st.repos.List()
		if err != nil {
			return err
		}
		for _, m := range repos {
			a, _ := m.ACL()
			fmt.Printf("%-32s id=%s principals=%d default=%s\n", m.Name, m.ID, len(a.Entries), a.Default)
		}
		return nil

	case "rename":
		if len(f.rest) != 2 {
			return errors.New("usage: vole repo rename <old> <new>")
		}
		old, err := st.repos.Open(f.rest[0])
		if err != nil {
			return err
		}
		if err := st.repos.Rename(f.rest[0], f.rest[1]); err != nil {
			return err
		}
		_ = st.index.Remove(old.ID)
		if m, err := st.repos.Open(f.rest[1]); err == nil {
			_ = st.index.Upsert(m)
		}
		fmt.Printf("renamed %s -> %s\n", f.rest[0], f.rest[1])
		return nil

	case "delete":
		if len(f.rest) != 1 {
			return errors.New("usage: vole repo delete <name>")
		}
		if err := st.repos.Delete(f.rest[0]); err != nil {
			return err
		}
		if e, err := st.index.Get(f.rest[0]); err == nil {
			_ = st.index.Remove(e.ID)
		}
		fmt.Println("deleted")
		return nil
	}
	return fmt.Errorf("unknown repo subcommand %q", sub)
}

// ---------- acl ----------

func cmdACL(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole acl show|set|default|protect")
	}
	sub := args[0]
	f, err := parseFlags(args[1:])
	if err != nil {
		return err
	}
	st, err := openStores(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()

	if len(f.rest) == 0 {
		return errors.New("repository name required")
	}
	m, err := st.repos.Open(f.rest[0])
	if err != nil {
		return err
	}
	a, err := m.ACL()
	if err != nil {
		return err
	}

	switch sub {
	case "show":
		fmt.Printf("repo:    %s\n", m.Name)
		fmt.Printf("default: %s\n", a.Default)
		for _, p := range a.Principals() {
			fmt.Printf("  %-24s %s\n", p, a.Entries[p])
		}
		if len(a.Protected) > 0 {
			fmt.Printf("protected: %s\n", strings.Join(a.Protected, ", "))
		}
		return nil

	case "set":
		if len(f.rest) != 3 {
			return errors.New("usage: vole acl set <repo> <user> <none|read|write|admin>")
		}
		if err := a.SetEntry(f.rest[1], f.rest[2]); err != nil {
			return err
		}
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.index.Upsert(m)
		fmt.Printf("%s: %s\n", f.rest[1], strings.ToLower(f.rest[2]))
		return nil

	case "default":
		if len(f.rest) != 2 {
			return errors.New("usage: vole acl default <repo> <none|read|write|admin>")
		}
		a.Default = strings.ToLower(f.rest[1])
		if _, err := parseRoleOrErr(f.rest[1]); err != nil {
			return err
		}
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.index.Upsert(m)
		fmt.Printf("default: %s\n", a.Default)
		return nil

	case "protect":
		if len(f.rest) < 2 {
			return errors.New("usage: vole acl protect <repo> <ref-pattern>...")
		}
		a.Protected = f.rest[1:]
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.index.Upsert(m)
		fmt.Printf("protected: %s\n", strings.Join(a.Protected, ", "))
		return nil
	}
	return fmt.Errorf("unknown acl subcommand %q", sub)
}

func parseRoleOrErr(s string) (int, error) {
	switch strings.ToLower(s) {
	case "none", "read", "write", "admin":
		return 0, nil
	}
	return 0, fmt.Errorf("unknown role %q", s)
}

// ---------- index ----------

func cmdIndex(args []string) error {
	if len(args) == 0 || args[0] != "rebuild" {
		return errors.New("usage: vole index rebuild")
	}
	f, err := parseFlags(args[1:])
	if err != nil {
		return err
	}
	st, err := openStores(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()
	n, err := st.index.Rebuild(st.repos)
	if err != nil {
		return err
	}
	fmt.Printf("index rebuilt: %d repo(s)\n", n)
	return nil
}

// ---------- hook ----------

// cmdHook runs inside a git push. It must never be optimistic: anything it
// cannot verify is a rejection.
func cmdHook(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole hook pre-receive")
	}
	if args[0] != "pre-receive" {
		return fmt.Errorf("unknown hook %q", args[0])
	}
	dir := os.Getenv("GIT_DIR")
	if dir == "" {
		dir = "."
	}
	maxBlob := int64(0)
	if v := os.Getenv("VOLE_MAX_BLOB"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			maxBlob = n
		}
	}
	code := hook.PreReceive(hook.Config{
		RepoDir:      dir,
		Actor:        os.Getenv("VOLE_ACTOR"),
		MaxBlobBytes: maxBlob,
		In:           os.Stdin,
		Out:          os.Stderr,
	})
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

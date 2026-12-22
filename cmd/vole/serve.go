package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/internal/secure"
	"rodent.software/vole/server"
)

// ---------- serve ----------

var serveGroup = &group{
	Name:    "serve",
	Summary: "run the forge: SSH, Git over HTTP, and the web interface",
	Flags: []flagSpec{
		configFlag(),
		{long: "log", arg: "<level>", desc: "log level: debug, or the default info"},
		{long: "log-file", arg: "<path>", desc: "append the log to this file instead of stderr, which a service needs"},
	},
	Subs: []subcommand{{
		Synopsis: "serve [--config <path>] [--log <level>] [--log-file <path>]",
		Flags:    []string{"config", "log", "log-file"},
		Notes: []string{
			"The listeners come from vole.toml: SSH for authenticated Git writes, HTTP\n" +
				"for the web and anonymous clone. It runs in the foreground and stops on\n" +
				"interrupt; under the Windows service manager it stops on the manager's\n" +
				"request instead.",
		},
	}},
	See: []seeAlso{{"Configuration", "configuration.md"}, {"Deploy on Linux", "deploy/linux.md"}},
}

func cmdServe(args []string) error {
	f, err := parseFlags(args, serveGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(serveGroup))
		return nil
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
	// Dispatch to the service manager before anything is opened: the SCM has a
	// deadline for the dispatcher, and a large instance's database is not something
	// to load inside it.
	if handled, err := serveAsWindowsService(f); handled {
		return err
	}
	sess, err := openServe(f)
	if err != nil {
		return err
	}
	defer sess.close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return sess.srv.Run(ctx)
}

// serveSession is one serve run: the server and everything that has to be closed
// after it. A console run and a service run differ in who cancels the context,
// not in what is started.
type serveSession struct {
	srv   *server.Server
	log   *slog.Logger
	close func()
}

func openServe(f *flags) (*serveSession, error) {
	level := slog.LevelInfo
	switch f.one("log") {
	case "", "info":
	case "debug":
		level = slog.LevelDebug
	default:
		return nil, usagef("--log must be info or debug")
	}
	// Before anything is created: SQLite, git, the spool, and the ACME client all
	// write files this process's umask decides the mode of. A packaged Linux
	// install gets this from the unit; launchd has no equivalent.
	secure.Restrict()

	var sink io.Writer = os.Stderr
	var closers []func()
	if path := f.one("log-file"); path != "" {
		// A service has no stderr, so its log is a file. Creating the containing
		// directory goes through the secret store like every other file the
		// instance owns.
		if dir := filepath.Dir(path); dir != "." && dir != string(filepath.Separator) {
			if err := secure.Mkdir(dir); err != nil {
				return nil, err
			}
		}
		w, err := secure.OpenAppend(path)
		if err != nil {
			return nil, err
		}
		sink = w
		closers = append(closers, func() { _ = w.Close() })
	}
	log := slog.New(slog.NewTextHandler(sink, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)

	cfg, err := config.LoadForServe(config.ResolvePath(f.cfgPath))
	if err != nil {
		closeAll(closers)
		return nil, err
	}
	bin, err := os.Executable()
	if err != nil {
		closeAll(closers)
		return nil, err
	}
	bin, _ = filepath.Abs(bin)

	srv, err := server.New(cfg, bin, log)
	if err != nil {
		closeAll(closers)
		return nil, err
	}
	if n := srv.Identity.Snapshot().Count; n == 0 {
		log.Warn("no accounts yet; add one with: vole admin account create <name> --key ~/.ssh/id_ed25519.pub")
	}
	return &serveSession{srv: srv, log: log, close: func() {
		srv.Close()
		closeAll(closers)
	}}, nil
}

func closeAll(closers []func()) {
	for _, close := range closers {
		close()
	}
}

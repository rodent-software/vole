package main

import (
	"context"
	"fmt"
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
	},
	Subs: []subcommand{{
		Synopsis: "serve [--config <path>] [--log <level>]",
		Flags:    []string{"config", "log"},
		Notes: []string{
			"The listeners come from vole.toml: SSH for authenticated Git writes, HTTP\n" +
				"for the web and anonymous clone. It runs in the foreground and stops on\n" +
				"interrupt.",
		},
	}},
	See: []seeAlso{{"Configuration", "configuration.md"}, {"Deploying", "deploy/index.md"}},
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
	// Before anything is created: SQLite, git, the spool, and the ACME client all
	// write files this process's umask decides the mode of. A packaged Linux
	// install gets this from the unit; launchd has no equivalent.
	secure.Restrict()
	cfg, err := config.Load(config.ResolvePath(f.cfgPath))
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	switch f.one("log") {
	case "", "info":
	case "debug":
		level = slog.LevelDebug
	default:
		return usagef("--log must be info or debug")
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

	if n := srv.Identity.Snapshot().Count; n == 0 {
		log.Warn("no accounts yet; add one with: vole admin account create <name> --key ~/.ssh/id_ed25519.pub")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.Run(ctx)
}

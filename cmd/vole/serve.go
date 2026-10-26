package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/rodent-software/vole/forge/config"
	"github.com/rodent-software/vole/server"
)

// ---------- serve ----------

const serveUsage = `usage: vole serve [--config <path>] [--log debug]`

func cmdServe(args []string) error {
	f, err := parseFlags(args, configFlag(), flagSpec{long: "log"})
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, serveUsage)
		return nil
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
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

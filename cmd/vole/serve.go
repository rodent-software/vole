package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/rodent-software/vole/forge/config"
	"github.com/rodent-software/vole/server"
)

// ---------- serve ----------

func cmdServe(args []string) error {
	f, err := parseFlags(args, configFlag(), flagSpec{long: "log"})
	if err != nil {
		return err
	}
	cfg, err := config.Load(config.ResolvePath(f.cfgPath))
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	if f.one("log") == "debug" {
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

	if n := srv.Identity.Snapshot().Count; n == 0 {
		log.Warn("no users yet; add one with: vole admin user create <name> --key ~/.ssh/id_ed25519.pub")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.Run(ctx)
}

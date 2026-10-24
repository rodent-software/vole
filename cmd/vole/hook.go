package main

import (
	"errors"
	"os"
	"strconv"

	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/server/hook"
)

// ---------- hook ----------

// cmdHook runs inside a git push. It must never be optimistic: anything it
// cannot verify is a rejection.
func cmdHook(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole hook pre-receive|post-receive")
	}
	dir := os.Getenv("GIT_DIR")
	if dir == "" {
		dir = "."
	}
	if args[0] == "post-receive" {
		hook.PostReceive(hook.Config{
			RepoDir:   dir,
			Actor:     os.Getenv("VOLE_ACTOR"),
			ActorID:   os.Getenv("VOLE_ACTOR_ID"),
			AuditPath: os.Getenv("VOLE_AUDIT"),
			SpoolDir:  os.Getenv("VOLE_SPOOL"),
			In:        os.Stdin,
			Out:       os.Stderr,
		})
		return nil
	}
	if args[0] != "pre-receive" {
		return usagef("unknown hook %q", args[0])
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
		ActorID:      os.Getenv("VOLE_ACTOR_ID"),
		MaxBlobBytes: maxBlob,
		LFS:          lfsFromEnv(),
		LFSWarnBytes: envInt("VOLE_LFS_WARN"),
		AuditPath:    os.Getenv("VOLE_AUDIT"),
		UsersDB:      os.Getenv("VOLE_USERS_DB"),
		RunsDB:       os.Getenv("VOLE_RUNS_DB"),
		In:           os.Stdin,
		Out:          os.Stderr,
	})
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

// lfsFromEnv opens the instance's LFS store for the hook. The hook is a
// short-lived process, so an existing store is referenced, never created: a push
// must not be the reason an empty store directory appears.
func lfsFromEnv() *lfs.Store {
	dir := os.Getenv("VOLE_LFS_DIR")
	if dir == "" {
		return nil
	}
	return lfs.New(dir, envInt("VOLE_LFS_MAX"))
}

func envInt(key string) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return 0
}

package main

import (
	"os"
	"strconv"

	"rodent.software/vole/core/lfs"
	"rodent.software/vole/server/hook"
)

// ---------- hook ----------

var hookGroup = &group{
	Name:    "hook",
	Summary: "the pre-receive and post-receive hooks Vole installs in a repository",
	Subs: []subcommand{{
		Synopsis: "hook pre-receive|post-receive",
		Notes:    []string{"Installed in each repository's hooks directory and run by git, not by hand.\nAnything the pre-receive hook cannot verify is a rejected push."},
	}},
}

// cmdHook runs inside a git push. It must never be optimistic: anything it
// cannot verify is a rejection.
func cmdHook(args []string) error {
	if len(args) == 0 {
		return usageErr{msg: "usage: vole hook pre-receive|post-receive"}
	}
	dir := os.Getenv("GIT_DIR")
	if dir == "" {
		dir = "."
	}
	if args[0] == "post-receive" {
		hook.PostReceive(hook.Config{
			RepoDir:   dir,
			Actor:     os.Getenv("VOLE_ACTOR"),
			AuditPath: os.Getenv("VOLE_AUDIT"),
			SpoolDir:  os.Getenv("VOLE_SPOOL"),
			RepoID:    os.Getenv("VOLE_REPO_ID"),
			IndexDB:   os.Getenv("VOLE_INDEX_DB"),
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
	instanceDB := os.Getenv("VOLE_INSTANCE_DB")
	runsDB := os.Getenv("VOLE_RUNS_DB")
	if runsDB == "" {
		runsDB = instanceDB
	}
	code := hook.PreReceive(hook.Config{
		RepoDir:            dir,
		Actor:              os.Getenv("VOLE_ACTOR"),
		KeyID:              os.Getenv("VOLE_KEY_ID"),
		PagesRef:           os.Getenv("VOLE_PAGES_REF"),
		MaxBlobBytes:       maxBlob,
		MaxRefs:            int(envInt("VOLE_MAX_REFS")),
		MaxMetadataEntries: int(envInt("VOLE_MAX_METADATA_ENTRIES")),
		MaxMetadataBytes:   envInt("VOLE_MAX_METADATA_BYTES"),
		MaxRepoBytes:       envInt("VOLE_MAX_REPO_BYTES"),
		MaxLFSBytes:        envInt("VOLE_MAX_LFS_BYTES"),
		RepoID:             os.Getenv("VOLE_REPO_ID"),
		LFS:                lfsFromEnv(),
		LFSWarnBytes:       envInt("VOLE_LFS_WARN"),
		AuditPath:          os.Getenv("VOLE_AUDIT"),
		InstanceDB:         instanceDB,
		RunsDB:             runsDB,
		In:                 os.Stdin,
		Out:                os.Stderr,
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

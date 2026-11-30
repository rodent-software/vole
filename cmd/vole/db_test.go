package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDBBackupWritesTheAuthoritativeDatabase: one command covers the file an
// operator must restore, and it leaves the derived index out because
// `vole admin index rebuild` recreates it.
func TestDBBackupWritesTheAuthoritativeDatabase(t *testing.T) {
	dir := t.TempDir()
	if err := cmdInit([]string{"--dir", dir}); err != nil {
		t.Fatalf("init: %v", err)
	}
	cfgPath := filepath.Join(dir, "vole.toml")
	out := filepath.Join(t.TempDir(), "backup")

	if err := cmdDB([]string{"--config", cfgPath, "backup", out}); err != nil {
		t.Fatalf("db backup: %v", err)
	}

	copied := filepath.Join(out, "instance.db")
	st, err := os.Stat(copied)
	if err != nil {
		t.Fatalf("the instance database was not copied: %v", err)
	}
	// The copy holds keys and passkey hashes, so it is created for the owner only.
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Fatalf("backup mode = %o, want 600", perm)
	}
	if _, err := os.Stat(filepath.Join(out, "index.db")); err == nil {
		t.Fatal("the derived index was copied")
	}
	if _, err := os.Stat(filepath.Join(out, "runs.db")); err == nil {
		t.Fatal("the removed run queue file was copied")
	}
	if _, err := os.Stat(filepath.Join(out, "secrets.db")); err == nil {
		t.Fatal("the removed secret store file was copied")
	}
}

// TestAccountBackupPointsAtDBBackup pins the one redirect: the old spelling is
// not a hidden alias, and the hint has to come from the check that rejects it,
// not a dispatch case that can never be reached.
func TestAccountBackupPointsAtDBBackup(t *testing.T) {
	err := cmdAccount([]string{"backup", "/tmp/unused.db"})
	if err == nil {
		t.Fatal("account backup was accepted")
	}
	if !strings.Contains(err.Error(), "vole admin db backup") {
		t.Fatalf("account backup error = %v, want the new command", err)
	}
}

func TestDBRejectsAnUnknownCommand(t *testing.T) {
	dir := t.TempDir()
	if err := cmdInit([]string{"--dir", dir}); err != nil {
		t.Fatalf("init: %v", err)
	}
	err := cmdDB([]string{"--config", filepath.Join(dir, "vole.toml"), "vacuum"})
	if err == nil {
		t.Fatal("db accepted an unknown command")
	}
}

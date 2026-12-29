package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAccountListHidesRetiredByDefault(t *testing.T) {
	cfg := newInstance(t, "alice")
	key := writePublicKey(t)
	if err := cmdAccount([]string{"create", "bob", "--key", key, "--config", cfg}); err != nil {
		t.Fatalf("create bob: %v", err)
	}

	out := captureStdout(t, func() error { return cmdAccount([]string{"list", "--config", cfg}) })
	if !strings.Contains(out, "alice") || !strings.Contains(out, "bob") {
		t.Fatalf("active account list = %q", out)
	}

	if err := cmdAccount([]string{"retire", "bob", "--config", cfg}); err != nil {
		t.Fatalf("retire bob: %v", err)
	}

	out = captureStdout(t, func() error { return cmdAccount([]string{"list", "--config", cfg}) })
	if strings.Contains(out, "bob") || !strings.Contains(out, "alice") {
		t.Fatalf("default account list showed a retired account: %q", out)
	}

	all := captureStdout(t, func() error { return cmdAccount([]string{"list", "--all", "--config", cfg}) })
	if !strings.Contains(all, "bob") || !strings.Contains(all, "retired") {
		t.Fatalf("account list --all did not include the retired account: %q", all)
	}
}

func TestAccountListEmptyAndAllRetiredInstance(t *testing.T) {
	root := filepath.Join(t.TempDir(), "vole")
	if err := cmdInit([]string{"--dir", root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	cfg := filepath.Join(root, "vole.toml")
	out := captureStdout(t, func() error { return cmdAccount([]string{"list", "--config", cfg}) })
	if strings.TrimSpace(out) != "no accounts" {
		t.Fatalf("empty account list = %q", out)
	}

	key := writePublicKey(t)
	if err := cmdAccount([]string{"create", "alice", "--key", key, "--config", cfg}); err != nil {
		t.Fatalf("create alice: %v", err)
	}
	if err := cmdAccount([]string{"retire", "alice", "--config", cfg}); err != nil {
		t.Fatalf("retire alice: %v", err)
	}
	out = captureStdout(t, func() error { return cmdAccount([]string{"list", "--config", cfg}) })
	if !strings.Contains(out, "no active accounts") {
		t.Fatalf("all-retired account list = %q", out)
	}
}

//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"rodent.software/vole/forge/config"
)

// TestStateNames covers the mapping the status and wait paths print; a wrong
// name here is how "the service is 4" reaches an operator.
func TestStateNames(t *testing.T) {
	for state, want := range map[uint32]string{
		windows.SERVICE_STOPPED:       "stopped",
		windows.SERVICE_START_PENDING: "starting",
		windows.SERVICE_STOP_PENDING:  "stopping",
		windows.SERVICE_RUNNING:       "running",
		windows.SERVICE_PAUSED:        "paused",
	} {
		if got := stateName(state); got != want {
			t.Errorf("stateName(%d) = %q, want %q", state, got, want)
		}
	}
}

// TestLookupSIDResolvesAnAccount exercises the buffer sizing in lookupSID against
// an account that always exists, so the SCM path is not the first caller.
func TestLookupSIDResolvesAnAccount(t *testing.T) {
	sid, err := lookupSID(`NT AUTHORITY\SYSTEM`)
	if err != nil {
		t.Fatal(err)
	}
	if !sid.IsWellKnown(windows.WinLocalSystemSid) {
		t.Fatalf("lookupSID(SYSTEM) = %s, want the local system SID", sid)
	}
}

// TestEnsureServiceConfigWritesAUsableDefault covers the file the MSI and
// install.ps1 depend on: install runs without arguments, so a missing config has
// to become a valid one with absolute paths.
func TestEnsureServiceConfigWritesAUsableDefault(t *testing.T) {
	t.Setenv("ProgramData", t.TempDir())
	path := defaultServiceConfigPath()
	created, err := ensureServiceConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("a missing configuration was reported as already present")
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("the written configuration does not load: %v", err)
	}
	if !filepath.IsAbs(cfg.DataDir) {
		t.Fatalf("data_dir = %q, want an absolute path", cfg.DataDir)
	}
	if cfg.DataDir != filepath.Join(filepath.Dir(path), "data") {
		t.Fatalf("data_dir = %q, want it beside the configuration", cfg.DataDir)
	}
	if cfg.SSHListen != config.SSHListenTCP {
		t.Fatalf("ssh_listen = %q, want the built-in listener", cfg.SSHListen)
	}

	// An existing file is never overwritten: an operator's configuration is not
	// the installer's to replace.
	if err := os.WriteFile(path, []byte("data_dir = 'C:\\\\elsewhere'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	created, err = ensureServiceConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Fatal("an existing configuration was overwritten")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "data_dir = 'C:\\\\elsewhere'\n" {
		t.Fatalf("the existing configuration changed: %q, %v", data, err)
	}
}

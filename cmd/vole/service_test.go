//go:build !windows

package main

import (
	"strings"
	"testing"
)

// TestServiceIsWindowsOnly pins the answer a unix user gets. The verbs are in the
// command table everywhere so the generated reference does not depend on the
// platform that built the binary, but the service manager is Windows's business.
func TestServiceIsWindowsOnly(t *testing.T) {
	err := cmdService([]string{"status"})
	if err == nil {
		t.Fatal("vole service status succeeded outside Windows")
	}
	if !strings.Contains(err.Error(), "Windows") {
		t.Fatalf("the error does not say the command is Windows-only: %v", err)
	}
}

// TestServiceRejectsFlagsTheSubcommandDoesNotTake keeps the shared decode table
// honest: `service status` reads no options, so a config path is a mistake
// rather than something to ignore.
func TestServiceRejectsFlagsTheSubcommandDoesNotTake(t *testing.T) {
	if err := cmdService([]string{"status", "--config", "vole.toml"}); err == nil {
		t.Fatal("service status accepted --config")
	}
}

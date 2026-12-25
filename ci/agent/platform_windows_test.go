//go:build windows

package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWindowsFileLockAndDiskSpace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := lockExclusive(f, true); err != nil {
		t.Fatalf("first lock: %v", err)
	}
	second, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := lockExclusive(second, true); err == nil {
		t.Fatal("second exclusive non-blocking lock succeeded")
	}
	if err := unlockFile(f); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	if err := lockExclusive(second, true); err != nil {
		t.Fatalf("lock after unlock: %v", err)
	}
	if err := unlockFile(second); err != nil {
		t.Fatalf("second unlock: %v", err)
	}
	available, err := freeBytes(dir)
	if err != nil || available <= 0 {
		t.Fatalf("freeBytes = %d, %v", available, err)
	}
	if _, err := freeBytes(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("freeBytes on a missing directory succeeded")
	}
}

func TestWindowsProcessGroupHelpers(t *testing.T) {
	cmd := exec.Command("cmd.exe", "/c", "timeout /t 5 /nobreak")
	newProcessGroup(cmd)
	if err := killProcessGroup(cmd); err != nil {
		t.Fatalf("kill with nil process = %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start helper process: %v", err)
	}
	if err := killProcessGroup(cmd); err != nil {
		t.Fatalf("kill process group = %v", err)
	}
	_ = cmd.Wait()
}

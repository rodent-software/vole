//go:build linux

package paca

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestLinuxGuestHardeningMakesCredentialRootOnly runs the exact setup script
// against a temporary filesystem tree. It mimics a host-backed share whose
// files are owned by uid 65534 with 0600 modes, plus Paca's read-only secret
// staging, then checks that the contract holds and uid 65534 cannot read the
// credential or secrets while root can.
func TestLinuxGuestHardeningMakesCredentialRootOnly(t *testing.T) {
	if syscall.Geteuid() != 0 {
		t.Skip("needs root to set root ownership and test an unprivileged uid")
	}
	root := t.TempDir()
	// Make the simulated guest root traversable so the unprivileged check
	// tests the protected paths, not the test directory.
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "run", "vole"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "tmp"), 0o1777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, "tmp"), 0o1777); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "proc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "proc", "mounts"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	const credential = "PRIVATE-KEY-CONTENT"
	const secret = "LINUX-SECRET-VALUE"
	idBot := filepath.Join(root, "run", "vole", "id_bot")
	known := filepath.Join(root, "run", "vole", "known_hosts")
	event := filepath.Join(root, "run", "vole", "event.json")
	for path, data := range map[string]string{
		idBot: credential + "\n",
		known: "forge.example ssh-ed25519 AAAA\n",
		event: `{"event":"push"}`,
	} {
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	secretSource := filepath.Join(root, "paca", "secrets", "paca-secret-vole-secrets", "vole-secrets")
	if err := os.MkdirAll(filepath.Dir(secretSource), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretSource, []byte("export TOKEN='"+secret+"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Simulate the host uid exposed by Paca's share to the guest.
	for _, path := range []string{idBot, known, event, secretSource} {
		if err := os.Chown(path, 65534, 65534); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	secretsFile := filepath.Join(root, "tmp", "vole-secrets.env")
	if err := os.Symlink(secretSource, secretsFile); err != nil {
		t.Fatal(err)
	}

	script := linuxGuestHardeningScript(root, true)
	cmd := exec.Command("/bin/sh", "-c", script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hardening script: %v\n%s\n%s", err, out, script)
	}

	check := func(path string, mode os.FileMode) {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != mode {
			t.Fatalf("%s mode = %04o, want %04o", path, info.Mode().Perm(), mode)
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 || st.Gid != 0 {
			t.Fatalf("%s owner = %v, want root:root", path, info.Sys())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("%s is still a symlink", path)
		}
	}
	check(filepath.Join(root, "run", "vole"), 0o700)
	check(idBot, 0o600)
	check(event, 0o600)
	check(known, 0o644)
	check(secretsFile, 0o600)
	if _, err := os.Lstat(filepath.Join(root, "paca", "secrets")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Paca secret staging tree was not removed: %v", err)
	}

	// Root can still read both files.
	for path, want := range map[string]string{
		idBot:       credential,
		secretsFile: "export TOKEN='" + secret + "'",
	} {
		out, err := exec.Command("/bin/cat", path).CombinedOutput()
		if err != nil || !strings.Contains(string(out), want) {
			t.Fatalf("root could not read %s: %v: %q", path, err, out)
		}
	}
	// An unprivileged uid must not be able to read either path.
	for _, path := range []string{idBot, secretsFile} {
		cmd := exec.Command("/bin/cat", path)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Credential: &syscall.Credential{Uid: 65534, Gid: 65534, Groups: []uint32{}},
		}
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatalf("uid 65534 read %s: %q", path, out)
		}
	}
}

package server_test

// The deployment baseline, checked the way an operator would: look at the modes
// of everything a fresh instance creates and refuse to be surprised by one.

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/rodent-software/vole/server"
)

// TestFreshInstanceCreatesNoReadableSecrets is the acceptance criterion for a
// new install: the roster, the host key and the audit log are for the service
// account, not for everyone with a shell.
func TestFreshInstanceCreatesNoReadableSecrets(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	// A privileged operation, so the audit log exists and is written by the code
	// that will write it in production.
	f.addWriter(t)

	paths := []string{
		f.cfg.DataDir,
		f.cfg.UsersDB(),
		f.cfg.IndexDB(),
		f.cfg.RunsDB(),
		f.cfg.SSHHostKey(),
		f.cfg.AuditLog(),
	}
	for _, path := range paths {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		mode := st.Mode().Perm()
		if st.IsDir() {
			if mode&0o007 != 0 {
				t.Errorf("%s is %04o: world-accessible", path, mode)
			}
			continue
		}
		if mode&0o077 != 0 {
			t.Errorf("%s is %04o: readable beyond the service account", path, mode)
		}
	}
}

// TestUpgradedInstanceHasItsSecretsTightened covers the instance that already
// existed: the files are there, and they were created 0644.
func TestUpgradedInstanceHasItsSecretsTightened(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addWriter(t)

	for _, path := range []string{f.cfg.UsersDB(), f.cfg.SSHHostKey(), f.cfg.AuditLog()} {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Starting the instance is what tightens them, so build a second server over
	// the same directory the way a restart does.
	restarted, err := server.New(f.cfg, binPath, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("restart refused to start over an instance with loose modes: %v", err)
	}
	t.Cleanup(func() { restarted.Close() })

	for _, path := range []string{f.cfg.UsersDB(), f.cfg.SSHHostKey(), f.cfg.AuditLog()} {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if mode := st.Mode().Perm(); mode&0o077 != 0 {
			t.Errorf("%s is %04o after a restart", path, mode)
		}
	}
}

// TestBackupIsNotWorldReadable: `vole admin account backup` writes every account,
// key and passkey to a path the operator chooses, so the copy needs the mode the
// original has.
func TestBackupIsNotWorldReadable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addWriter(t)

	dst := filepath.Join(t.TempDir(), "roster.db")
	if err := f.srv.Identity.Backup(dst); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if mode := st.Mode().Perm(); mode&0o077 != 0 {
		t.Fatalf("%s is %04o: the backup is readable beyond its owner", dst, mode)
	}
}

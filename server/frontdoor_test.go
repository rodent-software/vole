package server

// The front door's socket is created by the service and used by the `git` account
// sshd runs, so its mode and its lifecycle are part of the trust boundary. A stale
// file must not stop a restart, and a live one must not be stolen.

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// shortDir returns a directory short enough for a Unix socket path.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "vole-fd-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestFrontDoorSocketIsPrivateAndReplaceable(t *testing.T) {
	t.Parallel()
	path := filepath.Join(shortDir(t), "ssh.sock")

	ln, err := listenFrontDoor(path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// The service account and the `git` group may reach it; nobody else.
	if got := st.Mode().Perm(); got != 0o660 {
		t.Errorf("socket mode is %o, want 660", got)
	}
	// A second instance must not take a live socket.
	if second, err := listenFrontDoor(path); err == nil {
		second.Close()
		t.Error("a live socket was taken over")
	}
	ln.Close()

	// A socket file whose listener is gone is in the way of the next start, and
	// Close removes it — so make one that survives, the way a killed process would.
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatalf("stale listen: %v", err)
	}
	stale.SetUnlinkOnClose(false)
	stale.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the stale socket is missing: %v", err)
	}
	replace, err := listenFrontDoor(path)
	if err != nil {
		t.Fatalf("a stale socket was not replaced: %v", err)
	}
	replace.Close()

	// Something that is not a socket is never removed: it is somebody's file.
	file := filepath.Join(shortDir(t), "not-a-socket")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenFrontDoor(file); err == nil || !strings.Contains(err.Error(), "not a socket") {
		t.Errorf("a regular file was treated as a socket: %v", err)
	}
}

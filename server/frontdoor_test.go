package server

// The front door's socket is created by the service and used by the `git` account
// sshd runs, so its mode and its lifecycle are part of the trust boundary. A stale
// file must not stop a restart, and a live one must not be stolen.

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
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

// TestFrontDoorCreatesItsDirectory is the hand-run instance: nothing has created
// /run/vole, and failing with ENOENT says nothing an operator can act on. The
// directory that does exist is left alone, because its group and setgid bit are
// the installer's decision.
func TestFrontDoorCreatesItsDirectory(t *testing.T) {
	t.Parallel()
	base := shortDir(t)

	socket := filepath.Join(base, "run", "ssh.sock")
	created, err := ensureFrontDoorDir(socket)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !created {
		t.Error("a missing socket directory was not reported as created")
	}
	dir := filepath.Join(base, "run")
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0o750 {
		t.Errorf("socket directory mode is %o, want 750", got)
	}
	again, err := ensureFrontDoorDir(socket)
	if err != nil || again {
		t.Errorf("an existing socket directory was touched: created=%v err=%v", again, err)
	}

	// A file where the directory should be is somebody's file, not a directory to
	// replace.
	notDir := filepath.Join(shortDir(t), "run")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureFrontDoorDir(filepath.Join(notDir, "ssh.sock")); err == nil ||
		!strings.Contains(err.Error(), "not a directory") {
		t.Errorf("a file in the socket directory's place was not refused: %v", err)
	}
}

func TestFrontDoorSocketIsPrivateAndReplaceable(t *testing.T) {
	t.Parallel()
	path := filepath.Join(shortDir(t), "ssh.sock")

	ln, err := listenFrontDoor(path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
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
	// The refused instance's probe is queued on ln. Accept it before closing the
	// listener so the close is not leaving an unaccepted connection behind.
	ul, ok := ln.(*net.UnixListener)
	if !ok {
		t.Fatalf("listener type = %T, want *net.UnixListener", ln)
	}
	if err := ul.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	probe, err := ul.Accept()
	if err != nil {
		t.Fatalf("accept live probe: %v", err)
	}
	probe.Close()
	if err := ul.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := ln.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// A socket file whose listener is gone is in the way of the next start, and
	// Close removes it — so make one that survives, the way a killed process would.
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatalf("stale listen: %v", err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatalf("stale close: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the stale socket is missing: %v", err)
	}
	replace, err := listenFrontDoor(path)
	if err != nil {
		t.Fatalf("a stale socket was not replaced: %v", err)
	}
	t.Cleanup(func() { _ = replace.Close() })
	if err := replace.Close(); err != nil {
		t.Fatalf("close replacement: %v", err)
	}

	// Something that is not a socket is never removed: it is somebody's file.
	file := filepath.Join(shortDir(t), "not-a-socket")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenFrontDoor(file); err == nil || !strings.Contains(err.Error(), "not a socket") {
		t.Errorf("a regular file was treated as a socket: %v", err)
	}
}

// TestFrontDoorConcurrentStartsDoNotStealTheSocket makes every starter race
// after one stale socket. The lock in the socket directory must let exactly one
// bind the path and make the rest observe it as live, rather than letting a
// second starter remove the winner's fresh socket.
func TestFrontDoorConcurrentStartsDoNotStealTheSocket(t *testing.T) {
	t.Parallel()
	path := filepath.Join(shortDir(t), "ssh.sock")

	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatalf("stale listen: %v", err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatalf("stale close: %v", err)
	}

	const starters = 8
	results := make([]net.Listener, starters)
	errs := make([]error, starters)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range starters {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i], errs[i] = listenFrontDoor(path)
		}()
	}
	close(start)
	wg.Wait()

	var winner net.Listener
	winners := 0
	losers := 0
	for i := range starters {
		if errs[i] == nil {
			winners++
			winner = results[i]
			continue
		}
		losers++
		if !strings.Contains(errs[i].Error(), "in use by another vole serve") {
			t.Errorf("starter %d failed for another reason: %v", i, errs[i])
		}
	}
	if winners != 1 {
		for _, ln := range results {
			if ln != nil {
				_ = ln.Close()
			}
		}
		t.Fatalf("concurrent starts produced %d live sockets, want 1", winners)
	}

	// Every losing starter dialed the winner before closing its probe. Accept
	// those probes so the listener's close does not leave them queued.
	ul, ok := winner.(*net.UnixListener)
	if !ok {
		_ = winner.Close()
		t.Fatalf("listener type = %T, want *net.UnixListener", winner)
	}
	if err := ul.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		_ = winner.Close()
		t.Fatal(err)
	}
	for i := 0; i < losers; i++ {
		probe, err := ul.Accept()
		if err != nil {
			_ = winner.Close()
			t.Fatalf("accept probe %d/%d: %v", i+1, losers, err)
		}
		_ = probe.Close()
	}
	if err := ul.SetDeadline(time.Time{}); err != nil {
		_ = winner.Close()
		t.Fatal(err)
	}
	if err := winner.Close(); err != nil {
		t.Fatal(err)
	}

	// The winner's socket is gone after Close, so a fresh start must succeed
	// rather than being blocked by a lock file left behind.
	again, err := listenFrontDoor(path)
	if err != nil {
		t.Fatalf("start after close: %v", err)
	}
	if err := again.Close(); err != nil {
		t.Fatalf("close again: %v", err)
	}
}

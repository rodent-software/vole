package server_test

// TestServeAcceptsAnInheritedListener is the accept test for socket activation:
// a listener opened here, marked inheritable, is handed to a real `vole serve`
// subprocess the way launchd or systemd would, and the process serves the forge
// on it. No launchd is involved, so the test exercises the fd handoff directly.

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestServeAcceptsAnInheritedListener(t *testing.T) {
	if binPath == "" {
		t.Skip("the serve binary was not built by TestMain")
	}
	if fixtureTemplate == "" {
		t.Fatal("the fixture template was not built by TestMain")
	}

	// A throwaway instance: the template carries every schema, so serve has a
	// valid empty database to open.
	dir := t.TempDir()
	copyTree(t, fixtureTemplate, dir)
	if err := os.MkdirAll(filepath.Join(dir, "repos"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "vole.toml")
	// http_addr/ssh_addr are deliberately loopback: the inherited fd wins, and
	// these are only the fallback. ssh_listen = none avoids opening an SSH
	// listener the test does not need.
	cfg := fmt.Sprintf("data_dir = %q\nhttp_addr = %q\nssh_addr = %q\nssh_listen = \"none\"\n",
		dir, "127.0.0.1:1", "127.0.0.1:1")
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// Open the listener the manager would own and hand over.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	tcpLn, ok := ln.(*net.TCPListener)
	if !ok {
		t.Fatalf("listener type = %T, want *net.TCPListener", ln)
	}
	file, err := tcpLn.File()
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ln.Close()

	cmd := exec.Command(binPath, "serve", "--config", cfgPath)
	// ExtraFiles becomes file descriptor 3 in the child, the first inherited
	// descriptor. LISTEN_FDS declares one; no LISTEN_PID means the child accepts
	// it, the same as launchd's socket handoff.
	cmd.ExtraFiles = []*os.File{file}
	cmd.Env = append(os.Environ(), "LISTEN_FDS=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	}()

	// The child serves the forge on the inherited descriptor. Poll briefly for
	// startup, then ask the unauthenticated health route.
	var resp *http.Response
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		client := &http.Client{Timeout: 2 * time.Second}
		resp, err = client.Get("http://" + addr + "/-/healthz")
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("health request to inherited listener: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "ok" {
		t.Fatalf("health = %d %q, want 200 ok", resp.StatusCode, body)
	}
}

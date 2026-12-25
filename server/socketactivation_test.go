package server

import (
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
)

func fakeEnv(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestActivationEnvReadsBothContracts(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want int
	}{
		{"no activation", map[string]string{}, 0},
		{"systemd one fd", map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "1"}, 1},
		{"systemd two fds", map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "2"}, 2},
		{"launchd socket var", map[string]string{"LAUNCHD_SOCKET": "42", "LISTEN_FDS": "2"}, 2},
		{"no owner guard", map[string]string{"LISTEN_FDS": "2"}, 2},
		{"foreign owner", map[string]string{"LISTEN_PID": "7", "LISTEN_FDS": "2"}, 0},
		{"garbage count", map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "x"}, 0},
		{"negative count", map[string]string{"LISTEN_PID": "42", "LISTEN_FDS": "-1"}, 0},
	}
	for _, tc := range cases {
		if got := activationEnv(fakeEnv(tc.env), 42); got != tc.want {
			t.Errorf("%s: activationEnv = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestInheritedListenerWrapsARealDescriptor(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	tcpLn, ok := ln.(*net.TCPListener)
	if !ok {
		t.Fatalf("listener type = %T, want *net.TCPListener", ln)
	}
	file, err := tcpLn.File()
	if err != nil {
		t.Fatal(err)
	}
	// File() gives us a descriptor with an arbitrary number; inheritedListener is
	// agnostic to the number, so exercise it directly without touching fd 3.
	wrapped, err := inheritedListener(file.Fd(), "http")
	if err != nil {
		t.Fatalf("inheritedListener: %v", err)
	}
	defer wrapped.Close()

	conn, err := net.Dial("tcp", wrapped.Addr().String())
	if err != nil {
		t.Fatalf("dial wrapped listener %s: %v", wrapped.Addr(), err)
	}
	conn.Close()
}

func TestHTTPListenersBindWhenNotActivated(t *testing.T) {
	httpLn, httpsLn, err := httpListeners(fakeEnv(nil), os.Getpid(), "127.0.0.1:0", "", false)
	if err != nil {
		t.Fatalf("bind fallback: %v", err)
	}
	defer httpLn.Close()
	if httpsLn != nil {
		t.Fatalf("no-TLS fallback returned an https listener: %v", httpsLn)
	}
	if !strings.Contains(httpLn.Addr().String(), "127.0.0.1") {
		t.Errorf("fallback listener bound to %q, want the configured address", httpLn.Addr())
	}
}

func TestHTTPListenersIgnoreForeignPIDs(t *testing.T) {
	// LISTEN_PID names another process; serve must not touch the descriptors it
	// was not handed, so it falls back to binding its own address.
	env := map[string]string{"LISTEN_PID": strconv.Itoa(os.Getpid() + 1), "LISTEN_FDS": "2"}
	httpLn, _, err := httpListeners(fakeEnv(env), os.Getpid(), "127.0.0.1:0", "", false)
	if err != nil {
		t.Fatalf("foreign owner should fall back to binding: %v", err)
	}
	defer httpLn.Close()
	if !strings.Contains(httpLn.Addr().String(), "127.0.0.1") {
		t.Errorf("foreign-owner listener bound to %q, want a fresh bind", httpLn.Addr())
	}
}

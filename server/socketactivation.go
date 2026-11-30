package server

// Socket activation lets `vole serve` accept listeners the service manager
// already owns, so it can serve privileged ports without running as root. Two
// managers use the same contract:
//
//   - systemd sets LISTEN_PID to the process id and LISTEN_FDS to a count of the
//     file descriptors it passed, numbered from 3 upward.
//   - launchd passes sockets named in the LaunchDaemon's Sockets dict; the
//     matching file descriptors arrive the same way (3 upward), and the process
//     sees LAUNCHD_SOCKET or the Listeners array naming them.
//
// Both are read, and both reduce to "up to two inherited listeners: HTTP first,
// then HTTPS". When they are present, serve uses them instead of binding
// http_addr and https_addr; when they are not, it binds exactly as a hand-run or
// containerized instance always has. The ACME cache, challenge handler, and TLS
// config do not care which descriptor is underneath them.

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// activationEnv reads the two activation contracts and reports how many
// listeners the manager handed over, if any. A count of zero means the caller
// binds its own. It is split from the listener conversion so a test can supply a
// fake environment without launching launchd or systemd.
func activationEnv(getenv func(string) string, pid int) int {
	owner := strings.TrimSpace(getenv("LISTEN_PID"))
	if owner == "" {
		// launchd does not reliably set LISTEN_PID; it names the managed sockets
		// through LAUNCHD_SOCKET instead. When neither names an owner, accept the
		// descriptors (systemd's sd_listen_fds does the same when LISTEN_PID is
		// unset).
		owner = strings.TrimSpace(getenv("LAUNCHD_SOCKET"))
	}
	if owner != "" && owner != strconv.Itoa(pid) {
		// The descriptors belong to another process (or a stale value); do not
		// touch fds we do not own.
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(getenv("LISTEN_FDS")))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// listenName is the first descriptor systemd and launchd both number their
// sockets from.
const firstListenFD = 3

// inheritedListener turns one passed file descriptor into a net.Listener. The
// descriptor is consumed: on failure it is closed, and on success the caller
// owns the listener. It accepts any stream protocol (tcp under either contract)
// and reports the address for the startup log.
func inheritedListener(fd uintptr, name string) (net.Listener, error) {
	file := os.NewFile(fd, name)
	if file == nil {
		return nil, fmt.Errorf("inherited fd %d is not a valid descriptor", fd)
	}
	ln, err := net.FileListener(file)
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("inherited fd %d is not a listener: %w", fd, err)
	}
	return ln, nil
}

// httpListeners returns the HTTP listener and, when ACME is on, the HTTPS
// listener. Inherited descriptors win over binding http_addr/https_addr, so a
// launchd or systemd unit that owns 80 and 443 is the only reason the process
// serves a privileged port without privileges.
func httpListeners(getenv func(string) string, pid int, httpAddr, httpsAddr string, wantTLS bool) (httpLn net.Listener, httpsLn net.Listener, err error) {
	inherited := activationEnv(getenv, pid)
	if inherited > 0 {
		httpLn, err = inheritedListener(firstListenFD, "http")
		if err != nil {
			return nil, nil, err
		}
		if wantTLS {
			if inherited < 2 {
				httpLn.Close()
				return nil, nil, fmt.Errorf("socket activation passed %d listener(s), need 2 for http and https", inherited)
			}
			httpsLn, err = inheritedListener(firstListenFD+1, "https")
			if err != nil {
				httpLn.Close()
				return nil, nil, err
			}
		}
		return httpLn, httpsLn, nil
	}

	httpLn, err = net.Listen("tcp", httpAddr)
	if err != nil {
		return nil, nil, err
	}
	if wantTLS {
		httpsLn, err = net.Listen("tcp", httpsAddr)
		if err != nil {
			httpLn.Close()
			return nil, nil, err
		}
	}
	return httpLn, httpsLn, nil
}

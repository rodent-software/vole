//go:build windows

package config

import "net"

// resolveServeAutoSSH resolves auto when Windows serve starts. There is no
// systemd-style boot helper and Windows OpenSSH cannot front Vole, so auto is
// always Vole's own direct listener: port 22 when free, else 2222.
func (c *Config) resolveServeAutoSSH() error { return c.resolveDirectAutoSSH(portFree) }

// portFree reports whether addr can be bound, then closes the probe listener so
// serve can bind it itself. A failure means another process or service (most
// often Windows OpenSSH) already owns the port.
func portFree(addr string) bool {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

//go:build !windows

package config

// resolveServeAutoSSH uses the same overlay and fallback as Load: on unix the
// packaged boot helper resolves auto before serve starts.
func (c *Config) resolveServeAutoSSH() error { return c.resolveAutoSSH() }

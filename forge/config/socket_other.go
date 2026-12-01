//go:build !unix && !windows

package config

// defaultSSHSocket keeps the unix default on a platform with no packaged install:
// the value is reachable in the configuration and can be set, while nothing here
// is supported enough to have a convention of its own.
func defaultSSHSocket() string { return "/run/vole/ssh.sock" }

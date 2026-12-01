//go:build unix

package config

// defaultSSHSocket is where a packaged install puts the front door's socket. It is
// absolute because the forced command runs with sshd's working directory, which is
// not the instance's.
func defaultSSHSocket() string { return "/run/vole/ssh.sock" }

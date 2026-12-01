//go:build windows

package config

import (
	"os"
	"path/filepath"
)

// defaultSSHSocket is where the front door's socket lives on Windows. It is
// absolute for the same reason as on unix — the forced command runs with sshd's
// working directory — and it is under ProgramData because the machine-wide
// directory is the one account sshd runs as can reach without guessing what a
// user's profile is called.
//
// `vole serve` creates the directory when it is missing and warns that the sshd
// account needs access to it, which on Windows means an access-list entry this
// setting does not add for you.
func defaultSSHSocket() string {
	dir := os.Getenv("ProgramData")
	if dir == "" {
		dir = `C:\ProgramData`
	}
	return filepath.Join(dir, "vole", "ssh.sock")
}

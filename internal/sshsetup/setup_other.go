//go:build !linux

package sshsetup

import "errors"

// Options are the inputs to the boot helper.
type Options struct {
	// ConfigPath is the vole.toml to resolve.
	ConfigPath string
}

// Run is Linux-only: the automatic front door edits OpenSSH's config and uses
// systemd to reload it. On Windows serve resolves ssh_listen = "auto" itself at
// startup, without editing OpenSSH.
func Run(Options) (Result, error) {
	return Result{}, errors.New("ssh-setup is only supported on Linux (on Windows, vole serve resolves ssh_listen = \"auto\" at startup)")
}

//go:build !windows

package main

import (
	"context"
	"fmt"
)

// serviceCommand is the non-Windows answer: the verbs are listed everywhere so
// the reference is the same, but a service manager is the platform's business.
func serviceCommand(verb string, f *flags) error {
	return fmt.Errorf("vole service manages the Windows service: on this platform the forge runs under the package's systemd unit or launchd")
}

// serveAsWindowsService never takes over outside Windows; `serve` is a console
// process and the signal context stops it.
func serveAsWindowsService(f *flags) (bool, error) { return false, nil }

// runnerAsWindowsService never takes over outside Windows; `runner` is a console
// process and the signal context stops it.
func runnerAsWindowsService(run func(context.Context) error) (bool, error) { return false, nil }

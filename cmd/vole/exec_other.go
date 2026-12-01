//go:build !unix

package main

import (
	"errors"
	"runtime"
)

// replaceProcess cannot replace this process: there is no exec outside unix, only
// a child process, so the forced command would need a wrapper that copies the
// streams and forwards the exit status. Until that exists the front door says so,
// rather than leaving sshd with a login shell that does nothing.
func replaceProcess(argv0 string, argv, env []string) error {
	return errors.New("the forced-command handoff needs exec, which " + runtime.GOOS + " does not provide")
}

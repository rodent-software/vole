//go:build unix

package main

import "syscall"

// replaceProcess becomes the forced command in place of this process. Keeping the
// same process is the point: sshd set up the streams, the signals, and the exit
// status for it, and a wrapper would have to forward all three.
func replaceProcess(argv0 string, argv, env []string) error {
	return syscall.Exec(argv0, argv, env)
}

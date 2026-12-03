//go:build unix

package container

import "syscall"

// processAlive reports whether a process with this pid still exists. Signal 0
// asks the kernel without delivering anything, so a stale job directory is only
// reclaimed when the runner that owned it is really gone.
func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

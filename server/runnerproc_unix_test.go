//go:build unix

package server_test

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup puts the runner under test in its own process group, so the
// cleanup below can kill the runner and everything it started. Without it, a
// killed test leaves containers or build steps behind.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killRunnerTree kills the runner's process group. A negative pid names the
// group; the process is then reaped by the caller's Wait.
func killRunnerTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

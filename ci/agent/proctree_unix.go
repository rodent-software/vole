//go:build unix

package agent

import (
	"os/exec"
	"syscall"
)

// newProcessGroup puts the command in its own process group, so a timeout or a
// stop request can signal the whole tree instead of only the process it started.
func newProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// terminateProcessGroup asks the group the command leads to stop. A negative
// pid names the group, so a build step's own children receive the request too.
// The command gets a grace period to clean up detached children (an image
// builder's VM, for example) before killProcessGroup ends it outright.
func terminateProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
}

// killProcessGroup kills the group the command leads. A negative pid names the
// group, so a build step's own children go with it.
func killProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

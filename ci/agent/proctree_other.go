//go:build !unix && !windows

package agent

import "os/exec"

// newProcessGroup does nothing where there is no process group to put a command
// in, and killProcessGroup kills the process the runner started. The two exist
// together so a caller does not have to know which platform it is on.
func newProcessGroup(cmd *exec.Cmd) {}

// killProcessGroup ends the command. Children it started may outlive it here:
// without a job object or a process group the runner cannot reach them, and that
// is a gap in the bound this package promises, not a hidden fallback.
func terminateProcessGroup(cmd *exec.Cmd) error {
	return killProcessGroup(cmd)
}

func killProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

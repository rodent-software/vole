//go:build windows

package agent

import "os/exec"

// newProcessGroup does nothing: Windows has no process group a runner can signal
// the way unix does, so there is nothing to set at start.
func newProcessGroup(cmd *exec.Cmd) {}

// killProcessGroup ends the command the runner started. A step's own children can
// outlive it here — reaching them needs a Job Object, which is not implemented
// yet — so the bound this file promises is weaker on Windows than on unix. The
// gap is documented rather than papered over with a kill that does not reach the
// tree.
func terminateProcessGroup(cmd *exec.Cmd) error {
	return killProcessGroup(cmd)
}

func killProcessGroup(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

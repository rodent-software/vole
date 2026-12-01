//go:build !unix

package server_test

import "os/exec"

// ownProcessGroup does nothing where there is no process group to put the runner
// in. The helper exists so the integration tests compile everywhere the server
// builds.
func ownProcessGroup(cmd *exec.Cmd) {}

// killRunnerTree kills the runner process. Its children may outlive it here; the
// tests that need the whole tree are unix-only.
func killRunnerTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

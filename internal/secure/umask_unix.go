//go:build unix

package secure

import "syscall"

// Restrict sets the process umask so everything this process creates is at most
// group-readable: the service account writes, its group reads, everybody else
// gets nothing.
//
// Vole creates its own secrets at FileMode regardless. The umask is what covers
// the files other programs create on its behalf — SQLite's databases, git's
// objects and logs, the CI spool, and the ACME client's cache. A packaged Linux
// install gets it from the systemd unit; launchd has no equivalent, so the
// long-running commands set it themselves. Setting it where the unit already did
// is harmless: a umask belongs to the process, not to the unit.
func Restrict() {
	syscall.Umask(0o027)
}

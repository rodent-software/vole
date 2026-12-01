//go:build windows

package agent

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockExclusive takes the saved checkout's exclusive lock, waiting unless
// nonBlocking is set. Windows releases a file lock when the handle closes,
// including when the process is killed, so a runner that dies mid-repack leaves
// nothing a later run has to clean up — the same guarantee flock gives.
//
// One byte at offset zero is locked rather than the whole file: the lock is a
// convention between runners, and the file's contents are never read.
func lockExclusive(f *os.File, nonBlocking bool) error {
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if nonBlocking {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	var overlap windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &overlap)
}

// unlockFile releases the lock taken by lockExclusive.
func unlockFile(f *os.File) error {
	var overlap windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &overlap)
}

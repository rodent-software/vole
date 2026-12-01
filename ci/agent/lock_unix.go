//go:build unix

package agent

import (
	"os"
	"syscall"
)

// lockExclusive takes the saved checkout's exclusive lock, waiting unless
// nonBlocking is set. flock releases the lock when the descriptor closes,
// including when the process is killed, so a runner that dies mid-repack leaves
// nothing a later run has to clean up.
func lockExclusive(f *os.File, nonBlocking bool) error {
	how := syscall.LOCK_EX
	if nonBlocking {
		how |= syscall.LOCK_NB
	}
	for {
		err := syscall.Flock(int(f.Fd()), how)
		if err == nil {
			return nil
		}
		// A signal can interrupt the wait; the lock is not held, so ask again.
		if err != syscall.EINTR {
			return err
		}
	}
}

// unlockFile releases the lock taken by lockExclusive.
func unlockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}

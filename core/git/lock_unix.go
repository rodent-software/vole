//go:build unix

package git

import (
	"os"
	"syscall"
)

// lockFile blocks until this process holds the exclusive lock on f. flock is
// released when the descriptor closes, including when the process is killed, which
// is what makes a write that dies mid-commit recoverable without a lock file
// anybody has to clean up.
func lockFile(f *os.File) (func(), error) {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err == nil {
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }, nil
		}
		// A signal can interrupt the wait; the lock is not held, so ask again.
		if err != syscall.EINTR {
			return nil, err
		}
	}
}

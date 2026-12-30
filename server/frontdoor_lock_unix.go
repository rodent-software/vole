//go:build unix

package server

import (
	"errors"
	"os"
	"syscall"
)

// lockFrontDoor serializes the stale-socket check, removal, and bind for one
// socket path. The lock file lives beside the socket and is held with flock(2),
// so it covers separate vole processes and is released by the kernel if a
// process dies while holding it. The file itself is left in place: removing a
// lock file while another process waits on it would let a third process create
// a new inode and hold a lock that does not exclude the waiter.
func lockFrontDoor(path string) (func(), error) {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err == nil {
			return func() {
				_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				_ = f.Close()
			}, nil
		}
		// A signal can interrupt the wait; the lock is not held, so ask again.
		if !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, err
		}
	}
}

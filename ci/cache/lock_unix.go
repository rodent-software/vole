//go:build unix

package cache

import (
	"os"
	"syscall"
)

// lockFile takes the lock f names. A shared lock is what a job holds while it has
// the namespace mounted; exclusive is what eviction takes. wait=false asks rather
// than waits: the caller has other namespaces it can try.
//
// A signal can interrupt the wait and the lock is not held when it does, so the
// call asks again rather than reporting a failure the caller cannot act on.
func lockFile(f *os.File, exclusive, wait bool) (func(), bool, error) {
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	if !wait {
		how |= syscall.LOCK_NB
	}
	for {
		err := syscall.Flock(int(f.Fd()), how)
		switch err {
		case nil:
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }, true, nil
		case syscall.EINTR:
			continue
		case syscall.EWOULDBLOCK:
			return nil, false, nil
		default:
			return nil, false, err
		}
	}
}

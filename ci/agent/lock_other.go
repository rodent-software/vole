//go:build !unix && !windows

package agent

import (
	"errors"
	"os"
	"sync"
)

var errLockBusy = errors.New("the saved checkout is locked by another process")

// A platform without a kernel file lock can only serialize runners inside one
// process. Two runners sharing a --dir would then repack or delete a clone under
// each other's feet, which is the data loss this lock exists to prevent, so this
// fallback is deliberately visible here rather than silent: Vole ships runners
// for the platforms where the kernel lock exists.
var (
	processLocksMu sync.Mutex
	processLocks   = map[string]*sync.Mutex{}
)

func lockExclusive(f *os.File, nonBlocking bool) error {
	processLocksMu.Lock()
	mu := processLocks[f.Name()]
	if mu == nil {
		mu = &sync.Mutex{}
		processLocks[f.Name()] = mu
	}
	processLocksMu.Unlock()
	if nonBlocking {
		if !mu.TryLock() {
			return errLockBusy
		}
		return nil
	}
	mu.Lock()
	return nil
}

func unlockFile(f *os.File) error {
	processLocksMu.Lock()
	mu := processLocks[f.Name()]
	processLocksMu.Unlock()
	if mu == nil {
		return errLockBusy
	}
	mu.Unlock()
	return nil
}

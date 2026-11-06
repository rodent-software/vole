//go:build !unix

package cache

import (
	"os"
	"sync"
)

// flock is not part of the portable API, so a platform without it serialises
// holders inside one process only. Vole ships runner packages for the platforms
// where the kernel lock exists; this keeps the rest building, and says what it
// does: a job and the trimmer in one process are excluded from each other, and a
// second process on the same --dir is not.
var (
	processLockMu sync.Mutex
	processLocks  = map[string]*sync.RWMutex{}
)

func lockFile(f *os.File, exclusive, wait bool) (func(), bool, error) {
	processLockMu.Lock()
	mu := processLocks[f.Name()]
	if mu == nil {
		mu = &sync.RWMutex{}
		processLocks[f.Name()] = mu
	}
	processLockMu.Unlock()
	switch {
	case exclusive && !wait:
		if !mu.TryLock() {
			return nil, false, nil
		}
		return mu.Unlock, true, nil
	case exclusive:
		mu.Lock()
		return mu.Unlock, true, nil
	case !wait:
		if !mu.TryRLock() {
			return nil, false, nil
		}
		return mu.RUnlock, true, nil
	default:
		mu.RLock()
		return mu.RUnlock, true, nil
	}
}

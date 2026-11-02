//go:build !unix

package git

import (
	"os"
	"sync"
)

// flock is not part of the portable API, so a platform without it serializes
// writers inside one process only. That still removes the retry storm between
// requests handled by one server; a second process on the same repository falls
// back to the compare-and-swap, which is correct and slower. Vole ships packages
// for the platforms where the kernel lock is available; this keeps the rest
// building and says what it does.
var (
	processLocksMu sync.Mutex
	processLocks   = map[string]*sync.Mutex{}
)

func lockFile(f *os.File) (func(), error) {
	processLocksMu.Lock()
	mu := processLocks[f.Name()]
	if mu == nil {
		mu = &sync.Mutex{}
		processLocks[f.Name()] = mu
	}
	processLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock, nil
}

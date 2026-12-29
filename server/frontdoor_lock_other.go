//go:build !unix

package server

import "sync"

// flock is not part of the portable API, so a platform without it serializes
// front-door startups inside one process only. The sshd front door is not
// available on those platforms, so this is only for a clean build and tests.
var (
	frontDoorLocksMu sync.Mutex
	frontDoorLocks   = map[string]*sync.Mutex{}
)

func lockFrontDoor(path string) (func(), error) {
	frontDoorLocksMu.Lock()
	mu := frontDoorLocks[path]
	if mu == nil {
		mu = &sync.Mutex{}
		frontDoorLocks[path] = mu
	}
	frontDoorLocksMu.Unlock()
	mu.Lock()
	return mu.Unlock, nil
}

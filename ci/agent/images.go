package agent

// Bounding the runtime's image storage.
//
// Everything else a runner writes is a directory Vole can measure and trim. Image
// storage belongs to the runtime, so the runner cannot count it, quota it, or
// choose individual layers. What it can do is ask the runtime to prune in the
// terms the runtime owns: unused, and older than an age. Two tag families explain
// the growth. A changed .vole/images definition builds a new digest tag and leaves
// the old one behind, and a moved registry tag leaves the previous image's layers
// dangling.
//
// The pass is conservative in three ways. It runs through the runtime's own prune,
// so an image a container holds is never removed. It gives way to a job that is
// resolving or starting an image, because the lease is the thing that must not
// lose. And a runtime that will not prune is said once and then left alone: image
// storage is worth reclaiming, not worth refusing to serve for.

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"rodent.software/vole/ci/container"
	"rodent.software/vole/internal/format"
)

// imageUse is the boundary between a job acquiring an image and a prune pass.
// A job holds it from before the image is resolved (which may build it) until the
// job container is up; a prune takes it exclusively, so a tag cannot disappear
// between the resolve and the start.
type imageUse struct {
	mu sync.RWMutex
}

// hold marks an image as in use and returns the release. A nil guard means the
// caller never asked for one (a hand-built runnerBox in a test), so holding and
// releasing are no-ops rather than a panic.
func (u *imageUse) hold() func() {
	if u == nil {
		return func() {}
	}
	u.mu.RLock()
	return u.mu.RUnlock
}

// exclusive takes the guard for a prune pass. It does not wait: a job that is
// building or starting an image may hold it for minutes, and a trimmer that
// blocked a pass would be a goroutine waiting on a build rather than a runner
// doing work. A skipped pass costs nothing; the next beat tries again.
func (u *imageUse) exclusive() (func(), bool) {
	if u == nil {
		return func() {}, true
	}
	if !u.mu.TryLock() {
		return nil, false
	}
	return u.mu.Unlock, true
}

// imageTrimmer applies the age policy on the cache trimmer's beat. stopped is set
// after a runtime refuses: one line explains the state, and later passes stay
// quiet instead of repeating it every five minutes.
type imageTrimmer struct {
	age     time.Duration
	all     bool
	mu      sync.Mutex
	stopped bool
}

func newImageTrimmer(box runnerBox, age time.Duration) *imageTrimmer {
	return &imageTrimmer{
		age: age,
		// --container-pull never means this runner may have no network to fetch an
		// image again, so every tagged image is kept. Dangling layers are still
		// unreachable by any tag or container and are safe to reclaim.
		all: box.Pull != "never",
	}
}

func (t *imageTrimmer) enabled() bool {
	return t != nil && t.age > 0
}

func (t *imageTrimmer) trim(ctx context.Context, box runnerBox) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return
	}
	release, ok := box.images.exclusive()
	if !ok {
		return // a job is resolving or starting an image; the next pass tries again
	}
	defer release()
	removed, err := container.PruneImages(ctx, box.Config, t.age, t.all)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: not pruning images: %v\n", err)
		t.stopped = true
		return
	}
	if removed > 0 {
		fmt.Fprintf(os.Stderr, "vole runner: trimmed %s from image storage\n", format.Bytes(removed))
	}
}

func (t *imageTrimmer) loop(ctx context.Context, box runnerBox) {
	ticker := time.NewTicker(cacheTrimInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.trim(ctx, box)
		}
	}
}

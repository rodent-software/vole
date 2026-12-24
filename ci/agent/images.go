package agent

// Bounding the runtime's image storage.
//
// Everything else a runner writes is a directory Vole can measure and trim. Image
// storage belongs to the runtime, so the runner cannot count it, quota it, or
// choose individual layers. What it can do is ask the runtime to prune in the
// terms the runtime owns: unused, and older than an age. A changed .vole/images
// definition builds a new digest-named image and leaves the old one behind.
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

	"rodent.software/vole/ci/execute"
	"rodent.software/vole/internal/format"
)

// imageTrimmer applies the age policy on the cache trimmer's beat. stopped is set
// after a backend refuses: one line explains the state, and later passes stay
// quiet instead of repeating it every five minutes.
//
// The policy itself belongs to the executor: what "an image" is, how to measure the
// space it takes, and whether removing one is even possible are all properties of
// the backend. All this keeps is the beat and the once-only complaint. Local
// images are built from PacaFiles, so reclaiming old ones is safe: the next job
// rebuilds from the pinned definition.
type imageTrimmer struct {
	exec    execute.Executor
	age     time.Duration
	mu      sync.Mutex
	stopped bool
}

func newImageTrimmer(exec execute.Executor, age time.Duration) *imageTrimmer {
	return &imageTrimmer{exec: exec, age: age}
}

func (t *imageTrimmer) enabled() bool {
	return t != nil && t.age > 0
}

func (t *imageTrimmer) trim(ctx context.Context) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return
	}
	removed, err := t.exec.Prune(ctx, t.age)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vole runner: not pruning images: %v\n", err)
		t.stopped = true
		return
	}
	if removed > 0 {
		fmt.Fprintf(os.Stderr, "vole runner: trimmed %s from image storage\n", format.Bytes(removed))
	}
}

func (t *imageTrimmer) loop(ctx context.Context) {
	ticker := time.NewTicker(cacheTrimInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.trim(ctx)
		}
	}
}

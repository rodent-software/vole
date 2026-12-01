//go:build !unix && !windows

package agent

import "errors"

// freeBytes has no answer where the platform reports no filesystem capacity. An
// error is the honest result: reporting zero free would fail every job as a low
// disk, and reporting a large number would silently disable the bound.
func freeBytes(dir string) (int64, error) {
	return 0, errors.New("free space is not available on this platform")
}

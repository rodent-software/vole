//go:build !unix && !windows

package storage

import (
	"errors"
	"io/fs"
)

// fileKeyFor reports nothing where the platform has no stable file identity, so
// every name a hard link has is measured separately. Over-reporting disk use is
// the safe direction: the status page says there is less free space than there
// is, never more.
func fileKeyFor(_ string, _ fs.FileInfo) (fileKey, bool) { return fileKey{}, false }

// allocatedBytes falls back to the apparent size where the platform does not
// report allocated blocks.
func allocatedBytes(_ string, info fs.FileInfo) int64 { return info.Size() }

// diskUsage has no answer here. Measure records the error and reports the
// directory's own use, which is what it can still measure.
func diskUsage(_ string) (Disk, error) {
	return Disk{}, errors.New("filesystem capacity is not available on this platform")
}

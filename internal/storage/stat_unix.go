//go:build unix

package storage

import (
	"io/fs"
	"syscall"
)

// fileKey identifies a file by the device and inode the filesystem gave it, which
// is how a hard link is measured once per inode rather than once per name.
func fileKeyFor(_ string, info fs.FileInfo) (fileKey, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fileKey{}, false
	}
	return fileKey{dev: uint64(st.Dev), ino: st.Ino}, true //nolint:unconvert // Dev is int32 on Darwin
}

// allocatedBytes is the space the file actually costs. Blocks is in 512-byte
// units, regardless of the filesystem's block size, so a sparse file does not
// claim space it does not use.
func allocatedBytes(_ string, info fs.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Blocks > 0 {
		return st.Blocks * 512
	}
	return info.Size()
}

// diskUsage is the capacity of the filesystem holding root. Available is what an
// unprivileged process can still write, which is the number an operator cares
// about; Used is the whole filesystem's usage, not just Vole's.
func diskUsage(root string) (Disk, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err != nil {
		return Disk{}, err
	}
	// Bsize is int64 on Linux and uint32 on Darwin, so it is converted here
	// rather than used directly; this file is built for both when a release
	// produces a macOS binary.
	blockSize := int64(st.Bsize) //nolint:unconvert // Bsize is uint32 on Darwin
	total := int64(st.Blocks) * blockSize
	free := int64(st.Bfree) * blockSize
	available := int64(st.Bavail) * blockSize
	return Disk{Total: total, Used: total - free, Available: available}, nil
}

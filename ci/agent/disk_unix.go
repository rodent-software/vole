//go:build unix

package agent

import "syscall"

// freeBytes reports how many bytes are available to this user on the filesystem
// holding dir.
func freeBytes(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	// Bsize is int64 on Linux and uint32 on Darwin, so it is converted here
	// rather than used directly.
	return int64(st.Bavail) * int64(st.Bsize), nil //nolint:unconvert // Bsize is uint32 on Darwin
}

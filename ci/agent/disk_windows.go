//go:build windows

package agent

import "golang.org/x/sys/windows"

// freeBytes reports how many bytes are available to this user on the volume
// holding dir. freeBytesAvailableToCaller is GetDiskFreeSpaceEx's first answer and
// the one that respects a quota on the account, which is the bound the runner is
// trying to respect.
func freeBytes(dir string) (int64, error) {
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, err
	}
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &available, &total, &free); err != nil {
		return 0, err
	}
	return int64(available), nil
}

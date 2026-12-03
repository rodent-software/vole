//go:build windows

package container

import (
	"errors"

	"golang.org/x/sys/windows"
)

// stillActive is GetExitCodeProcess's answer for a process that has not exited.
// x/sys/windows exposes it under its NT status name and not the Win32 one.
const stillActive = 259

// processAlive reports whether a process with this pid still exists. The handle
// is opened with the least access that can report an exit code; a process this
// account may not open is treated as alive, because reclaiming a directory a
// live runner is still using is the failure this check prevents.
func processAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// A pid that is not running is the one answer that means "gone".
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code == stillActive
}

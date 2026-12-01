//go:build !unix && !windows

package secure

import (
	"fmt"
	"os"
	"runtime"
)

// File modes are a unix control, and pretending otherwise would weaken the
// guarantee this package exists for. On Windows, Chmod(0600) only sets the
// read-only attribute — it would make a secret unreadable by its own service
// while granting nobody less access — and os.Stat reports any writable file as
// 0666, so a mode check there is neither applicable nor a check.
//
// The ACL-backed equivalent is not implemented yet. Until it is, a secret cannot
// be created or accepted on this platform at all, and the instance refuses to
// start instead of running with files it cannot protect.
func tightenFile(path string, _ os.FileMode) (bool, error) {
	return false, fmt.Errorf("%s: cannot restrict a secret file to mode %04o on %s: the permission check has no equivalent there yet", path, FileMode, runtime.GOOS)
}

// tightenDir is tightenFile's directory half: world access is a unix mode bit,
// and the platform that has no such bit cannot be given a weaker promise.
func tightenDir(path string, _ os.FileMode) (bool, error) {
	return false, fmt.Errorf("%s: cannot remove world access from a secret directory on %s: the permission check has no equivalent there yet", path, runtime.GOOS)
}

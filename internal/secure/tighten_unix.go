//go:build unix

package secure

import (
	"fmt"
	"os"
)

// tightenFile forces an existing secret file to FileMode and reports whether it
// had to change anything.
func tightenFile(path string, had os.FileMode) (bool, error) {
	if had == FileMode {
		return false, nil
	}
	if err := os.Chmod(path, FileMode); err != nil {
		return false, fmt.Errorf("%s is %04o and cannot be tightened to %04o: %w", path, had, FileMode, err)
	}
	return true, nil
}

// tightenDir removes world access from an existing directory and reports whether
// it had to change anything.
func tightenDir(path string, mode os.FileMode) (bool, error) {
	if mode&0o007 == 0 {
		return false, nil
	}
	want := mode &^ 0o007
	if err := os.Chmod(path, want); err != nil {
		return false, fmt.Errorf("%s is %04o and cannot be tightened to %04o: %w", path, mode, want, err)
	}
	return true, nil
}

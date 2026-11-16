// Package secure creates and checks the files that hold secrets: the instance
// directories, the instance database, the SSH host key, the ACME account key and
// the audit log.
//
// File modes are a security control here, not a convention. A world-readable
// instance.db is every SSH key in the roster and every passkey; a world-readable
// host key is a forge anybody can impersonate; a world-readable audit log can be
// read by the person it records. Creating them at 0600 is not enough on its own,
// because a file that already exists keeps whatever mode it was created with —
// which is how an instance upgraded from an earlier version stays exposed. So
// creation and tightening are the same operation, and a mode that cannot be
// tightened is an error rather than a warning: an instance that cannot protect
// its keys must not start serving them.
package secure

import (
	"fmt"
	"os"
)

const (
	// DirMode is the mode of a directory that holds secrets. It gives the service
	// account everything and nobody else anything.
	DirMode os.FileMode = 0o700
	// FileMode is the mode of a secret file: the owner reads and writes, nobody
	// else can do either.
	FileMode os.FileMode = 0o600
)

// Mkdir creates path and any missing parents at DirMode, then removes world
// access from a directory that already exists. Group access is left alone: a
// packaged instance may deliberately use 0750 with a dedicated group.
func Mkdir(path string) error {
	if err := os.MkdirAll(path, DirMode); err != nil {
		return err
	}
	_, err := HardenDir(path)
	return err
}

// HardenDir removes world access from an existing directory and reports whether
// it had to change anything.
func HardenDir(path string) (bool, error) {
	st, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if !st.IsDir() {
		return false, fmt.Errorf("%s is not a directory", path)
	}
	mode := st.Mode().Perm()
	if mode&0o007 == 0 {
		return false, nil
	}
	want := mode &^ 0o007
	if err := os.Chmod(path, want); err != nil {
		return false, fmt.Errorf("%s is %04o and cannot be tightened to %04o: %w", path, mode, want, err)
	}
	return true, nil
}

// HardenFile forces an existing secret file to FileMode and reports whether it
// had to change anything.
func HardenFile(path string) (bool, error) {
	st, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if st.IsDir() {
		return false, fmt.Errorf("%s is a directory, expected a file", path)
	}
	if st.Mode().Perm() == FileMode {
		return false, nil
	}
	had := st.Mode().Perm()
	if err := os.Chmod(path, FileMode); err != nil {
		return false, fmt.Errorf("%s is %04o and cannot be tightened to %04o: %w", path, had, FileMode, err)
	}
	return true, nil
}

// HardenFileIfExists is HardenFile for a file that may not exist yet.
func HardenFileIfExists(path string) (bool, error) {
	changed, err := HardenFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	return changed, err
}

// OpenAppend opens a secret file for appending, creating it at FileMode. An
// existing file is tightened first, so a log inherited from an older install
// stops being readable by everyone the next time it is written.
func OpenAppend(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, FileMode)
	if err != nil {
		return nil, err
	}
	if _, err := HardenFile(path); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// WriteFile writes a secret file at FileMode, replacing whatever mode an existing
// file had.
func WriteFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, FileMode); err != nil {
		return err
	}
	_, err := HardenFile(path)
	return err
}

// Result is one path's outcome, so a caller can report what it changed.
type Result struct {
	Path    string
	Changed bool
}

// Harden applies the right mode to each path: directories lose world access,
// files become 0600. Missing paths are skipped, because a store that has not been
// created yet will be created at the right mode. The first failure is returned
// with everything that did change, so the caller can still report progress.
func Harden(paths ...string) ([]Result, error) {
	var results []Result
	for _, path := range paths {
		st, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return results, err
		}
		var changed bool
		if st.IsDir() {
			changed, err = HardenDir(path)
		} else {
			changed, err = HardenFile(path)
		}
		if err != nil {
			return results, err
		}
		if changed {
			results = append(results, Result{Path: path, Changed: true})
		}
	}
	return results, nil
}

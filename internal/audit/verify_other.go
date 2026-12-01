//go:build !unix && !windows

package audit

import (
	"fmt"
	"io/fs"
	"runtime"
)

// verifySecretFile refuses rather than assumes. The log's guarantee rests on a
// file mode and an owning uid; this platform has neither in the form those names
// mean, and the ACL-backed equivalent is not implemented yet. Starting without
// verifying would make "the audit log records who changed this" untrue, so the
// instance does not start.
func verifySecretFile(path string, st fs.FileInfo) error {
	return fmt.Errorf("audit: cannot verify the owner of %s on %s: ownership and file modes have no equivalent here yet", path, runtime.GOOS)
}

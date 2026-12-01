//go:build unix

package audit

import (
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"rodent.software/vole/internal/secure"
)

// verifySecretFile checks the two properties that make the log trustworthy: the
// file is 0600 and this account owns it. Either one missing lets someone outside
// the service read the log, or change whether privileged actions are recorded.
// The platforms without unix file modes refuse to start instead; see
// verifySecretFile in verify_other.go.
func verifySecretFile(path string, st fs.FileInfo) error {
	if perm := st.Mode().Perm(); perm != secure.FileMode {
		return fmt.Errorf("audit: %s is %04o, expected %04o", path, perm, secure.FileMode)
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != os.Geteuid() {
		return fmt.Errorf("audit: %s is owned by uid %d, expected %d", path, sys.Uid, os.Geteuid())
	}
	return nil
}

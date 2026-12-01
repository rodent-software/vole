//go:build windows

package audit

import (
	"fmt"
	"io/fs"

	"rodent.software/vole/internal/secure"
)

// verifySecretFile holds the log to the same rule as every other secret: owned by
// an account that may hold one, and its access list names only the accounts that
// may hold one. The check is the secret store's own, so the log cannot drift to a
// weaker rule than the files beside it.
//
// The DACL is read from the path rather than the open handle because that is what
// GetNamedSecurityInfo takes; the owner and the entries are what the promise rests
// on, and a swap between the stat and this read leaves an audit log that would
// fail the same check on the next start.
func verifySecretFile(path string, _ fs.FileInfo) error {
	if err := secure.VerifyACL(path); err != nil {
		return fmt.Errorf("audit: %w", err)
	}
	return nil
}

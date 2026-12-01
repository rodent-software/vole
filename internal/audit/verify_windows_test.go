//go:build windows

package audit

// The unix tests assert the log's mode and uid; this one asserts the access list
// that replaces them, and runs on a real Windows machine rather than in CI:
//
//	GOOS=windows go test ./internal/audit

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/windows"

	"rodent.software/vole/internal/secure"
)

// TestCheckProtectsALogOpenToEveryone is the Windows upgrade case: a log that an
// earlier install created somewhere readable is tightened by Check, and the check
// it performs afterwards is the same one every other secret gets.
func TestCheckProtectsALogOpenToEveryone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.log")
	if err := os.WriteFile(path, []byte("old line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	world, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		t.Fatal(err)
	}
	var pinner runtime.Pinner
	pinner.Pin(world)
	dacl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: 0x1f01ff,
		AccessMode:        windows.SET_ACCESS,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(world),
		},
	}}, nil)
	pinner.Unpin()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if err := secure.VerifyACL(path); err == nil {
		t.Fatal("the fixture grants Everyone access; the test proves nothing")
	}

	if err := Check(path); err != nil {
		t.Fatalf("Check on a log granting Everyone: %v", err)
	}
	if err := secure.VerifyACL(path); err != nil {
		t.Fatalf("the log is not protected after Check: %v", err)
	}
}

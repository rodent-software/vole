//go:build windows

package secure

// The unix tests in secure_test.go assert permission bits, which Windows does not
// have in the form those names mean; these tests assert the access list instead.
// They need a real Windows machine — CI cross-compiles the tree but does not run
// it — so they are also the thing to run in the guest when this file changes:
//
//	GOOS=windows go test ./internal/secure

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/windows"
)

// grantEveryone rewrites path's access list so that Everyone has full control,
// the state a secret lands in when it is created somewhere an installer made
// world-readable, or inherits from a directory that was.
func grantEveryone(t *testing.T, path string) {
	t.Helper()
	world, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		t.Fatal(err)
	}
	var pinner runtime.Pinner
	pinner.Pin(world)
	defer pinner.Unpin()
	dacl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: fileAllAccess,
		AccessMode:        windows.SET_ACCESS,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(world),
		},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}

// TestHardenFileReplacesAnOpenAccessList is the upgrade case in Windows terms: a
// file created with an inherited or rewritten list that grants Everyone is fixed
// by starting the instance.
func TestHardenFileReplacesAnOpenAccessList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.db")
	if err := os.WriteFile(path, []byte("keys"), 0o600); err != nil {
		t.Fatal(err)
	}
	grantEveryone(t, path)
	if err := VerifyACL(path); err == nil {
		t.Fatal("a file granting Everyone full control passed verification")
	}

	changed, err := HardenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("a file granting Everyone was reported as already correct")
	}
	if err := VerifyACL(path); err != nil {
		t.Fatalf("still not protected after hardening: %v", err)
	}
	// The content is untouched.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keys" {
		t.Fatalf("content = %q", data)
	}
	// And a second pass is a no-op, so startup does not churn.
	changed, err = HardenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("an already protected file was reported as changed")
	}
}

// TestHardenDirProtectsFilesCreatedInside is the inheritance case: the directory
// is closed, and a file created in it afterwards is protected before anything
// writes to it.
func TestHardenDirProtectsFilesCreatedInside(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	grantEveryone(t, dir)
	if _, err := HardenDir(dir); err != nil {
		t.Fatal(err)
	}
	if err := VerifyACL(dir); err != nil {
		t.Fatalf("the directory is not protected: %v", err)
	}
	// A directory that still inherits would follow its parent if the parent were
	// opened later, so HardenDir has to own the list rather than share it.
	trusted, err := trustedPrincipals()
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyACLFor(dir, true, trusted.all, []*windows.SID{trusted.user}); err != nil {
		t.Fatalf("the directory still inherits: %v", err)
	}

	file := filepath.Join(dir, "instance.db")
	if err := os.WriteFile(file, []byte("keys"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyACL(file); err != nil {
		t.Fatalf("a file created in a protected directory is not protected: %v", err)
	}
	// The file inherits from a protected directory, which is the arrangement that
	// makes protection reach files nobody has opened yet; the flag belongs to the
	// directory.
	if err := VerifyACL(file); err != nil {
		t.Fatalf("the file's inherited access list is not restricted: %v", err)
	}
}

// TestHardenForAddsEveryRequestedPrincipal is the case that caught a real bug:
// a list naming SYSTEM and Administrators is a subset of the list the installer
// wants, so a "nothing untrusted" check passed while the account that had to read
// the file was missing from it.
func TestHardenForAddsEveryRequestedPrincipal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vole.toml")
	if err := os.WriteFile(path, []byte("data_dir = 'C:\\data'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatal(err)
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	users, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		t.Fatal(err)
	}

	// Start from the half the package installer would write first.
	if err := HardenFor(path, false, []*windows.SID{system, administrators}); err != nil {
		t.Fatal(err)
	}
	// Then ask for one more principal, as a service install does for its account.
	if err := HardenFor(path, false, []*windows.SID{system, administrators, users}); err != nil {
		t.Fatal(err)
	}
	if err := verifyACLFor(path, false, []*windows.SID{system, administrators, users}, []*windows.SID{users}); err != nil {
		t.Fatalf("the requested principal was not added: %v", err)
	}
}

// TestVerifyACLRejectsAnotherAccount checks the half a DACL rewrite cannot fix:
// a secret owned by an account that has no business holding one is refused rather
// than accepted as somebody else's problem.
func TestVerifyACLRejectsAnotherAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instance.db")
	if err := os.WriteFile(path, []byte("keys"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Take ownership away from this account. That needs SeRestorePrivilege, so on
	// a test runner without it the case cannot be built; skipping is better than a
	// test that silently stops checking anything.
	world, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION, world, nil, nil, nil); err != nil {
		t.Skipf("cannot set the owner without SeRestorePrivilege: %v", err)
	}
	if err := VerifyACL(path); err == nil {
		t.Fatal("a file owned by Everyone passed verification")
	}
}

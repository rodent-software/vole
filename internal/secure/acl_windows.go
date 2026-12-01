//go:build windows

package secure

// A secret file is protected with a DACL on Windows, not a mode: the mode bits
// of a Windows file record only the read-only attribute, so "0600" there would
// mean "read-only", which protects nothing and breaks the service that has to
// write its own key.
//
// The rule this file applies is the unix rule in the platform's terms: the file
// is owned by the account that runs the service and its access list names that
// account, the local system account, and the local administrators, and nobody
// else. Administrators are included for the same reason root is not excluded on
// unix — they can take the file with a privilege anyway — and system is included
// because services are commonly launched that way.

import (
	"fmt"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileAllAccess is FILE_ALL_ACCESS: what an account that may hold a secret gets,
// and the only access a DACL this package writes is allowed to name.
const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff

// trusted is the set of principals that may hold a secret, with the service
// account first: it is the one that must always be present.
type trusted struct {
	user *windows.SID
	all  []*windows.SID
}

// trustedPrincipals reads the account this process runs as and the two machine
// principals that stand in for unix's root. Reading it per call rather than once
// at startup keeps a test that changes identity from seeing a stale answer.
func trustedPrincipals() (*trusted, error) {
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("read the account this process runs as: %w", err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return nil, fmt.Errorf("build the local system SID: %w", err)
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return nil, fmt.Errorf("build the administrators SID: %w", err)
	}
	t := &trusted{user: tokenUser.User.Sid, all: []*windows.SID{tokenUser.User.Sid}}
	for _, sid := range []*windows.SID{system, administrators} {
		if !t.user.Equals(sid) {
			t.all = append(t.all, sid)
		}
	}
	return t, nil
}

// name renders a principal for an error message. The two machine principals and
// the service account have names; anything else is shown as its SID, which is
// exact and needs no directory round trip.
func (t *trusted) name(sid *windows.SID) string {
	switch {
	case t.user.Equals(sid):
		return "this account"
	case sid.IsWellKnown(windows.WinLocalSystemSid):
		return `NT AUTHORITY\SYSTEM`
	case sid.IsWellKnown(windows.WinBuiltinAdministratorsSid):
		return `BUILTIN\Administrators`
	}
	return sid.String()
}

func (t *trusted) includes(sid *windows.SID) bool {
	for _, allowed := range t.all {
		if allowed.Equals(sid) {
			return true
		}
	}
	return false
}

// tightenFile replaces the file's DACL with one that grants access only to the
// principals that may hold a secret. It reports whether it had to change
// anything.
func tightenFile(path string, _ os.FileMode) (bool, error) {
	return harden(path, false)
}

// tightenDir does the same for a directory, with its entries inheritable so a
// file created inside is protected before anything is written to it.
func tightenDir(path string, _ os.FileMode) (bool, error) {
	return harden(path, true)
}

// harden rewrites path's access list and removes the entries it inherited, then
// reads the result back. A file that already grants access to the right
// principals and nobody else is left alone, so startup does not churn.
func harden(path string, dir bool) (bool, error) {
	if err := verifyACL(path, dir); err == nil {
		return false, nil
	}
	if err := setACL(path, dir); err != nil {
		return false, err
	}
	// SetNamedSecurityInfo reports that the object stored a DACL, not that the
	// DACL is the one this package meant. An instance that cannot protect its
	// secrets must not go on to serve them, so the result is checked.
	if err := verifyACL(path, dir); err != nil {
		return false, fmt.Errorf("%s: access was rewritten but is still not restricted: %w", path, err)
	}
	return true, nil
}

// setACL writes a protected DACL naming only the trusted principals. The DACL is
// explicit rather than merged because an inherited entry is exactly what must not
// survive: a data directory at the root of a volume starts out readable by Users.
func setACL(path string, dir bool) error {
	t, err := trustedPrincipals()
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	inheritance := uint32(windows.NO_INHERITANCE)
	if dir {
		inheritance = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	entries := make([]windows.EXPLICIT_ACCESS, 0, len(t.all))
	// TrusteeValue holds a uintptr, which the garbage collector does not follow,
	// so the SIDs are pinned for as long as the entries reference them.
	var pinner runtime.Pinner
	defer pinner.Unpin()
	for _, sid := range t.all {
		pinner.Pin(sid)
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: fileAllAccess,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       inheritance,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_USER,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		})
	}
	dacl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return fmt.Errorf("%s: build an access list: %w", path, err)
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
	runtime.KeepAlive(dacl)
	if err != nil {
		return fmt.Errorf("%s: set the access list: %w", path, err)
	}
	return nil
}

// VerifyACL reports whether path is protected the way a secret has to be: it is
// owned by a trusted principal and its access list grants only trusted
// principals, each of them full control, and no entry is a deny or an audit.
//
// A DACL of zero entries and an absent DACL both mean "everyone", which is why
// they are errors here rather than a file to fix later.
func VerifyACL(path string) error { return verifyACL(path, false) }

// verifyACL is VerifyACL with the directory rule: a directory that may hold
// secrets must also have stopped inheriting. A file inside a protected directory
// inherits entries that the directory's own protection keeps fixed, so files do
// not need the flag themselves; a directory that still inherits can be opened by
// a later change to its parent, which is the kind of change nobody notices.
func verifyACL(path string, requireProtected bool) error {
	t, err := trustedPrincipals()
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("%s: read its security: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("%s: read its owner: %w", path, err)
	}
	if owner == nil || !t.includes(owner) {
		return fmt.Errorf("%s is owned by %s, expected %s", path, t.name(owner), t.name(t.user))
	}
	if requireProtected {
		control, _, err := sd.Control()
		if err != nil {
			return fmt.Errorf("%s: read its control flags: %w", path, err)
		}
		if control&windows.SE_DACL_PROTECTED == 0 {
			return fmt.Errorf("%s inherits access from its parent, expected an access list of its own", path)
		}
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("%s: read its access list: %w", path, err)
	}
	if dacl == nil {
		return fmt.Errorf("%s has no access list, which grants everyone full control", path)
	}
	granted := false
	for i := 0; i < int(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, uint32(i), &ace); err != nil {
			return fmt.Errorf("%s: read access entry %d: %w", path, i, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("%s has an access entry of type %d, expected an allow entry", path, ace.Header.AceType)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !t.includes(sid) {
			return fmt.Errorf("%s grants %s access, expected only %s", path, t.name(sid), t.name(t.user))
		}
		if mask := uint32(ace.Mask); mask&fileAllAccess != fileAllAccess {
			return fmt.Errorf("%s gives %s %#x, expected full control %#x", path, t.name(sid), mask, uint32(fileAllAccess))
		}
		if t.user.Equals(sid) {
			granted = true
		}
	}
	if !granted {
		return fmt.Errorf("%s does not grant %s access", path, t.name(t.user))
	}
	return nil
}

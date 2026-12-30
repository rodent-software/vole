package web

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/pin"
)

const testSSHKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGgdDZ7lNkdo2CJTub0Tf4bRdlDZ5OuikfSKbWxUkPoZ test@example"
const testSSHKey2 = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIN/DrUu4zSSEwuUZXxdd2Hnpu58as/cCmEY2jWz6XW3p bob@example"

func TestAccountPageAndWrites(t *testing.T) {
	t.Parallel()
	f := newWebFixture(t)
	if rw := f.do(t, "alice", f.web.AccountPage, "GET", "/-/account", nil, nil); rw.Code != http.StatusOK {
		t.Fatalf("AccountPage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.AccountPage, "GET", "/-/account?tab=security&saved=key-added", nil, nil); rw.Code != http.StatusOK {
		t.Fatalf("AccountPage security = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.AccountPage, "GET", "/-/account", nil, nil); rw.Code == http.StatusOK {
		t.Fatal("anonymous AccountPage rendered")
	}

	rw := f.do(t, "alice", f.web.SaveAccountBio, "POST", "/-/account/bio", url.Values{"bio": {"Hello **world**"}}, nil)
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("SaveAccountBio = %d: %s", rw.Code, rw.Body)
	}
	acct, err := f.ident.Find("alice")
	if err != nil || acct.Bio != "Hello **world**" {
		t.Fatalf("saved bio = %+v, %v", acct, err)
	}
	tooLong := strings.Repeat("x", identity.MaxBio+1)
	if rw := f.do(t, "alice", f.web.SaveAccountBio, "POST", "/-/account/bio", url.Values{"bio": {tooLong}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("too-long bio = %d", rw.Code)
	}

	// SSH keys.
	if rw := f.do(t, "alice", f.web.AddAccountKey, "POST", "/-/account/keys", url.Values{"key": {" "}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("empty key = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.AddAccountKey, "POST", "/-/account/keys", url.Values{"key": {"not-a-key"}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("invalid key = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.AddAccountKey, "POST", "/-/account/keys", url.Values{"key": {testSSHKey}, "label": {"laptop"}}, nil); rw.Code != http.StatusSeeOther {
		t.Fatalf("add key = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.AddAccountKey, "POST", "/-/account/keys", url.Values{"key": {testSSHKey}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("duplicate key = %d", rw.Code)
	}
	keys, err := f.ident.Keys("alice")
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys = %+v, %v", keys, err)
	}
	fp := keys[0].Fingerprint
	if rw := f.do(t, "alice", f.web.RenameAccountKey, "POST", "/-/account/keys/rename", url.Values{}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("rename empty key = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.RenameAccountKey, "POST", "/-/account/keys/rename", url.Values{"fingerprint": {"missing"}, "label": {"x"}}, nil); rw.Code != http.StatusNotFound {
		t.Fatalf("rename missing key = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.RenameAccountKey, "POST", "/-/account/keys/rename", url.Values{"fingerprint": {fp}, "label": {"new label"}}, nil); rw.Code != http.StatusSeeOther {
		t.Fatalf("rename key = %d: %s", rw.Code, rw.Body)
	}

	// Passkeys: add one while there is no SSH key so the last-credential guard
	// can be exercised, then remove it after adding the key.
	if err := f.ident.AddCredential("alice", identity.Credential{ID: []byte("passkey-one"), PublicKey: []byte("public"), Label: "phone"}, "alice"); err != nil {
		t.Fatal(err)
	}
	credID := base64.RawURLEncoding.EncodeToString([]byte("passkey-one"))
	if rw := f.do(t, "alice", f.web.RenameAccountPasskey, "POST", "/-/account/passkeys/rename", url.Values{"credential": {"%%%bad"}, "label": {"x"}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("rename bad passkey = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.RenameAccountPasskey, "POST", "/-/account/passkeys/rename", url.Values{"credential": {credID}, "label": {"phone 2"}}, nil); rw.Code != http.StatusSeeOther {
		t.Fatalf("rename passkey = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.RenameAccountPasskey, "POST", "/-/account/passkeys/rename", url.Values{"credential": {base64.RawURLEncoding.EncodeToString([]byte("missing"))}, "label": {"x"}}, nil); rw.Code != http.StatusNotFound {
		t.Fatalf("rename missing passkey = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.RemoveAccountPasskey, "POST", "/-/account/passkeys/remove", url.Values{"credential": {"%%%bad"}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("remove bad passkey = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.RemoveAccountPasskey, "POST", "/-/account/passkeys/remove", url.Values{"credential": {base64.RawURLEncoding.EncodeToString([]byte("missing"))}}, nil); rw.Code != http.StatusNotFound {
		t.Fatalf("remove missing passkey = %d", rw.Code)
	}
	// Remove the SSH key first so the passkey is the only credential.
	if rw := f.do(t, "alice", f.web.RemoveAccountKey, "POST", "/-/account/keys/remove", url.Values{}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("remove empty key = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.RemoveAccountKey, "POST", "/-/account/keys/remove", url.Values{"fingerprint": {fp}}, nil); rw.Code != http.StatusSeeOther {
		t.Fatalf("remove key = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.RemoveAccountPasskey, "POST", "/-/account/passkeys/remove", url.Values{"credential": {credID}}, nil); rw.Code != http.StatusConflict {
		t.Fatalf("remove last passkey = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.RemoveAccountKey, "POST", "/-/account/keys/remove", url.Values{"fingerprint": {"missing"}}, nil); rw.Code == http.StatusSeeOther {
		t.Fatal("remove missing key succeeded")
	}
	if _, err := f.ident.AddKeyWithLabel("alice", testSSHKey, "second", "alice"); err != nil {
		t.Fatal(err)
	}
	if rw := f.do(t, "alice", f.web.RemoveAccountPasskey, "POST", "/-/account/passkeys/remove", url.Values{"credential": {credID}}, nil); rw.Code != http.StatusSeeOther {
		t.Fatalf("remove passkey with key = %d: %s", rw.Code, rw.Body)
	}

	// Sessions: revoke one other session and then all others.
	other, err := f.sessions.Create("alice", nil, "other")
	if err != nil {
		t.Fatal(err)
	}
	if rw := f.do(t, "alice", f.web.RemoveAccountSession, "POST", "/-/account/sessions/remove", url.Values{}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("remove empty session = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.RemoveAccountSession, "POST", "/-/account/sessions/remove", url.Values{"session": {f.session.ID}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("remove current session = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.RemoveAccountSession, "POST", "/-/account/sessions/remove", url.Values{"session": {other.ID}}, nil); rw.Code != http.StatusSeeOther {
		t.Fatalf("remove other session = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.RemoveOtherAccountSessions, "POST", "/-/account/sessions/remove-others", url.Values{}, nil); rw.Code != http.StatusSeeOther {
		t.Fatalf("remove other sessions = %d: %s", rw.Code, rw.Body)
	}
}

func TestAdminPagesUsersAndRepoActions(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	if rw := f.do(t, "", f.web.AdminPage, "GET", "/-/admin", nil, nil); rw.Code == http.StatusOK {
		t.Fatal("anonymous AdminPage rendered")
	}
	if rw := f.do(t, "alice", f.web.AdminPage, "GET", "/-/admin", nil, nil); rw.Code != http.StatusNotFound {
		t.Fatalf("non-admin AdminPage = %d", rw.Code)
	}
	for _, tab := range []string{"", "overview", "storage", "runners", "configuration", "accounts", "audit", "bogus"} {
		target := "/-/admin"
		if tab != "" {
			target += "?tab=" + tab
		}
		if rw := f.do(t, "root", f.web.AdminPage, "GET", target, nil, nil); rw.Code != http.StatusOK {
			t.Fatalf("AdminPage %s = %d: %s", target, rw.Code, rw.Body)
		}
	}
	if rw := f.do(t, "root", f.web.AdminUsersPage, "GET", "/-/users", nil, nil); rw.Code != http.StatusMovedPermanently {
		t.Fatalf("AdminUsersPage = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.AdminUserPage, "GET", "/-/users/bob", nil, map[string]string{"name": "bob"}); rw.Code != http.StatusOK {
		t.Fatalf("AdminUserPage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.AdminUserPage, "GET", "/-/users/missing", nil, map[string]string{"name": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("AdminUserPage missing = %d", rw.Code)
	}

	// Create user, invalid role, duplicate; create bot and guards.
	if rw := f.do(t, "root", f.web.CreateAdminUser, "POST", "/-/users", url.Values{"name": {"carol"}, "role": {"contributor"}}, nil); rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "invite") {
		t.Fatalf("CreateAdminUser = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.CreateAdminUser, "POST", "/-/users", url.Values{"name": {"dave"}, "role": {"bogus"}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("CreateAdminUser bad role = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.CreateAdminUser, "POST", "/-/users", url.Values{"name": {"carol"}, "role": {"contributor"}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("CreateAdminUser duplicate = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.CreateAdminBot, "POST", "/-/users/bot", url.Values{"name": {"bot1"}, "role": {"contributor"}, "key": {testSSHKey}}, nil); rw.Code != http.StatusSeeOther {
		t.Fatalf("CreateAdminBot = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.CreateAdminBot, "POST", "/-/users/bot", url.Values{"name": {"bot2"}, "role": {"bad"}, "key": {testSSHKey}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("CreateAdminBot bad role = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.CreateAdminBot, "POST", "/-/users/bot", url.Values{"name": {"bot2"}, "role": {"contributor"}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("CreateAdminBot empty key = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.CreateAdminBot, "POST", "/-/users/bot", url.Values{"name": {"bot2"}, "role": {"contributor"}, "key": {testSSHKey}}, nil); rw.Code == http.StatusSeeOther {
		t.Fatal("CreateAdminBot duplicate key succeeded")
	}

	// User actions.
	if rw := f.do(t, "root", f.web.SetAdminUserRole, "POST", "/-/users/carol/role", url.Values{"role": {"reader"}}, map[string]string{"name": "carol"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("SetAdminUserRole = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.SetAdminUserRole, "POST", "/-/users/carol/role", url.Values{"role": {"bad"}}, map[string]string{"name": "carol"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("SetAdminUserRole bad = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.SetAdminUserRole, "POST", "/-/users/missing/role", url.Values{"role": {"reader"}}, map[string]string{"name": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("SetAdminUserRole missing = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.InviteAdminUser, "POST", "/-/users/bob/invite", url.Values{}, map[string]string{"name": "bob"}); rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "invite") {
		t.Fatalf("InviteAdminUser = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.RevokeAdminUserSessions, "POST", "/-/users/bob/sessions", url.Values{}, map[string]string{"name": "bob"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("RevokeAdminUserSessions = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.AddAdminUserKey, "POST", "/-/users/bob/keys", url.Values{}, map[string]string{"name": "bob"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("AddAdminUserKey empty = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.AddAdminUserKey, "POST", "/-/users/bob/keys", url.Values{"key": {testSSHKey2}}, map[string]string{"name": "bob"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("AddAdminUserKey = %d: %s", rw.Code, rw.Body)
	}
	bobKeys, err := f.ident.Keys("bob")
	if err != nil || len(bobKeys) != 1 {
		t.Fatalf("bob keys = %+v, %v", bobKeys, err)
	}
	if rw := f.do(t, "root", f.web.RemoveAdminUserKey, "POST", "/-/users/bob/keys", url.Values{}, map[string]string{"name": "bob"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("RemoveAdminUserKey empty = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.RemoveAdminUserKey, "POST", "/-/users/bob/keys", url.Values{"fingerprint": {bobKeys[0].Fingerprint}}, map[string]string{"name": "bob"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("RemoveAdminUserKey = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.RetireAdminUser, "POST", "/-/users/carol/retire", url.Values{"confirm": {"wrong"}}, map[string]string{"name": "carol"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("RetireAdminUser wrong confirm = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.RetireAdminUser, "POST", "/-/users/carol/retire", url.Values{"confirm": {"carol"}}, map[string]string{"name": "carol"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("RetireAdminUser = %d: %s", rw.Code, rw.Body)
	}

	// Repositories and pins.
	if rw := f.do(t, "root", f.web.AdminNewRepoPage, "GET", "/-/admin/repos/new", nil, nil); rw.Code != http.StatusOK {
		t.Fatalf("AdminNewRepoPage = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.CreateAdminRepo, "POST", "/-/admin/repos", url.Values{"name": {"roadmap"}, "visibility": {"public"}, "description": {"Roadmap repo"}}, nil); rw.Code != http.StatusSeeOther {
		t.Fatalf("CreateAdminRepo = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.CreateAdminRepo, "POST", "/-/admin/repos", url.Values{"name": {"roadmap"}, "visibility": {"public"}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("CreateAdminRepo duplicate = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.CreateAdminRepo, "POST", "/-/admin/repos", url.Values{"name": {"bad2"}, "visibility": {"secret"}}, nil); rw.Code != http.StatusBadRequest {
		t.Fatalf("CreateAdminRepo bad visibility = %d", rw.Code)
	}
	pins, err := pin.Open(f.users)
	if err != nil {
		t.Fatal(err)
	}
	defer pins.Close()
	f.web.Pins = pins
	if rw := f.do(t, "root", f.web.PinRepo, "POST", "/-/admin/repos/demo/pin", url.Values{"next": {"/"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("PinRepo = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.UnpinRepo, "POST", "/-/admin/repos/demo/unpin", url.Values{"next": {"https://evil.test"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("UnpinRepo = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "root", f.web.PinRepo, "POST", "/-/admin/repos/missing/pin", url.Values{}, map[string]string{"name": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("PinRepo missing = %d", rw.Code)
	}
}

func TestAdminRepositoryAccessWrites(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	if rw := f.do(t, "root", f.web.SettingsPage, "GET", "/demo/settings?tab=access", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Settings access page = %d: %s", rw.Code, rw.Body)
	}
	rw := f.do(t, "root", f.web.SaveRepositoryAccess, "POST", "/demo/settings", url.Values{
		"default": {"read"}, "approvals": {"1"}, "checks": {"on"}, "require_linked_issue": {"on"}, "require_resolved_findings": {"on"},
		"protected": {"refs/heads/main\nrefs/heads/release/*"}, "role:alice": {"maintain"},
	}, map[string]string{"name": "demo"})
	if rw.Code != http.StatusSeeOther {
		t.Fatalf("SaveRepositoryAccess = %d: %s", rw.Code, rw.Body)
	}
	acl, err := m.ACL()
	if err != nil || acl.Default != "reader" || acl.RequiredApprovals() != 1 || !acl.RequiresChecks() || !acl.RequiresLinkedIssue() || !acl.RequiresResolvedFindings() {
		t.Fatalf("saved ACL = %+v, %v", acl, err)
	}
	for name, form := range map[string]url.Values{
		"bad default":   {"default": {"bogus"}, "approvals": {"1"}},
		"bad approvals": {"default": {"read"}, "approvals": {"-1"}},
		"bad protected": {"default": {"read"}, "approvals": {"1"}, "protected": {"["}},
		"bad role":      {"default": {"read"}, "approvals": {"1"}, "role:alice": {"bogus"}},
	} {
		if rw := f.do(t, "root", f.web.SaveRepositoryAccess, "POST", "/demo/settings", form, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, rw.Code)
		}
	}
	if rw := f.do(t, "bob", f.web.SaveRepositoryAccess, "POST", "/demo/settings", url.Values{"default": {"read"}, "approvals": {"1"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
		t.Fatalf("non-admin SaveRepositoryAccess = %d", rw.Code)
	}
	if rw := f.do(t, "root", f.web.AddRepositoryAccess, "POST", "/demo/settings/access", url.Values{"new_account": {"bob"}, "new_role": {"contributor"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("AddRepositoryAccess = %d: %s", rw.Code, rw.Body)
	}
	for name, form := range map[string]url.Values{
		"empty account": {"new_account": {""}, "new_role": {"contribute"}},
		"missing":       {"new_account": {"nobody"}, "new_role": {"contribute"}},
		"bad role":      {"new_account": {"bob"}, "new_role": {"bogus"}},
		"none role":     {"new_account": {"bob"}, "new_role": {"none"}},
	} {
		if rw := f.do(t, "root", f.web.AddRepositoryAccess, "POST", "/demo/settings/access", form, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, rw.Code)
		}
	}
	// Non-admin and bad account guards on the add form.
	if rw := f.do(t, "bob", f.web.AddRepositoryAccess, "POST", "/demo/settings/access", url.Values{"new_account": {"bob"}, "new_role": {"contributor"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
		t.Fatalf("non-admin AddRepositoryAccess = %d", rw.Code)
	}
}

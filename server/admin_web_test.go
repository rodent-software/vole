package server_test

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/forge/access"
)

func TestRepositoryAccessSettings(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	f.addWriter(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	// Access rules are instance-admin settings, so they are a tab on the
	// repository's own Settings page rather than a separate admin surface.
	resp, body := f.browserGet(t, "/"+f.repo+"/settings?tab=access", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("settings page = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `id="access"`) {
		t.Fatalf("settings page has no access section:\n%s", body)
	}
	for _, want := range []string{"Default role", "Approvals required", "Require a linked issue", "Require requested changes", "wilbur"} {
		if !strings.Contains(body, want) {
			t.Fatalf("access section does not show %q:\n%s", want, body)
		}
	}
	// The section is rendered from its own view, so the form must still name the
	// repository it posts to rather than an empty path.
	if action := `action="/` + f.repo + `/settings/access"`; !strings.Contains(body, action) {
		t.Fatalf("access section does not post to %s:\n%s", action, body)
	}

	form := url.Values{
		"csrf":                 {sess.CSRF},
		"default":              {"read"},
		"approvals":            {"2"},
		"require_linked_issue": {"on"},
		"protected":            {"refs/heads/main\nrefs/heads/release/*"},
		"role:" + f.ownerID:    {"admin"},
		"role:" + f.writerID:   {"maintain"},
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/settings/access", cookie, form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/"+f.repo+"/settings?tab=access&saved=access#access" {
		t.Fatalf("save = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, body := f.browserGet(t, "/"+f.repo+"/settings?tab=access&saved=access", cookie); resp.StatusCode != 200 || !strings.Contains(body, "Access rules saved") {
		t.Fatalf("saved access page = %d:\n%s", resp.StatusCode, body)
	}

	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if acl.Default != "reader" {
		t.Fatalf("default role = %q", acl.Default)
	}
	if got := acl.RequiredApprovals(); got != 2 {
		t.Fatalf("approvals = %d, want 2", got)
	}
	if acl.RequiresChecks() {
		t.Fatal("checks stayed required after an unchecked save")
	}
	if !acl.RequiresLinkedIssue() {
		t.Fatal("linked-issue rule was not saved")
	}
	if acl.RequiresResolvedFindings() {
		t.Fatal("unchecking the findings gate did not disable it")
	}
	if got := strings.Join(acl.Protected, ","); got != "refs/heads/main,refs/heads/release/*" {
		t.Fatalf("protected = %q", got)
	}
	if acl.Entries[f.ownerID] != "admin" || acl.Entries[f.writerID] != "maintainer" {
		t.Fatalf("entries = %v", acl.Entries)
	}
	entry, err := f.srv.Index.Get(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if entry.ACLDefault != "reader" || entry.ACLPrincipals != 2 {
		t.Fatalf("index entry = %+v", entry)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "web.admin.acl") {
		t.Fatalf("ACL change was not audited:\n%s", audit)
	}
	if code, _ := f.get("/" + f.repo); code != 200 {
		t.Fatalf("default read did not publish the repository: %d", code)
	}

	// A second save exercises checks on, zero approvals, and removing an entry
	// by setting the role back to none.
	form.Set("checks", "on")
	form.Set("require_resolved_findings", "on")
	form.Set("approvals", "0")
	form.Set("role:"+f.writerID, "none")
	resp, _ = f.browserPost(t, "/"+f.repo+"/settings/access", cookie, form)
	if resp.StatusCode != 303 {
		t.Fatalf("second save = %d", resp.StatusCode)
	}
	acl, err = m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if !acl.RequiresChecks() || acl.RequiredApprovals() != 0 {
		t.Fatalf("policy = checks %t approvals %d", acl.RequiresChecks(), acl.RequiredApprovals())
	}
	if !acl.RequiresResolvedFindings() {
		t.Fatal("checking the findings gate did not enable it")
	}
	if _, ok := acl.Entries[f.writerID]; ok {
		t.Fatalf("role none did not remove the entry: %v", acl.Entries)
	}
}

// A pattern the hook can never match must be refused by the form, not stored and
// echoed back by the settings page as if the branch were protected.
func TestRepositoryAccessRefusesAPatternThatCannotMatch(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	form := url.Values{
		"csrf":      {sess.CSRF},
		"default":   {"contribute"},
		"approvals": {"1"},
		"protected": {"refs/head/main"},
	}
	resp, body := f.browserPost(t, "/"+f.repo+"/settings/access", cookie, form)
	if resp.StatusCode != 400 {
		t.Fatalf("a pattern that cannot match was saved: %d", resp.StatusCode)
	}
	if !strings.Contains(body, "refs/heads/main") {
		t.Fatalf("the refusal does not name the fix:\n%s", body)
	}
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if acl, err := m.ACL(); err != nil {
		t.Fatal(err)
	} else if len(acl.Protected) != 0 {
		t.Fatalf("the refusal stored %v", acl.Protected)
	}

	// A valid pattern still saves and round-trips through the page.
	form.Set("protected", "refs/heads/main\nrefs/heads/release/*")
	resp, _ = f.browserPost(t, "/"+f.repo+"/settings/access", cookie, form)
	if resp.StatusCode != 303 {
		t.Fatalf("valid save = %d", resp.StatusCode)
	}
	if acl, err := m.ACL(); err != nil {
		t.Fatal(err)
	} else if got := strings.Join(acl.Protected, ","); got != "refs/heads/main,refs/heads/release/*" {
		t.Fatalf("protected = %q", got)
	}
}

func TestInstanceAdminCanBrowsePrivateRepoWithoutACLEntry(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)

	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_operator"))
	op, err := f.srv.Identity.Create("operator", pub, "test")
	if err != nil {
		t.Fatal(err)
	}

	// The operator is not in the repository ACL, so before the instance-admin
	// grant the repository is absent, exactly as it is for any other stranger.
	_, cookie := f.browserSession(t, op.Name)
	if resp, _ := f.browserGet(t, "/"+f.repo, cookie); resp.StatusCode != 404 {
		t.Fatalf("non-admin without a role = %d, want 404", resp.StatusCode)
	}

	if _, err := f.srv.Identity.SetAdmin(op.Name, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, op.Name)
	if sess == nil {
		t.Fatal("no session")
	}
	resp, body := f.browserGet(t, "/"+f.repo, cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("instance admin without a role = %d, want 200:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, f.repo) {
		t.Fatalf("repository page does not name %q:\n%s", f.repo, body)
	}
}

func TestRepositoryAccessRequiresInstanceAdmin(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)

	// Anonymous is sent to login; an authenticated non-admin gets the same 404
	// as a missing page.
	resp, _ := f.browserGet(t, "/-/users", "")
	if resp.StatusCode != 303 || !strings.Contains(resp.Header.Get("Location"), "/-/login") {
		t.Fatalf("anonymous users page = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	writerSess, writerCookie := f.browserSession(t, f.writerID)
	if resp, _ := f.browserGet(t, "/-/users", writerCookie); resp.StatusCode != 404 {
		t.Fatalf("non-admin users page = %d, want 404", resp.StatusCode)
	}
	// A maintainer may open the settings page for the repository's secrets, but the
	// instance-admin half of it must not be there.
	resp, maintainerBody := f.browserGet(t, "/"+f.repo+"/settings", writerCookie)
	if resp.StatusCode != 200 || !strings.Contains(maintainerBody, `id="secrets"`) {
		t.Fatalf("maintainer settings = %d", resp.StatusCode)
	}
	if strings.Contains(maintainerBody, `id="access"`) {
		t.Fatal("a maintainer saw the instance-admin access section")
	}
	if _, body := f.browserGet(t, "/", writerCookie); strings.Contains(body, `href="/-/admin"`) {
		t.Fatal("non-admin sees the Users link")
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/settings/access", writerCookie, url.Values{
		"csrf": {writerSess.CSRF}, "default": {"read"}, "approvals": {"0"},
	})
	if resp.StatusCode != 404 {
		t.Fatalf("non-admin access save = %d, want 404", resp.StatusCode)
	}

	// Promote the writer to instance admin. The instance Admin role governs
	// every repository, private ones included, so the settings page now opens
	// completely rather than showing only the access section.
	if _, err := f.srv.Identity.SetAdmin(f.writerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	resp, body := f.browserGet(t, "/"+f.repo+"/settings?tab=access", writerCookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `id="access"`) {
		t.Fatalf("instance-admin settings = %d:\n%s", resp.StatusCode, body)
	}
	// The repository's own fields and the destructive operations are separate
	// tabs, so they are read from those URLs too.
	resp, general := f.browserGet(t, "/"+f.repo+"/settings", writerCookie)
	if resp.StatusCode != 200 || !strings.Contains(general, "Default branch") {
		t.Fatalf("instance-admin general tab = %d:\n%s", resp.StatusCode, general)
	}
	resp, danger := f.browserGet(t, "/"+f.repo+"/settings?tab=danger", writerCookie)
	if resp.StatusCode != 200 {
		t.Fatalf("instance-admin danger tab = %d:\n%s", resp.StatusCode, danger)
	}
	for _, want := range []string{"Rename repository", "Delete repository"} {
		if !strings.Contains(danger, want) {
			t.Fatalf("instance admin does not see %q:\n%s", want, danger)
		}
	}
	if _, home := f.browserGet(t, "/", writerCookie); !strings.Contains(home, `href="/-/admin"`) {
		t.Fatal("instance admin does not see the Users link")
	}

	// Instance admin is Admin on every repository, so repository details save
	// through the same handler as they do for a repository admin.
	resp, _ = f.browserPost(t, "/"+f.repo+"/settings", writerCookie, url.Values{
		"csrf": {writerSess.CSRF}, "description": {"hijack"}, "default_branch": {"main"}, "visibility": {"private"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("instance-admin repository save = %d, want 303", resp.StatusCode)
	}

	form := url.Values{"default": {"read"}, "approvals": {"0"}}
	resp, _ = f.browserPost(t, "/"+f.repo+"/settings/access", writerCookie, form)
	if resp.StatusCode != 403 {
		t.Fatalf("missing CSRF = %d, want 403", resp.StatusCode)
	}
	form.Set("csrf", writerSess.CSRF)
	form.Set("approvals", "-1")
	if resp, body := f.browserPost(t, "/"+f.repo+"/settings/access", writerCookie, form); resp.StatusCode != 400 || !strings.Contains(body, "non-negative") {
		t.Fatalf("negative approvals = %d:\n%s", resp.StatusCode, body)
	}
	form.Set("approvals", "1")
	form.Set("default", "wizard")
	if resp, body := f.browserPost(t, "/"+f.repo+"/settings/access", writerCookie, form); resp.StatusCode != 400 || !strings.Contains(body, "unknown role") {
		t.Fatalf("unknown role = %d:\n%s", resp.StatusCode, body)
	}
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if acl.Default == "reader" {
		t.Fatal("rejected save changed the default role")
	}
}

func TestInstanceRoleIsNotFrozenIntoRepositoryACL(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)
	if _, err := f.srv.Identity.SetInstanceRole(f.writerID, access.Maintain, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	acl.Default = access.Read.String()
	if err := m.SetACL(acl, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	form := url.Values{
		"csrf": {sess.CSRF}, "default": {"read"}, "approvals": {"1"},
		"checks":             {"on"},
		"role:" + f.writerID: {"none"},
	}
	resp, body := f.browserPost(t, "/"+f.repo+"/settings/access", cookie, form)
	if resp.StatusCode != 303 {
		t.Fatalf("save access = %d:\n%s", resp.StatusCode, body)
	}
	acl, err = m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := acl.Entries[f.writerID]; ok {
		t.Fatalf("inherited instance role was written into the repo ACL: %v", acl.Entries)
	}
	if got := acl.RoleFor(f.writerID); got != access.Maintain {
		t.Fatalf("public instance role = %v, want maintain", got)
	}
}

func TestRepositoryAccessListsOnlyExplicitAccountsAndCanAddOne(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_carol"))
	if _, err := f.srv.Identity.Create("carol", pub, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/"+f.repo+"/settings?tab=access", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("settings = %d:\n%s", resp.StatusCode, body)
	}
	if strings.Contains(body, `name="role:carol"`) {
		t.Fatalf("carol has no repository entry but is in the access table:\n%s", body)
	}
	if !strings.Contains(body, `<option value="carol">carol</option>`) {
		t.Fatalf("carol is not offered in Add account:\n%s", body)
	}
	if action := `action="/` + f.repo + `/settings/access/add"`; !strings.Contains(body, action) {
		t.Fatalf("add-account form does not post to %s:\n%s", action, body)
	}

	form := url.Values{
		"csrf": {sess.CSRF}, "default": {"none"}, "approvals": {"1"},
		"new_account": {"carol"}, "new_role": {"contribute"},
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/settings/access/add", cookie, form)
	if resp.StatusCode != 303 {
		t.Fatalf("add account = %d:\n%s", resp.StatusCode, body)
	}
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if acl.Entries["carol"] != access.Contribute.String() {
		t.Fatalf("carol entry = %q, want contributor", acl.Entries["carol"])
	}
	_, body = f.browserGet(t, "/"+f.repo+"/settings?tab=access", cookie)
	if !strings.Contains(body, `name="role:carol"`) {
		t.Fatalf("carol is not in the access table after being added:\n%s", body)
	}
	if strings.Contains(body, `<option value="carol">carol</option>`) {
		t.Fatalf("carol is still offered in Add account after being added:\n%s", body)
	}
}

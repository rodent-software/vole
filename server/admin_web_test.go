package server_test

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdminAccessEditor(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	f.addWriter(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `href="/admin"`) {
		t.Fatalf("instance admin does not see the Admin link: %d", resp.StatusCode)
	}
	resp, body = f.browserGet(t, "/admin", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, f.repo) || !strings.Contains(body, "/access") {
		t.Fatalf("admin page = %d:\n%s", resp.StatusCode, body)
	}

	// The repository is private and the admin has no ACL entry beyond the owner
	// role; the admin route must still open it.
	resp, body = f.browserGet(t, "/admin/repos/"+f.repo+"/access", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("access page = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `class="admin-tabs"`) || !strings.Contains(body, `href="/admin" aria-current="page"`) {
		t.Fatalf("access page is missing the active admin tab:\n%s", body)
	}
	for _, want := range []string{"Default role", "Approvals required", "wilbur", "Runner"} {
		if !strings.Contains(body, want) {
			t.Fatalf("access page does not show %q:\n%s", want, body)
		}
	}

	form := url.Values{
		"csrf":                 {sess.CSRF},
		"default":              {"read"},
		"approvals":            {"2"},
		"protected":            {"refs/heads/main\nrefs/heads/release/*"},
		"role:" + f.ownerID:    {"admin"},
		"role:" + f.writerID:   {"maintain"},
		"runner:" + f.writerID: {"on"},
	}
	resp, _ = f.browserPost(t, "/admin/repos/"+f.repo+"/access", cookie, form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/admin/repos/"+f.repo+"/access?saved=1" {
		t.Fatalf("save = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if acl.Default != "read" {
		t.Fatalf("default role = %q", acl.Default)
	}
	if got := acl.RequiredApprovals(); got != 2 {
		t.Fatalf("approvals = %d, want 2", got)
	}
	if acl.RequiresChecks() {
		t.Fatal("checks stayed required after an unchecked save")
	}
	if got := strings.Join(acl.Protected, ","); got != "refs/heads/main,refs/heads/release/*" {
		t.Fatalf("protected = %q", got)
	}
	if acl.Entries[f.ownerID] != "admin" || acl.Entries[f.writerID] != "maintain" {
		t.Fatalf("entries = %v", acl.Entries)
	}
	if got := strings.Join(acl.Runners, ","); got != f.writerID {
		t.Fatalf("runners = %q, want %s", got, f.writerID)
	}
	entry, err := f.srv.Index.Get(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if entry.ACLDefault != "read" || entry.ACLPrincipals != 2 {
		t.Fatalf("index entry = %+v", entry)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "web.admin.acl") {
		t.Fatalf("ACL change was not audited:\n%s", audit)
	}
	if code, _ := f.get("/r/" + f.repo); code != 200 {
		t.Fatalf("default read did not publish the repository: %d", code)
	}

	// A second save exercises checks on, zero approvals, and removing an entry
	// by setting the role back to none.
	form.Set("checks", "on")
	form.Set("approvals", "0")
	form.Set("role:"+f.writerID, "none")
	resp, _ = f.browserPost(t, "/admin/repos/"+f.repo+"/access", cookie, form)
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
	if _, ok := acl.Entries[f.writerID]; ok {
		t.Fatalf("role none did not remove the entry: %v", acl.Entries)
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
	if resp, _ := f.browserGet(t, "/r/"+f.repo, cookie); resp.StatusCode != 404 {
		t.Fatalf("non-admin without a role = %d, want 404", resp.StatusCode)
	}

	if _, err := f.srv.Identity.SetAdmin(op.Name, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, op.Name)
	if sess == nil {
		t.Fatal("no session")
	}
	resp, body := f.browserGet(t, "/r/"+f.repo, cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("instance admin without a role = %d, want 200:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, f.repo) {
		t.Fatalf("repository page does not name %q:\n%s", f.repo, body)
	}
}

func TestAdminAccessRequiresInstanceAdmin(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)

	// Anonymous is sent to login; an authenticated non-admin gets the same 404
	// as a missing page.
	resp, _ := f.browserGet(t, "/admin", "")
	if resp.StatusCode != 303 || !strings.Contains(resp.Header.Get("Location"), "/login") {
		t.Fatalf("anonymous admin = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	writerSess, writerCookie := f.browserSession(t, f.writerID)
	if resp, _ := f.browserGet(t, "/admin", writerCookie); resp.StatusCode != 404 {
		t.Fatalf("non-admin admin page = %d, want 404", resp.StatusCode)
	}
	if resp, _ := f.browserGet(t, "/admin/repos/"+f.repo+"/access", writerCookie); resp.StatusCode != 404 {
		t.Fatalf("non-admin access page = %d, want 404", resp.StatusCode)
	}
	if _, body := f.browserGet(t, "/", writerCookie); strings.Contains(body, `href="/admin"`) {
		t.Fatal("non-admin sees the Admin link")
	}
	resp, _ = f.browserPost(t, "/admin/repos/"+f.repo+"/access", writerCookie, url.Values{
		"csrf": {writerSess.CSRF}, "default": {"read"}, "approvals": {"0"},
	})
	if resp.StatusCode != 404 {
		t.Fatalf("non-admin save = %d, want 404", resp.StatusCode)
	}

	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	form := url.Values{"default": {"read"}, "approvals": {"0"}}
	resp, _ = f.browserPost(t, "/admin/repos/"+f.repo+"/access", cookie, form)
	if resp.StatusCode != 403 {
		t.Fatalf("missing CSRF = %d, want 403", resp.StatusCode)
	}
	form.Set("csrf", sess.CSRF)
	form.Set("approvals", "-1")
	if resp, body := f.browserPost(t, "/admin/repos/"+f.repo+"/access", cookie, form); resp.StatusCode != 400 || !strings.Contains(body, "non-negative") {
		t.Fatalf("negative approvals = %d:\n%s", resp.StatusCode, body)
	}
	form.Set("approvals", "1")
	form.Set("default", "wizard")
	if resp, body := f.browserPost(t, "/admin/repos/"+f.repo+"/access", cookie, form); resp.StatusCode != 400 || !strings.Contains(body, "unknown role") {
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
	if acl.Default == "read" {
		t.Fatal("rejected save changed the default role")
	}
}

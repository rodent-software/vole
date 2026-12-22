package server_test

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"rodent.software/vole/forge/access"
)

func TestRepositorySettingsSavesFields(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)

	work := workRepo(t, map[string]string{"readme.md": "hello\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	if _, errs, err := runGit(t, work, "branch", "develop"); err != nil {
		t.Fatalf("branch develop: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "develop:refs/heads/develop"); err != nil {
		t.Fatalf("push develop: %s", errs)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/"+f.repo+"/settings", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("settings page = %d: %s", resp.StatusCode, body)
	}
	for _, want := range []string{"Description", "Default branch", "Visibility", "develop"} {
		if !strings.Contains(body, want) {
			t.Fatalf("settings page does not show %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `id="access"`) {
		t.Fatal("a repository admin who is not an instance admin saw the access section")
	}

	form := url.Values{
		"csrf":           {sess.CSRF},
		"description":    {"A demo repository"},
		"default_branch": {"develop"},
		"visibility":     {"public"},
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/settings", cookie, form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/"+f.repo+"/settings?saved=1" {
		t.Fatalf("save = %d %q, want 303 to the saved page", resp.StatusCode, resp.Header.Get("Location"))
	}

	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "A demo repository" {
		t.Fatalf("description = %q", m.Description)
	}
	if m.DefaultBranch != "develop" || m.Git().Symref() != "develop" {
		t.Fatalf("default branch = %q, HEAD = %q", m.DefaultBranch, m.Git().Symref())
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if !acl.Can("", access.Read) {
		t.Fatal("public visibility did not grant anonymous read")
	}
	entry, err := f.srv.Index.Get(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Description != "A demo repository" || entry.DefaultBranch != "develop" || entry.ACLDefault != "reader" {
		t.Fatalf("index entry = %+v", entry)
	}
	if code, _ := f.get("/" + f.repo); code != 200 {
		t.Fatalf("public repository = %d, want 200", code)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "web.repo.settings") {
		t.Fatalf("settings change was not audited:\n%s", audit)
	}

	resp, body = f.browserGet(t, "/"+f.repo+"/settings?saved=1", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Settings saved") || !strings.Contains(body, "A demo repository") {
		t.Fatalf("saved page = %d:\n%s", resp.StatusCode, body)
	}

	form.Set("visibility", "private")
	resp, _ = f.browserPost(t, "/"+f.repo+"/settings", cookie, form)
	if resp.StatusCode != 303 {
		t.Fatalf("private save = %d", resp.StatusCode)
	}
	if code, _ := f.get("/" + f.repo); code != 404 {
		t.Fatalf("private repository = %d, want 404", code)
	}
}

func TestRepositorySettingsRequiresAdminAndValidInput(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	work := workRepo(t, map[string]string{"readme.md": "hello\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	// A private repository is a 404 to anonymous viewers, settings included.
	if code, _ := f.get("/" + f.repo + "/settings"); code != 404 {
		t.Fatalf("anonymous private settings = %d, want 404", code)
	}

	// A maintainer gets the page for its secrets section, and nothing else: the
	// repository's own fields stay with its admins.
	f.addWriter(t)
	writerSess, writerCookie := f.browserSession(t, f.writerID)
	resp, writerBody := f.browserGet(t, "/"+f.repo+"/settings", writerCookie)
	if resp.StatusCode != 200 {
		t.Fatalf("maintainer settings = %d, want 200", resp.StatusCode)
	}
	for _, adminOnly := range []string{"Default branch", "Visibility", "Rename repository", "Delete repository"} {
		if strings.Contains(writerBody, adminOnly) {
			t.Fatalf("a maintainer was offered %q", adminOnly)
		}
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/settings", writerCookie, url.Values{
		"csrf": {writerSess.CSRF}, "description": {"hijack"}, "default_branch": {"main"}, "visibility": {"public"},
	})
	if resp.StatusCode != 404 {
		t.Fatalf("maintainer save = %d, want 404", resp.StatusCode)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	if resp, _ := f.browserGet(t, "/"+f.repo+"/settings", cookie); resp.StatusCode != 200 {
		t.Fatalf("admin settings = %d, want 200", resp.StatusCode)
	}

	bad := url.Values{
		"csrf": {sess.CSRF}, "description": {"changed"}, "default_branch": {"nope"}, "visibility": {"public"},
	}
	resp, body := f.browserPost(t, "/"+f.repo+"/settings", cookie, bad)
	if resp.StatusCode != 400 || !strings.Contains(body, "does not exist") {
		t.Fatalf("unknown branch = %d:\n%s", resp.StatusCode, body)
	}
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "demo repo" || m.DefaultBranch != "main" {
		t.Fatalf("rejected save changed the repository: description=%q branch=%q", m.Description, m.DefaultBranch)
	}

	bad.Set("default_branch", "contrib/keenan/topic")
	if resp, body := f.browserPost(t, "/"+f.repo+"/settings", cookie, bad); resp.StatusCode != 400 || !strings.Contains(body, "contributor branch") {
		t.Fatalf("contributor branch = %d:\n%s", resp.StatusCode, body)
	}
	bad.Set("default_branch", "main")
	bad.Set("description", strings.Repeat("a", 501))
	if resp, body := f.browserPost(t, "/"+f.repo+"/settings", cookie, bad); resp.StatusCode != 400 || !strings.Contains(body, "500 characters") {
		t.Fatalf("long description = %d:\n%s", resp.StatusCode, body)
	}
	bad.Set("description", "one\ntwo")
	if resp, body := f.browserPost(t, "/"+f.repo+"/settings", cookie, bad); resp.StatusCode != 400 || !strings.Contains(body, "one line") {
		t.Fatalf("multiline description = %d:\n%s", resp.StatusCode, body)
	}
	bad.Set("description", "ok")
	bad.Del("csrf")
	if resp, _ := f.browserPost(t, "/"+f.repo+"/settings", cookie, bad); resp.StatusCode != 403 {
		t.Fatalf("missing CSRF = %d, want 403", resp.StatusCode)
	}
}

func TestRepositoryRenameAndDelete(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	form := url.Values{"csrf": {sess.CSRF}, "name": {"demo-renamed"}, "confirm": {"no"}}
	if resp, body := f.browserPost(t, "/"+f.repo+"/settings/rename", cookie, form); resp.StatusCode != 400 || !strings.Contains(body, "Confirm") {
		t.Fatalf("rename without confirmation = %d:\n%s", resp.StatusCode, body)
	}
	form.Set("confirm", "yes")
	form.Set("name", "Bad Name")
	if resp, _ := f.browserPost(t, "/"+f.repo+"/settings/rename", cookie, form); resp.StatusCode != 400 {
		t.Fatalf("invalid rename = %d, want 400", resp.StatusCode)
	}
	form.Set("name", "demo-renamed")
	resp, _ := f.browserPost(t, "/"+f.repo+"/settings/rename", cookie, form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/demo-renamed/settings" {
		t.Fatalf("rename = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := f.srv.Repos.Open(f.repo); err == nil {
		t.Fatal("the old name still opens")
	}
	m, err := f.srv.Repos.Open("demo-renamed")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "demo-renamed" {
		t.Fatalf("renamed repository = %q", m.Name)
	}
	if _, err := f.srv.Index.Get("demo-renamed"); err != nil {
		t.Fatalf("renamed repository is missing from the index: %v", err)
	}
	if resp, _ := f.browserGet(t, "/demo-renamed", cookie); resp.StatusCode != 200 {
		t.Fatalf("renamed page = %d, want 200", resp.StatusCode)
	}

	if resp, body := f.browserPost(t, "/demo-renamed/settings/delete", cookie, url.Values{
		"csrf": {sess.CSRF}, "confirm": {"wrong"},
	}); resp.StatusCode != 400 || !strings.Contains(body, "Type the repository name") {
		t.Fatalf("delete without confirmation = %d:\n%s", resp.StatusCode, body)
	}
	resp, _ = f.browserPost(t, "/demo-renamed/settings/delete", cookie, url.Values{
		"csrf": {sess.CSRF}, "confirm": {"demo-renamed"},
	})
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/" {
		t.Fatalf("delete = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if _, err := f.srv.Repos.Open("demo-renamed"); err == nil {
		t.Fatal("deleted repository still opens")
	}
	if _, err := f.srv.Index.Get("demo-renamed"); err == nil {
		t.Fatal("deleted repository still has an index row")
	}
	if resp, _ := f.browserGet(t, "/demo-renamed", cookie); resp.StatusCode != 404 {
		t.Fatalf("deleted page = %d, want 404", resp.StatusCode)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"web.repo.rename", "web.repo.delete"} {
		if !strings.Contains(string(audit), want) {
			t.Fatalf("audit is missing %s:\n%s", want, audit)
		}
	}
}

// The repository half of Settings owns the description, the default branch and the
// visibility. It must not write anything else back: the access half, the approval
// policy and the role entries belong to an instance admin, and a page that was
// loaded before their change would otherwise undo it.
func TestSettingsSaveLeavesAccessRulesAlone(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)
	writer := f.writerID

	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	n := 2
	checks := false
	if _, err := m.UpdateACL("test", func(a *access.ACL) error {
		a.ApprovalsRequired = &n
		a.ChecksRequired = &checks
		a.Protected = []string{"refs/heads/main"}
		a.Entries["ci-runner"] = "runner"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	form := url.Values{
		"csrf":           {sess.CSRF},
		"description":    {"changed"},
		"default_branch": {"main"},
		"visibility":     {"public"},
	}
	if resp, body := f.browserPost(t, "/"+f.repo+"/settings", cookie, form); resp.StatusCode != 303 {
		t.Fatalf("save = %d:\n%s", resp.StatusCode, body)
	}

	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if !acl.Can("", access.Read) {
		t.Fatal("the visibility change did not land")
	}
	if acl.RequiredApprovals() != 2 || acl.RequiresChecks() {
		t.Fatalf("the save rewrote the review policy: approvals %d checks %t",
			acl.RequiredApprovals(), acl.RequiresChecks())
	}
	if len(acl.Protected) != 1 || acl.Protected[0] != "refs/heads/main" {
		t.Fatalf("the save rewrote protection: %v", acl.Protected)
	}
	if acl.Entries["ci-runner"] != "runner" {
		t.Fatalf("the save rewrote the runner role: %v", acl.Entries)
	}
	if acl.RoleFor(writer) != access.Maintain {
		t.Fatalf("the save rewrote an entry: %v", acl.Entries)
	}
}

// Settings is one page with a tab per part. The row holds only the parts the
// viewer may open, and a viewer with one part gets no row: an empty-looking tab
// bar would promise destinations that are not there.
func TestSettingsTabsFollowTheViewersRole(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)
	_, cookie := f.browserSession(t, f.ownerID)

	// A repository admin who is not an instance admin owns the repository's own
	// fields, the secrets its jobs read, and the destructive operations. Access
	// rules stay with the instance.
	resp, body := f.browserGet(t, "/"+f.repo+"/settings", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("settings = %d:\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{"?tab=secrets", "?tab=danger", "General"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the tab row does not offer %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "?tab=access") || strings.Contains(body, `id="access"`) {
		t.Fatalf("a repository admin was offered the access tab:\n%s", body)
	}

	// A guessed tab the viewer cannot open falls back to the first one instead
	// of rendering an empty page or confirming that the section exists.
	resp, body = f.browserGet(t, "/"+f.repo+"/settings?tab=access", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `action="/`+f.repo+`/settings"`) {
		t.Fatalf("guessed tab = %d:\n%s", resp.StatusCode, body)
	}
	if strings.Contains(body, `id="access"`) {
		t.Fatalf("guessed tab leaked the access section:\n%s", body)
	}

	// A maintainer's whole page is the secrets tab, so it is drawn without a row.
	_, writerCookie := f.browserSession(t, f.writerID)
	resp, body = f.browserGet(t, "/"+f.repo+"/settings", writerCookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `id="secrets"`) {
		t.Fatalf("maintainer settings = %d:\n%s", resp.StatusCode, body)
	}
	if strings.Contains(body, `class="tabrow"`) {
		t.Fatalf("a one-tab page drew a tab row:\n%s", body)
	}

	// An instance admin owns the access rules too, so the row grows to four.
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	resp, body = f.browserGet(t, "/"+f.repo+"/settings?tab=access", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `id="access"`) {
		t.Fatalf("instance-admin access tab = %d:\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{"?tab=access", "?tab=secrets", "?tab=danger"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the instance admin's row does not offer %q:\n%s", want, body)
		}
	}
}

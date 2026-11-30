package server_test

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"rodent.software/vole/forge/access"
)

func TestAdminCreatesRepository(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/-/repos/new", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "New repository") || !strings.Contains(body, "Visibility") {
		t.Fatalf("new repository page = %d:\n%s", resp.StatusCode, body)
	}

	form := url.Values{
		"csrf":        {sess.CSRF},
		"name":        {"demo-two"},
		"visibility":  {"private"},
		"description": {"second repository"},
	}
	resp, _ = f.browserPost(t, "/-/repos", cookie, form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/demo-two/settings" {
		t.Fatalf("create = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	m, err := f.srv.Repos.Open("demo-two")
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "second repository" || m.DefaultBranch != "main" {
		t.Fatalf("new repository = %+v", m)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if acl.Default != "none" || len(acl.Entries) != 0 {
		t.Fatalf("new repository rules = %+v", acl)
	}
	if acl.Can("", access.Read) {
		t.Fatal("new repository is not private")
	}
	entry, err := f.srv.Index.Get("demo-two")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Description != "second repository" || entry.DefaultBranch != "main" {
		t.Fatalf("index entry = %+v", entry)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "web.admin.repo.create") || !strings.Contains(string(audit), "visibility=private") {
		t.Fatalf("creation was not audited:\n%s", audit)
	}

	form.Set("csrf", sess.CSRF)
	if resp, body := f.browserPost(t, "/-/repos", cookie, form); resp.StatusCode != 400 || !strings.Contains(body, "already exists") {
		t.Fatalf("duplicate = %d:\n%s", resp.StatusCode, body)
	}
	form.Set("name", "Bad Name")
	if resp, _ := f.browserPost(t, "/-/repos", cookie, form); resp.StatusCode != 400 {
		t.Fatalf("invalid name = %d, want 400", resp.StatusCode)
	}

	form.Set("name", "demo-public")
	form.Set("visibility", "public")
	resp, _ = f.browserPost(t, "/-/repos", cookie, form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/demo-public/settings" {
		t.Fatalf("public create = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	public, err := f.srv.Repos.Open("demo-public")
	if err != nil {
		t.Fatal(err)
	}
	publicACL, err := public.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if !publicACL.Can("", access.Read) || len(publicACL.Entries) != 0 {
		t.Fatalf("public repository rules = %+v", publicACL)
	}

	form.Set("name", "fourth")
	form.Set("visibility", "internal")
	if resp, body := f.browserPost(t, "/-/repos", cookie, form); resp.StatusCode != 400 || !strings.Contains(body, "private or public") {
		t.Fatalf("unknown visibility = %d:\n%s", resp.StatusCode, body)
	}

	form.Del("csrf")
	if resp, _ := f.browserPost(t, "/-/repos", cookie, form); resp.StatusCode != 403 {
		t.Fatalf("missing CSRF = %d, want 403", resp.StatusCode)
	}
}

package server_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/repo"
)

func (f *fixture) adminGet(t *testing.T, path string) (int, string) {
	t.Helper()
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, path, cookie)
	return resp.StatusCode, body
}

func TestAdminOverviewSummarizesTheInstance(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.adminGet(t, "/-/admin")
	if code != 200 {
		t.Fatalf("status page = %d:\n%s", code, body)
	}
	for _, want := range []string{
		"Overview", "Storage", "Runners", "Configuration", "Storage used", "Free space",
		"Users", "Repositories", "Page views", "Today (UTC)",
		"Recent admin activity", "Read the full audit log",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("status overview does not show %q:\n%s", want, body)
		}
	}
	for _, gone := range []string{
		"Service health", "All core services are responding", "Runners and queue",
		"Instance and access", "LFS objects", "Active people", "Instance admins", "Retired",
	} {
		if strings.Contains(body, gone) {
			t.Fatalf("status overview shows a section heading that belongs to another tab %q:\n%s", gone, body)
		}
	}
}

func TestAdminConfigurationShowsToAdmins(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) {
		c.InstanceName = "Acme Forge"
		c.PagesDomain = "pages.example.com"
		c.MaxBlobBytes = 1234
	})

	// The page is instance-admin only: anonymous goes to login, and a signed-in
	// non-admin gets the same 404 as a missing page.
	if resp, _ := f.browserGet(t, "/-/admin", ""); resp.StatusCode != http.StatusSeeOther || !strings.Contains(resp.Header.Get("Location"), "/-/login") {
		t.Fatalf("anonymous status page = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	f.addWriter(t)
	_, writerCookie := f.browserSession(t, f.writerID)
	if resp, _ := f.browserGet(t, "/-/admin?tab=configuration", writerCookie); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("non-admin status page = %d, want 404", resp.StatusCode)
	}

	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/-/admin?tab=configuration", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("admin status page = %d:\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{
		"Configuration", "Instance and access", "Acme Forge", "pages.example.com",
		"max_blob_bytes", "1.2 KiB (1234 bytes)", "built-in defaults",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("admin status page does not show %q:\n%s", want, body)
		}
	}
}

func TestAdminPagesAreNotCountedAsPageViews(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	for i := 0; i < 3; i++ {
		if code, _ := f.get("/"); code != 200 {
			t.Fatalf("anonymous page %d = %d", i, code)
		}
	}
	_, cookie := f.browserSession(t, f.ownerID)
	if resp, _ := f.browserGet(t, "/", cookie); resp.StatusCode != 200 {
		t.Fatalf("signed-in page = %d", resp.StatusCode)
	}

	stats, err := f.srv.Web.PageViews.Stats(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Today.Views != 4 || stats.Today.Users != 1 {
		t.Fatalf("today = %+v, want 4 views and 1 signed-in user", stats.Today)
	}

	// The status page must not count itself, or a monitor turns the metric into
	// a measure of polling.
	if code, _ := f.adminGet(t, "/-/admin"); code != 200 {
		t.Fatalf("status = %d", code)
	}
	stats, err = f.srv.Web.PageViews.Stats(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Today.Views != 4 {
		t.Fatalf("status page changed the view count to %d", stats.Today.Views)
	}
}

func TestAdminTabsSplitTheSections(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Repos.Create("private", repo.CreateOptions{Owner: f.ownerID, Description: "private example"}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(mustRepoNamed(t, f, "private")); err != nil {
		t.Fatal(err)
	}

	code, storage := f.adminGet(t, "/-/admin?tab=storage")
	if code != 200 || !strings.Contains(storage, "Repositories") || !strings.Contains(storage, "LFS and build objects") {
		t.Fatalf("storage tab = %d:\n%s", code, storage)
	}
	for _, gone := range []string{"Page views", "Runners and queue", "Instance and access"} {
		if strings.Contains(storage, gone) {
			t.Fatalf("storage tab shows %q:", gone)
		}
	}

	code, runners := f.adminGet(t, "/-/admin?tab=runners")
	if code != 200 || !strings.Contains(runners, "Runners and queue") || !strings.Contains(runners, "Queue") {
		t.Fatalf("runners tab = %d:\n%s", code, runners)
	}
	if strings.Contains(runners, "Storage used") || strings.Contains(runners, "Page views") {
		t.Fatalf("runners tab shows overview content:\n%s", runners)
	}

	code, config := f.adminGet(t, "/-/admin?tab=configuration")
	if code != 200 || !strings.Contains(config, "Configuration") || !strings.Contains(config, "Instance and access") {
		t.Fatalf("configuration tab = %d:\n%s", code, config)
	}
	if strings.Contains(config, "Storage used") || strings.Contains(config, "Runners and queue") {
		t.Fatalf("configuration tab shows another tab's content:\n%s", config)
	}
}

func mustRepoNamed(t *testing.T, f *fixture, name string) *repo.Meta {
	t.Helper()
	m, err := f.srv.Repos.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

package server_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/internal/audit"
)

// seedAudit replaces the instance's audit log with n records whose detail names
// the position, so a page test can say which end of the log it is looking at.
func seedAudit(t *testing.T, path string, n int, detail string) {
	t.Helper()
	var b strings.Builder
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		b.WriteString(audit.Format(audit.Record{
			Action:  "test.action",
			Actor:   "keenan",
			Subject: "demo",
			Detail:  fmt.Sprintf("%s-%d", detail, i),
		}, at.Add(time.Duration(i)*time.Second)))
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestAdminPageIsOnePageWithEveryTab(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.adminGet(t, "/-/admin")
	if code != http.StatusOK {
		t.Fatalf("GET /admin = %d:\n%s", code, body)
	}
	for _, want := range []string{
		"Overview", "Storage", "Runners", "Configuration", "Accounts", "Audit log",
		"/-/admin?tab=storage", "/-/admin?tab=runners", "/-/admin?tab=configuration",
		"/-/admin?tab=accounts", "/-/admin?tab=audit",
		"Storage used",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("admin overview does not show %q:\n%s", want, body)
		}
	}

	// Accounts is a tab now, not a separate page.
	code, accounts := f.adminGet(t, "/-/admin?tab=accounts")
	if code != http.StatusOK || !strings.Contains(accounts, "Invite a person") ||
		!strings.Contains(accounts, `href="/-/admin?tab=accounts" aria-current="page"`) {
		t.Fatalf("accounts tab = %d:\n%s", code, accounts)
	}
	if strings.Contains(accounts, "Storage used") {
		t.Fatalf("accounts tab shows overview content:\n%s", accounts)
	}

	code, log := f.adminGet(t, "/-/admin?tab=audit")
	if code != http.StatusOK || !strings.Contains(log, "Audit log") ||
		!strings.Contains(log, `href="/-/admin?tab=audit" aria-current="page"`) {
		t.Fatalf("audit tab = %d:\n%s", code, log)
	}
}

func TestAdminPageRequiresInstanceAdmin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addWriter(t)
	_, writerCookie := f.browserSession(t, f.writerID)

	if resp, _ := f.browserGet(t, "/-/admin", ""); resp.StatusCode != http.StatusSeeOther ||
		!strings.Contains(resp.Header.Get("Location"), "/-/login") {
		t.Fatalf("anonymous GET /admin = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	for _, tab := range []string{"", "?tab=accounts", "?tab=audit"} {
		if resp, _ := f.browserGet(t, "/-/admin"+tab, writerCookie); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("non-admin GET /admin%s = %d, want 404", tab, resp.StatusCode)
		}
	}
}

// Old links still land on the tab they named; the admin gate is on the
// destination, so the redirect itself does not reveal whether anything is there.
func TestAdminRedirectsKeepOldLinksWorking(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if resp, _ := f.browserGet(t, "/-/status?tab=storage", ""); resp.StatusCode != http.StatusMovedPermanently ||
		resp.Header.Get("Location") != "/-/admin?tab=storage" {
		t.Fatalf("GET /status?tab=storage = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := f.browserGet(t, "/-/status", ""); resp.StatusCode != http.StatusMovedPermanently ||
		resp.Header.Get("Location") != "/-/admin" {
		t.Fatalf("GET /status = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	if resp, _ := f.browserGet(t, "/-/users", cookie); resp.StatusCode != http.StatusMovedPermanently ||
		resp.Header.Get("Location") != "/-/admin?tab=accounts" {
		t.Fatalf("GET /users = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestAdminAuditLogPagesNewestFirst(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	// Seed after the session: signing in and changing a role are themselves
	// audited, and this test is about which end of the log a page shows.
	seedAudit(t, f.cfg.AuditLog(), 150, "paging")

	resp, first := f.browserGet(t, "/-/admin?tab=audit", cookie)
	code := resp.StatusCode
	if code != http.StatusOK {
		t.Fatalf("audit tab = %d:\n%s", code, first)
	}
	if !strings.Contains(first, "paging-149") || !strings.Contains(first, "paging-50") {
		t.Fatalf("the first page does not start at the newest record:\n%s", first)
	}
	if strings.Contains(first, "paging-49") {
		t.Fatalf("the first page reached past its page size:\n%s", first)
	}
	if strings.Index(first, "paging-149") > strings.Index(first, "paging-50") {
		t.Fatal("the audit tab is not newest first")
	}
	if !strings.Contains(first, "/-/admin?tab=audit&amp;page=2") {
		t.Fatalf("the first page has no link to older records:\n%s", first)
	}
	if strings.Contains(first, ">Newer</a>") {
		t.Fatalf("the first page offers a newer page:\n%s", first)
	}

	resp, second := f.browserGet(t, "/-/admin?tab=audit&page=2", cookie)
	code = resp.StatusCode
	if code != http.StatusOK || !strings.Contains(second, "paging-49") ||
		!strings.Contains(second, "paging-0") {
		t.Fatalf("second page = %d:\n%s", code, second)
	}
	if strings.Contains(second, "paging-50") {
		t.Fatalf("the second page repeated the first:\n%s", second)
	}
	if !strings.Contains(second, "/-/admin?tab=audit\"") || !strings.Contains(second, ">Newer</a>") {
		t.Fatalf("the second page has no link back to newer records:\n%s", second)
	}
	if strings.Contains(second, ">Older</a>") {
		t.Fatalf("the second page offers an older page past the end:\n%s", second)
	}
}

func TestAdminAuditLogEmptyAndBadPage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	seedAudit(t, f.cfg.AuditLog(), 0, "unused")

	resp, body := f.browserGet(t, "/-/admin?tab=audit", cookie)
	code := resp.StatusCode
	if code != http.StatusOK || !strings.Contains(body, "No privileged actions have been recorded yet.") {
		t.Fatalf("empty audit log = %d:\n%s", code, body)
	}

	resp, body = f.browserGet(t, "/-/admin?tab=audit&page=3", cookie)
	code = resp.StatusCode
	if code != http.StatusOK || !strings.Contains(body, "No entries on this page.") {
		t.Fatalf("past-the-end page = %d:\n%s", code, body)
	}
	if strings.Contains(body, ">Older</a>") {
		t.Fatalf("a past-the-end page offers an older page:\n%s", body)
	}
}

func TestAdminAuditLogEscapesDetailAndIsNotCached(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	seedAudit(t, f.cfg.AuditLog(), 1, "<script>alert(1)</script>")

	resp, body := f.browserGet(t, "/-/admin?tab=audit", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("audit tab = %d:\n%s", resp.StatusCode, body)
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("the audit detail was not escaped:\n%s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("the audit detail is missing from the page:\n%s", body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("audit log Cache-Control = %q, want no-store", got)
	}
}

// cardValue reads the value from the overview stat row with the given label.
// The overview lists its counts as label/value rows, so a test has to look past
// the label to say which number belongs to it.
func cardValue(body, label string) string {
	marker := `<dt class="stat-label">` + label + `</dt>`
	idx := strings.Index(body, marker)
	if idx < 0 {
		return ""
	}
	rest := body[idx+len(marker):]
	start := strings.Index(rest, `<span class="stat-value">`)
	if start < 0 {
		return ""
	}
	rest = rest[start+len(`<span class="stat-value">`):]
	end := strings.Index(rest, "</span>")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func TestAdminOverviewSummarizesAccountsAndRecentActivity(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	f.addWriter(t)
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_bot"))
	if _, err := f.srv.Identity.CreateBot("ci", access.Contribute, pub, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.Identity.Retire(f.writerID, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	seedAudit(t, f.cfg.AuditLog(), 8, "overview")

	resp, body := f.browserGet(t, "/-/admin", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin = %d:\n%s", resp.StatusCode, body)
	}
	// The overview lists each metric once: active accounts, repositories, and the
	// account mix as a note rather than four separate rows.
	if got := cardValue(body, "Users"); got != "2" {
		t.Errorf("Users = %q, want the two active accounts:\n%s", got, body)
	}
	if got := cardValue(body, "Repositories"); got != "1" {
		t.Errorf("Repositories = %q, want 1:\n%s", got, body)
	}
	for _, want := range []string{"1 person", "1 bot", "1 admin", "1 retired"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the Users row does not describe the roster with %q:\n%s", want, body)
		}
	}
	// The overview shows the newest few records, not the whole log.
	for _, want := range []string{"overview-7", "overview-2", "Read the full audit log"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the overview does not show %q:\n%s", want, body)
		}
	}
	for _, gone := range []string{"overview-1", "overview-0"} {
		if strings.Contains(body, gone) {
			t.Fatalf("the overview reached past its recent-activity limit: %q:\n%s", gone, body)
		}
	}
}

func TestAdminOverviewShowsConfigurationWarnings(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) {
		c.DevOnly = true
		c.DevLogin = "keenan"
	})
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/-/admin", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin = %d:\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{
		"Configuration attention", "dev_only", "dev_login", "browser sign-in",
		"See every effective setting",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("the overview does not show the configuration warning %q:\n%s", want, body)
		}
	}
}

func TestAdminOverviewOmitsConfigurationAttentionWhenClean(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) {
		c.PublicURL = "https://forge.example.com"
	})
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/-/admin", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /admin = %d:\n%s", resp.StatusCode, body)
	}
	if strings.Contains(body, "Configuration attention") {
		t.Fatalf("a clean configuration still shows a warnings section:\n%s", body)
	}
}

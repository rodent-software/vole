package server_test

import (
	"strings"
	"testing"
)

func TestDenseAccountAndAdminTablesAreMobileCards(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	for _, path := range []string{"/-/account?tab=security", "/-/admin?tab=audit"} {
		resp, body := f.browserGet(t, path, cookie)
		if resp.StatusCode != 200 {
			t.Fatalf("%s = %d", path, resp.StatusCode)
		}
		if !strings.Contains(body, `class="mobile-cards"`) || !strings.Contains(body, `data-label=`) {
			t.Fatalf("%s does not render responsive table rows:\n%s", path, body)
		}
	}
}

package server_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge/access"
)

func TestAdminUsersLifecycle(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/users", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Create an account") || !strings.Contains(body, "keenan") {
		t.Fatalf("users page = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `href="/users" aria-current="page"`) {
		t.Fatalf("users page is missing the active top-nav link:\n%s", body)
	}
	if _, home := f.browserGet(t, "/", cookie); !strings.Contains(home, `href="/users"`) {
		t.Fatal("the top navigation does not link to Users for an instance admin")
	}

	create := url.Values{
		"csrf": {sess.CSRF}, "name": {"newbie"}, "display": {"New Bie"}, "role": {"contribute"},
	}
	resp, body = f.browserPost(t, "/users", cookie, create)
	if resp.StatusCode != 200 || !strings.Contains(body, "Enrollment link") || !strings.Contains(body, "newbie") {
		t.Fatalf("create user = %d:\n%s", resp.StatusCode, body)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("enrollment page cache header = %q", resp.Header.Get("Cache-Control"))
	}
	idx := strings.Index(body, "/invite#")
	if idx < 0 {
		t.Fatalf("enrollment page has no link:\n%s", body)
	}
	rest := body[idx+len("/invite#"):]
	token := rest[:strings.IndexAny(rest, "<\" ")]
	if token == "" {
		t.Fatal("enrollment link carries no token")
	}
	if resp, page := f.browserGet(t, "/invite", ""); resp.StatusCode != 200 || !strings.Contains(page, "Create a passkey") {
		t.Fatalf("enrollment page = %d:\n%s", resp.StatusCode, page)
	}

	acct, err := f.srv.Identity.Find("newbie")
	if err != nil {
		t.Fatal(err)
	}
	if len(acct.Keys) != 0 || !acct.Active() || acct.Admin || acct.Role != access.Contribute {
		t.Fatalf("created account = %+v", acct)
	}

	form := url.Values{
		"csrf": {sess.CSRF}, "name": {"newbie"}, "display": {""},
	}
	if resp, page := f.browserPost(t, "/users", cookie, form); resp.StatusCode != 400 || !strings.Contains(page, "belongs") {
		t.Fatalf("duplicate name = %d:\n%s", resp.StatusCode, page)
	}

	resp, body = f.browserGet(t, "/users/"+acct.Name, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "No SSH keys") || !strings.Contains(body, "No browser sessions") {
		t.Fatalf("account page = %d:\n%s", resp.StatusCode, body)
	}

	resp, _ = f.browserPost(t, "/users/"+acct.Name+"/role", cookie, url.Values{
		"csrf": {sess.CSRF}, "role": {"maintain"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("set role = %d", resp.StatusCode)
	}
	if acct, err = f.srv.Identity.Find(acct.Name); err != nil || acct.Role != access.Maintain {
		t.Fatalf("role after set = %+v, %v", acct, err)
	}
	resp, _ = f.browserPost(t, "/users/"+acct.Name+"/role", cookie, url.Values{
		"csrf": {sess.CSRF}, "role": {"admin"},
	})
	if resp.StatusCode != 303 || !f.srv.Identity.IsAdmin(acct.Name) {
		t.Fatalf("grant admin = %d, admin=%t", resp.StatusCode, f.srv.Identity.IsAdmin(acct.Name))
	}
	resp, _ = f.browserPost(t, "/users/"+acct.Name+"/role", cookie, url.Values{
		"csrf": {sess.CSRF}, "role": {"none"},
	})
	if resp.StatusCode != 303 || f.srv.Identity.IsAdmin(acct.Name) {
		t.Fatalf("revoke admin = %d, admin=%t", resp.StatusCode, f.srv.Identity.IsAdmin(acct.Name))
	}

	resp, body = f.browserPost(t, "/users/"+acct.Name+"/invite", cookie, url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 200 || !strings.Contains(body, "Enrollment link") {
		t.Fatalf("refresh invite = %d:\n%s", resp.StatusCode, body)
	}

	// Keys and sessions belong to a second account so the operations have
	// something to remove.
	f.addWriter(t)
	writer, err := f.srv.Identity.Find(f.writerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(writer.Keys) != 1 {
		t.Fatalf("writer keys = %d", len(writer.Keys))
	}
	if _, err := f.srv.Sessions.Create(writer.Name, nil, "test-browser"); err != nil {
		t.Fatal(err)
	}
	resp, body = f.browserGet(t, "/users/"+writer.Name, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "ssh-ed25519") || !strings.Contains(body, "test-browser") {
		t.Fatalf("account detail with key and session = %d:\n%s", resp.StatusCode, body)
	}
	resp, _ = f.browserPost(t, "/users/"+writer.Name+"/sessions/revoke", cookie, url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 303 {
		t.Fatalf("revoke sessions = %d", resp.StatusCode)
	}
	if list, err := f.srv.Sessions.List(writer.Name); err != nil || len(list) != 0 {
		t.Fatalf("sessions after revoke = %d, %v", len(list), err)
	}
	resp, _ = f.browserPost(t, "/users/"+writer.Name+"/keys/remove", cookie, url.Values{
		"csrf": {sess.CSRF}, "fingerprint": {writer.Keys[0].Fingerprint},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("remove key = %d", resp.StatusCode)
	}
	writer, err = f.srv.Identity.Find(writer.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(writer.Keys) != 0 {
		t.Fatalf("writer still has %d key(s)", len(writer.Keys))
	}

	resp, body = f.browserPost(t, "/users/"+writer.Name+"/retire", cookie, url.Values{
		"csrf": {sess.CSRF}, "confirm": {"wrong"},
	})
	if resp.StatusCode != 400 || !strings.Contains(body, "Type the account name") {
		t.Fatalf("retire without confirmation = %d:\n%s", resp.StatusCode, body)
	}
	resp, _ = f.browserPost(t, "/users/"+writer.Name+"/retire", cookie, url.Values{
		"csrf": {sess.CSRF}, "confirm": {"wilbur"},
	})
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/users" {
		t.Fatalf("retire = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	writer, err = f.srv.Identity.Find(writer.Name)
	if err != nil {
		t.Fatal(err)
	}
	if writer.Active() {
		t.Fatal("retired account is still active")
	}

	// CSRF is checked before any mutation.
	if resp, _ := f.browserPost(t, "/users/"+acct.Name+"/role", cookie, url.Values{"role": {"admin"}}); resp.StatusCode != 403 {
		t.Fatalf("missing CSRF = %d, want 403", resp.StatusCode)
	}
}

func TestAdminUsersRequiresInstanceAdmin(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if resp, _ := f.browserGet(t, "/users", ""); resp.StatusCode != 303 {
		t.Fatalf("anonymous users page = %d, want login redirect", resp.StatusCode)
	}
	f.addWriter(t)
	_, writerCookie := f.browserSession(t, f.writerID)
	if resp, _ := f.browserGet(t, "/users", writerCookie); resp.StatusCode != 404 {
		t.Fatalf("non-admin users page = %d, want 404", resp.StatusCode)
	}
}

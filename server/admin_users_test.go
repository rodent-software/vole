package server_test

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/forge/access"
)

func TestAdminUsersLifecycle(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	// The admin tab creates accounts; it does not list the roster, which is now
	// the paginated users directory.
	resp, body := f.browserGet(t, "/-/admin?tab=accounts", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Invite a person") ||
		strings.Contains(body, `<a href="/-/users/keenan">Manage</a>`) {
		t.Fatalf("accounts tab = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `href="/-/admin?tab=accounts" aria-current="page"`) {
		t.Fatalf("accounts tab is missing the active top-nav link:\n%s", body)
	}
	resp, body = f.browserGet(t, "/-/u", cookie)
	if resp.StatusCode != 200 ||
		!strings.Contains(body, `<a class="people-name" href="/-/u/keenan">keenan</a>`) ||
		!strings.Contains(body, `<a href="/-/users/keenan">Manage</a>`) {
		t.Fatalf("users directory = %d:\n%s", resp.StatusCode, body)
	}
	if _, home := f.browserGet(t, "/", cookie); !strings.Contains(home, `href="/-/admin"`) {
		t.Fatal("the top navigation does not link to Users for an instance admin")
	}

	create := url.Values{
		"csrf": {sess.CSRF}, "name": {"newbie"}, "display": {"New Bie"}, "role": {"contribute"},
	}
	resp, body = f.browserPost(t, "/-/users", cookie, create)
	if resp.StatusCode != 200 || !strings.Contains(body, "Enrollment link") || !strings.Contains(body, "newbie") {
		t.Fatalf("create user = %d:\n%s", resp.StatusCode, body)
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("enrollment page cache header = %q", resp.Header.Get("Cache-Control"))
	}
	idx := strings.Index(body, "/-/invite#")
	if idx < 0 {
		t.Fatalf("enrollment page has no link:\n%s", body)
	}
	rest := body[idx+len("/-/invite#"):]
	token := rest[:strings.IndexAny(rest, "<\" ")]
	if token == "" {
		t.Fatal("enrollment link carries no token")
	}
	if resp, page := f.browserGet(t, "/-/invite", ""); resp.StatusCode != 200 || !strings.Contains(page, "Create a passkey") {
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
	if resp, page := f.browserPost(t, "/-/users", cookie, form); resp.StatusCode != 400 || !strings.Contains(page, "belongs") {
		t.Fatalf("duplicate name = %d:\n%s", resp.StatusCode, page)
	}

	resp, body = f.browserGet(t, "/-/users/"+acct.Name, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "No SSH keys") || !strings.Contains(body, "No browser sessions") {
		t.Fatalf("account page = %d:\n%s", resp.StatusCode, body)
	}

	resp, _ = f.browserPost(t, "/-/users/"+acct.Name+"/role", cookie, url.Values{
		"csrf": {sess.CSRF}, "role": {"maintain"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("set role = %d", resp.StatusCode)
	}
	if acct, err = f.srv.Identity.Find(acct.Name); err != nil || acct.Role != access.Maintain {
		t.Fatalf("role after set = %+v, %v", acct, err)
	}
	resp, _ = f.browserPost(t, "/-/users/"+acct.Name+"/role", cookie, url.Values{
		"csrf": {sess.CSRF}, "role": {"admin"},
	})
	if resp.StatusCode != 303 || !f.srv.Identity.IsAdmin(acct.Name) {
		t.Fatalf("grant admin = %d, admin=%t", resp.StatusCode, f.srv.Identity.IsAdmin(acct.Name))
	}
	resp, _ = f.browserPost(t, "/-/users/"+acct.Name+"/role", cookie, url.Values{
		"csrf": {sess.CSRF}, "role": {"none"},
	})
	if resp.StatusCode != 303 || f.srv.Identity.IsAdmin(acct.Name) {
		t.Fatalf("revoke admin = %d, admin=%t", resp.StatusCode, f.srv.Identity.IsAdmin(acct.Name))
	}

	resp, body = f.browserPost(t, "/-/users/"+acct.Name+"/invite", cookie, url.Values{"csrf": {sess.CSRF}})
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
	resp, body = f.browserGet(t, "/-/users/"+writer.Name, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "ssh-ed25519") || !strings.Contains(body, "test-browser") {
		t.Fatalf("account detail with key and session = %d:\n%s", resp.StatusCode, body)
	}
	resp, _ = f.browserPost(t, "/-/users/"+writer.Name+"/sessions/revoke", cookie, url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != 303 {
		t.Fatalf("revoke sessions = %d", resp.StatusCode)
	}
	if list, err := f.srv.Sessions.List(writer.Name); err != nil || len(list) != 0 {
		t.Fatalf("sessions after revoke = %d, %v", len(list), err)
	}
	resp, _ = f.browserPost(t, "/-/users/"+writer.Name+"/keys/remove", cookie, url.Values{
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

	resp, body = f.browserPost(t, "/-/users/"+writer.Name+"/retire", cookie, url.Values{
		"csrf": {sess.CSRF}, "confirm": {"wrong"},
	})
	if resp.StatusCode != 400 || !strings.Contains(body, "Type the account name") {
		t.Fatalf("retire without confirmation = %d:\n%s", resp.StatusCode, body)
	}
	resp, _ = f.browserPost(t, "/-/users/"+writer.Name+"/retire", cookie, url.Values{
		"csrf": {sess.CSRF}, "confirm": {"wilbur"},
	})
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/-/admin?tab=accounts" {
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
	if resp, _ := f.browserPost(t, "/-/users/"+acct.Name+"/role", cookie, url.Values{"role": {"admin"}}); resp.StatusCode != 403 {
		t.Fatalf("missing CSRF = %d, want 403", resp.StatusCode)
	}
}

// An admin can attach an SSH key to an existing account from its management
// page. The form uses the same identity validation and audit path as the CLI,
// including refusing a key that is already on the account or another account.
func TestAdminAddsSSHKey(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	f.addWriter(t)
	writer, err := f.srv.Identity.Find(f.writerID)
	if err != nil {
		t.Fatal(err)
	}

	resp, body := f.browserGet(t, "/-/users/"+writer.Name, cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `action="/-/users/`+writer.Name+`/keys"`) {
		t.Fatalf("account page has no add-key form (%d):\n%s", resp.StatusCode, body)
	}

	addedPub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_admin_add"))
	resp, body = f.browserPost(t, "/-/users/"+writer.Name+"/keys", cookie, url.Values{
		"csrf": {sess.CSRF}, "key": {addedPub},
	})
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/-/users/"+writer.Name {
		t.Fatalf("add key = %d %q:\n%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	writer, err = f.srv.Identity.Find(writer.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(writer.Keys) != 2 {
		t.Fatalf("writer keys after add = %d, want 2", len(writer.Keys))
	}

	// A key already on the account is refused and changes nothing.
	resp, body = f.browserPost(t, "/-/users/"+writer.Name+"/keys", cookie, url.Values{
		"csrf": {sess.CSRF}, "key": {addedPub},
	})
	if resp.StatusCode != 400 || !strings.Contains(body, "already has that key") {
		t.Fatalf("duplicate key = %d:\n%s", resp.StatusCode, body)
	}
	// Another account's key is refused rather than reassigned.
	resp, body = f.browserPost(t, "/-/users/"+writer.Name+"/keys", cookie, url.Values{
		"csrf": {sess.CSRF}, "key": {f.keyPub},
	})
	if resp.StatusCode != 400 || !strings.Contains(body, "already registered to keenan") {
		t.Fatalf("foreign key = %d:\n%s", resp.StatusCode, body)
	}
	// A value that is not an SSH public key is refused.
	resp, body = f.browserPost(t, "/-/users/"+writer.Name+"/keys", cookie, url.Values{
		"csrf": {sess.CSRF}, "key": {"not a key"},
	})
	if resp.StatusCode != 400 || !strings.Contains(body, "not an SSH public key") {
		t.Fatalf("invalid key = %d:\n%s", resp.StatusCode, body)
	}
	resp, body = f.browserPost(t, "/-/users/"+writer.Name+"/keys", cookie, url.Values{
		"csrf": {sess.CSRF}, "key": {""},
	})
	if resp.StatusCode != 400 || !strings.Contains(body, "Paste an SSH public key") {
		t.Fatalf("missing key = %d:\n%s", resp.StatusCode, body)
	}
	writer, err = f.srv.Identity.Find(writer.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(writer.Keys) != 2 {
		t.Fatalf("refused adds changed keys to %d", len(writer.Keys))
	}
}

// A bot has no browser sign-in, so its first credential is an SSH key. The
// Accounts page collects one and creates the same account the CLI would, with the
// same kind, role, and audit line.
func TestAdminCreatesBotAccount(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/-/admin?tab=accounts", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "Create a bot account") || !strings.Contains(body, `action="/-/users/bots"`) {
		t.Fatalf("users page has no bot form (%d):\n%s", resp.StatusCode, body)
	}

	botKey, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_bot"))
	form := url.Values{
		"csrf": {sess.CSRF}, "name": {"ci-runner"}, "role": {"contribute"}, "key": {botKey},
	}
	resp, body = f.browserPost(t, "/-/users/bots", cookie, form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/-/users/ci-runner" {
		t.Fatalf("create bot = %d %q:\n%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	acct, err := f.srv.Identity.Find("ci-runner")
	if err != nil {
		t.Fatal(err)
	}
	if !acct.Bot() || acct.Role != access.Contribute || len(acct.Keys) != 1 || acct.Keys[0].Line != botKey {
		t.Fatalf("created bot = %+v", acct)
	}
	if _, list := f.browserGet(t, "/-/u", cookie); !strings.Contains(list, `<a class="people-name" href="/-/u/ci-runner">ci-runner</a> <span class="state">bot</span>`) ||
		!strings.Contains(list, `<a href="/-/users/ci-runner">Manage</a>`) {
		t.Fatalf("the users directory does not mark the bot or offer Manage:\n%s", list)
	}

	// The page that manages the bot says what it is and offers only actions a bot
	// can use: no enrollment link, and no instance-admin role.
	resp, body = f.browserGet(t, "/-/users/ci-runner", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "ssh-ed25519") {
		t.Fatalf("bot page = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `<span class="state">bot</span>`) {
		t.Fatalf("bot page does not mark the account as a bot:\n%s", body)
	}
	if strings.Contains(body, "New enrollment link") {
		t.Fatalf("bot page offers an enrollment link:\n%s", body)
	}
	if strings.Contains(body, `value="admin"`) {
		t.Fatalf("bot role picker offers instance admin:\n%s", body)
	}

	// A bot without a key has no way in, so the form refuses instead of creating
	// an account nobody can act as.
	form.Set("name", "keyless-bot")
	form.Del("key")
	resp, body = f.browserPost(t, "/-/users/bots", cookie, form)
	if resp.StatusCode != 400 || !strings.Contains(body, "Paste a public key for the bot") {
		t.Fatalf("keyless bot = %d:\n%s", resp.StatusCode, body)
	}
	if _, err := f.srv.Identity.Find("keyless-bot"); err == nil {
		t.Fatal("the keyless bot was created anyway")
	}

	// The hidden admin option is not what refuses this; the identity rule is.
	adminKey, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_admin_bot"))
	form.Set("name", "admin-bot")
	form.Set("role", "admin")
	form.Set("key", adminKey)
	resp, body = f.browserPost(t, "/-/users/bots", cookie, form)
	if resp.StatusCode != 400 || !strings.Contains(body, "cannot hold that role") {
		t.Fatalf("admin bot = %d:\n%s", resp.StatusCode, body)
	}
	if _, err := f.srv.Identity.Find("admin-bot"); err == nil {
		t.Fatal("the admin bot was created anyway")
	}

	// Instance-admin endpoints hide themselves from everybody else.
	f.addWriter(t)
	writerSess, writerCookie := f.browserSession(t, f.writerID)
	form.Set("name", "writer-bot")
	form.Set("role", "none")
	resp, _ = f.browserPost(t, "/-/users/bots", writerCookie, url.Values{
		"csrf": {writerSess.CSRF}, "name": {"writer-bot"}, "role": {"none"}, "key": {adminKey},
	})
	if resp.StatusCode != 404 {
		t.Fatalf("non-admin create bot = %d, want 404", resp.StatusCode)
	}
}

func TestAdminUsersRequiresInstanceAdmin(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	if resp, _ := f.browserGet(t, "/-/users", ""); resp.StatusCode != 303 {
		t.Fatalf("anonymous users page = %d, want login redirect", resp.StatusCode)
	}
	f.addWriter(t)
	writerSess, writerCookie := f.browserSession(t, f.writerID)
	if resp, _ := f.browserGet(t, "/-/users", writerCookie); resp.StatusCode != 404 {
		t.Fatalf("non-admin users page = %d, want 404", resp.StatusCode)
	}
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_non_admin"))
	resp, _ := f.browserPost(t, "/-/users/keenan/keys", writerCookie, url.Values{
		"csrf": {writerSess.CSRF}, "key": {pub},
	})
	if resp.StatusCode != 404 {
		t.Fatalf("non-admin add key = %d, want 404", resp.StatusCode)
	}
	owner, err := f.srv.Identity.Find("keenan")
	if err != nil {
		t.Fatal(err)
	}
	if len(owner.Keys) != 1 {
		t.Fatalf("non-admin add changed keenan's keys to %d", len(owner.Keys))
	}
}

// Managing an account is an admin action, so the directory only grows the Manage
// column for an instance admin. Everyone else sees the same public roster.
func TestUsersDirectoryHidesManageFromNonAdmins(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	_, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/-/u", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /u = %d:\n%s", resp.StatusCode, body)
	}
	for _, gone := range []string{"<th>Manage</th>", `href="/-/users/keenan">Manage</a>`} {
		if strings.Contains(body, gone) {
			t.Fatalf("a non-admin sees %q in the users directory:\n%s", gone, body)
		}
	}

	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, body := f.browserGet(t, "/-/u", cookie); !strings.Contains(body, "<th>Manage</th>") ||
		!strings.Contains(body, `href="/-/users/keenan">Manage</a>`) {
		t.Fatalf("an instance admin has no Manage action in the users directory:\n%s", body)
	}
}

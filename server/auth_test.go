package server_test

import (
	"crypto/rand"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/session"
	"rodent.software/vole/metadata"
)

var noRedirectAuth = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

func browserFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWith(t, func(c *config.Config) {
		c.PublicURL = "https://forge.test"
	})
}

func (f *fixture) browserSession(t *testing.T, accountID string) (*session.Session, string) {
	t.Helper()
	sess, err := f.srv.Sessions.Create(accountID, nil, "test-browser")
	if err != nil {
		t.Fatal(err)
	}
	return sess, "__Host-vole_session=" + sess.Token
}

func (f *fixture) browserGet(t *testing.T, path, cookie string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("GET", f.http.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := noRedirectAuth.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func (f *fixture) browserPost(t *testing.T, path, cookie string, form url.Values) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("POST", f.http.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := noRedirectAuth.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func (f *fixture) browserJSON(t *testing.T, path, cookie, csrf string, body any) (*http.Response, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", f.http.URL+path, strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if csrf != "" {
		req.Header.Set("X-Vole-CSRF", csrf)
	}
	resp, err := noRedirectAuth.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func TestBrowserLoginAndInvitePages(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)

	resp, body := f.browserGet(t, "/-/login?next=/demo", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Use a passkey") {
		t.Fatalf("login page: status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `data-next="/demo"`) {
		t.Fatalf("login page lost the next path: %s", body)
	}

	_, inv, err := f.srv.Identity.CreateWithInvite("newbie", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	// The token is in the fragment, so the server sees only /invite: the page is
	// identical for a valid link and a stale one, and nothing about the token
	// reaches a log. InviteBegin is what answers whether it is still good.
	resp, body = f.browserGet(t, "/-/invite", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Create a passkey") {
		t.Fatalf("invite page: status=%d body=%s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("invite page cache header = %q", got)
	}
	if got := resp.Header.Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("invite page referrer policy = %q", got)
	}
	// A link in the old shape still works: it is redirected into the fragment.
	resp, _ = f.browserGet(t, "/-/invite/"+inv.Token, "")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/invite#"+inv.Token {
		t.Fatalf("legacy invite link = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

func TestLoginIsDisabledWithoutHTTPS(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	resp, body := f.browserGet(t, "/-/login", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "public_url") {
		t.Fatalf("disabled login page: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = f.browserGet(t, "/-/invite", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "public_url") {
		t.Fatalf("disabled invite page: status=%d body=%s", resp.StatusCode, body)
	}
}

func TestSessionVisibilityAndLogoutCSRF(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	// Anonymous still gets a private repository's 404.
	resp, _ := f.browserGet(t, "/"+f.repo, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("anonymous private repo status = %d, want 404", resp.StatusCode)
	}
	resp, body := f.browserGet(t, "/"+f.repo, cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "keenan") || !strings.Contains(body, "account") {
		t.Fatalf("logged-in repo page: status=%d body=%s", resp.StatusCode, body)
	}

	// Logout is a state-changing POST and needs the session's CSRF token.
	resp, _ = f.browserPost(t, "/-/logout", cookie, url.Values{})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("logout without CSRF status = %d, want 403", resp.StatusCode)
	}
	resp, _ = f.browserPost(t, "/-/logout", cookie, url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout status = %d, want 303", resp.StatusCode)
	}
	if _, err := f.srv.Sessions.Lookup(sess.Token); err == nil {
		t.Fatal("logout did not revoke the session")
	}
}

func TestWebIssueAndCommentWritesUseSessionIdentity(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Browser filed issue"}, "body": {"Written from the web."},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: status=%d body=%s", resp.StatusCode, body)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "/"+f.repo+"/issues/") {
		t.Fatalf("create issue redirect = %q", loc)
	}
	id := strings.TrimPrefix(loc, "/"+f.repo+"/issues/")

	resp, body = f.browserGet(t, loc, cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Browser filed issue") || !strings.Contains(body, "Written from the web.") {
		t.Fatalf("issue page: status=%d body=%s", resp.StatusCode, body)
	}

	resp, body = f.browserPost(t, loc+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"A browser comment."},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("comment: status=%d body=%s", resp.StatusCode, body)
	}
	_, body = f.browserGet(t, loc, cookie)
	if !strings.Contains(body, "A browser comment.") {
		t.Fatalf("comment missing from issue page: %s", body)
	}

	iss, err := index.LoadIssue(mustRepo(t, f), id)
	if err != nil {
		t.Fatal(err)
	}
	if iss.Author != "keenan" || len(iss.Comments) != 1 || iss.Comments[0].Author != "keenan" {
		t.Fatalf("authors came from the wrong place: %+v", iss)
	}

	// A write without the token is refused before anything is committed.
	resp, _ = f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"title": {"forged"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("issue without CSRF status = %d, want 403", resp.StatusCode)
	}
}

func TestWebApprovalNamesTheSessionAccount(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)
	m := mustRepo(t, f)
	head := strings.Repeat("a", 40)
	req, err := metadata.NewRequest("A change", "please review", "wilbur", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(m.Git(), req, "wilbur"); err != nil {
		t.Fatal(err)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/"+f.repo+"/changes/"+req.ID+"/review", cookie,
		url.Values{"csrf": {sess.CSRF}, "state": {"approved"}, "summary": {"Approved"}, "base": {"main"}, "head": {head}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("approve: status=%d body=%s", resp.StatusCode, body)
	}
	list, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || len(list[0].Approvals) != 1 || list[0].Approvals[0].Principal != f.ownerID {
		t.Fatalf("approval was not written for the session account: %+v", list)
	}
}

// A submitted review approves the request; the page then offers a withdrawal
// control. Withdrawing submits a dismissed review and removes only that account's
// approval.
func TestWebUnapprovalTogglesTheActionButton(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)
	m := mustRepo(t, f)
	head := strings.Repeat("a", 40)
	req, err := metadata.NewRequest("A change", "please review", "wilbur", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(m.Git(), req, "wilbur"); err != nil {
		t.Fatal(err)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/"+f.repo+"/changes/"+req.ID, cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `option value="approved"`) ||
		strings.Contains(body, "Withdraw approval</button>") {
		t.Fatalf("before approval the page should offer the approved review decision: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+req.ID+"/review", cookie,
		url.Values{"csrf": {sess.CSRF}, "state": {"approved"}, "summary": {"Approved"}, "base": {"main"}, "head": {head}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("approve: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = f.browserGet(t, "/"+f.repo+"/changes/"+req.ID, cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Withdraw approval</button>") {
		t.Fatalf("after approval the page should offer Withdraw approval: status=%d body=%s", resp.StatusCode, body)
	}
	// A withdrawal without the target, or for a stale target, is refused rather
	// than removing an approval of a target the page did not show.
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+req.ID+"/review", cookie,
		url.Values{"csrf": {sess.CSRF}, "state": {"dismissed"}, "base": {"main"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("withdraw without head: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+req.ID+"/review", cookie,
		url.Values{"csrf": {sess.CSRF}, "state": {"dismissed"}, "base": {"main"}, "head": {"stale"}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("stale withdraw: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+req.ID+"/review", cookie,
		url.Values{"csrf": {sess.CSRF}, "state": {"dismissed"}, "base": {"main"}, "head": {head}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("withdraw: status=%d body=%s", resp.StatusCode, body)
	}
	list, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || len(list[0].Approvals) != 0 {
		t.Fatalf("approval was not withdrawn: %+v", list)
	}
	resp, body = f.browserGet(t, "/"+f.repo+"/changes/"+req.ID, cookie)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "Withdraw approval</button>") {
		t.Fatalf("after withdrawal the page should not offer Withdraw approval: status=%d body=%s", resp.StatusCode, body)
	}
}

// A followed branch, or the request's base, can move between rendering the approval
// form and submitting it. The form names the target it showed, so the server refuses
// a form for a base or head that is no longer current instead of approving the new
// target unseen.
func TestWebApprovalRefusesAStaleTarget(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)
	m := mustRepo(t, f)
	head := strings.Repeat("a", 40)
	stale := strings.Repeat("b", 40)
	req, err := metadata.NewRequest("A change", "please review", "wilbur", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateRequest(m.Git(), req, "wilbur"); err != nil {
		t.Fatal(err)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/"+f.repo+"/changes/"+req.ID+"/review", cookie,
		url.Values{"csrf": {sess.CSRF}, "state": {"approved"}, "summary": {"Approved"}, "base": {"main"}, "head": {stale}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("stale approval: status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "moved from") {
		t.Fatalf("the refusal does not explain the moved head:\n%s", body)
	}

	// Retargeting the request has the same effect: the base the form names is no
	// longer the base the request would land on.
	if _, err := metadata.SetRequestBase(m.Git(), req.ID, "other", f.ownerID); err != nil {
		t.Fatal(err)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+req.ID+"/review", cookie,
		url.Values{"csrf": {sess.CSRF}, "state": {"approved"}, "summary": {"Approved"}, "base": {"main"}, "head": {head}})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("stale base approval: status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "moved base from main to other") {
		t.Fatalf("the refusal does not explain the moved base:\n%s", body)
	}
	list, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || len(list[0].Approvals) != 0 {
		t.Fatalf("a stale form wrote an approval: %+v", list)
	}
}

func TestWebAuthnBeginEndpoints(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)

	// A credential is enough for BeginLogin; no assertion is completed here.
	id := make([]byte, 16)
	pub := make([]byte, 32)
	for _, b := range [][]byte{id, pub} {
		if _, err := rand.Read(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.srv.Identity.AddCredential(f.ownerID, identity.Credential{ID: id, PublicKey: pub, Label: "test"}, "test"); err != nil {
		t.Fatal(err)
	}
	resp, out := f.browserJSON(t, "/-/auth/login/begin", "", "", map[string]string{"username": "keenan"})
	if resp.StatusCode != http.StatusOK || out["publicKey"] == nil {
		t.Fatalf("login begin: status=%d body=%v", resp.StatusCode, out)
	}

	_, inv, err := f.srv.Identity.CreateWithInvite("newbie", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	resp, out = f.browserJSON(t, "/-/auth/invite/begin", "", "", map[string]string{"token": inv.Token})
	if resp.StatusCode != http.StatusOK || out["publicKey"] == nil {
		t.Fatalf("invite begin: status=%d body=%v", resp.StatusCode, out)
	}
	resp, out = f.browserJSON(t, "/-/auth/invite/begin", "", "", map[string]string{
		"token": inv.Token, "label": "work laptop",
	})
	if resp.StatusCode != http.StatusOK || out["publicKey"] == nil {
		t.Fatalf("invite begin with label: status=%d body=%v", resp.StatusCode, out)
	}
	resp, _ = f.browserJSON(t, "/-/auth/invite/begin", "", "", map[string]string{
		"token": inv.Token, "label": strings.Repeat("x", identity.MaxCredentialLabel+1),
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invite begin with oversized label: status=%d, want 400", resp.StatusCode)
	}

	// Account registration is state-changing and must demand the CSRF token.
	sess, cookie := f.browserSession(t, f.ownerID)
	resp, _ = f.browserJSON(t, "/-/account/passkeys/begin", cookie, "", map[string]string{"label": "phone"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("passkey begin without CSRF status = %d, want 403", resp.StatusCode)
	}
	resp, out = f.browserJSON(t, "/-/account/passkeys/begin", cookie, sess.CSRF, map[string]string{"label": "phone"})
	if resp.StatusCode != http.StatusOK || out["publicKey"] == nil {
		t.Fatalf("passkey begin: status=%d body=%v", resp.StatusCode, out)
	}
}

func TestDeviceEnrollmentLinkBeginsAfterPasskeyStepUp(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	cred := identity.Credential{ID: []byte("passkey-laptop"), PublicKey: []byte("key-laptop"), Label: "laptop"}
	if err := f.srv.Identity.AddCredential(f.ownerID, cred, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/-/account?tab=security", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Add another device") ||
		!strings.Contains(body, `data-auth="device-link"`) ||
		!strings.Contains(body, `data-device-link-result`) ||
		!strings.Contains(body, `data-device-link-qr`) ||
		!strings.Contains(body, "Scan with your phone") ||
		!strings.Contains(body, "Create device link") {
		t.Fatalf("account page has no device enrollment form: status=%d body=%s", resp.StatusCode, body)
	}

	resp, _ = f.browserJSON(t, "/-/account/passkeys/device/begin", "", "", map[string]any{})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous device link begin: status=%d, want 401", resp.StatusCode)
	}
	resp, _ = f.browserJSON(t, "/-/account/passkeys/device/begin", cookie, "", map[string]any{})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("device link begin without CSRF: status=%d, want 403", resp.StatusCode)
	}
	resp, out := f.browserJSON(t, "/-/account/passkeys/device/begin", cookie, sess.CSRF, map[string]any{})
	if resp.StatusCode != http.StatusOK || out["publicKey"] == nil {
		t.Fatalf("device link begin: status=%d body=%v", resp.StatusCode, out)
	}
	pk, ok := out["publicKey"].(map[string]any)
	if !ok {
		t.Fatalf("device link begin has no assertion options: %v", out)
	}
	if pk["userVerification"] != "required" {
		t.Fatalf("device link userVerification = %v, want required", pk["userVerification"])
	}
	if allow, ok := pk["allowCredentials"].([]any); !ok || len(allow) != 1 {
		t.Fatalf("device link allowCredentials = %v, want the account's passkey", pk["allowCredentials"])
	}

	resp, _ = f.browserJSON(t, "/-/account/passkeys/device/finish", cookie, sess.CSRF, map[string]any{})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("device link finish without a ceremony: status=%d, want 400", resp.StatusCode)
	}
}

func TestContributorNamespaceAndRequestUseTheAccountName(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)

	pub, priv := keypair(t, filepath.Join(f.cfg.DataDir, "id_contrib"))
	contrib, err := f.srv.Identity.Create("contrib", pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry(contrib.Name, "contribute"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	base := workRepo(t, map[string]string{"readme.md": "base\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("owner push: %v\n%s", err, errs)
	}
	work := workRepo(t, map[string]string{"readme.md": "contribution\n"})
	// The namespace is the account name, chosen at creation and fixed forever.
	headRef := "contrib/" + contrib.Name + "/fix"
	if _, errs, err := f.gitWithKey(priv, work, "push", f.sshURL(f.repo), "main:refs/heads/"+headRef); err != nil {
		t.Fatalf("contributor push: %v\n%s", err, errs)
	}

	// A different namespace is refused by the pre-receive gate.
	other := workRepo(t, map[string]string{"x": "x\n"})
	if _, _, err := f.gitWithKey(priv, other, "push", f.sshURL(f.repo), "main:refs/heads/contrib/someone-else/x"); err == nil {
		t.Fatal("contributor pushed another account's namespace")
	}

	sess, cookie := f.browserSession(t, contrib.Name)
	// Contributors can discuss without access to shared branches.
	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Contributor issue"}, "body": {"from outside"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("contributor issue: status=%d body=%s", resp.StatusCode, body)
	}

	resp, body = f.browserGet(t, "/"+f.repo+"/changes/new", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, headRef) || !strings.Contains(body, "Open change") {
		t.Fatalf("request form: status=%d body=%s", resp.StatusCode, body)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Contributor patch"}, "body": {"please review"},
		"base": {"main"}, "head": {headRef},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("contributor request: status=%d body=%s", resp.StatusCode, body)
	}
	list, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Author != "contrib" || list[0].Base != "main" {
		t.Fatalf("request = %+v", list)
	}
	want, _ := m.Git().RevParse("refs/heads/" + headRef)
	if list[0].Head != want {
		t.Fatalf("request head = %s, want %s", list[0].Head, want)
	}

	// The handler refuses a head outside the contributor namespace even if the
	// form is edited by hand.
	resp, _ = f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Wrong branch"}, "base": {"main"}, "head": {"main"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("contributor opened a request from main: status=%d", resp.StatusCode)
	}
}

// TestContributorRepointsRequestTarget: a request opened from a branch follows it,
// so a fixup push moves the head without the contributor writing metadata. The
// browser's single target control changes the base and head together, under the
// same namespace rule the create form uses, and only while the request is open.
func TestContributorRepointsRequestTarget(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)

	pub, priv := keypair(t, filepath.Join(f.cfg.DataDir, "id_contrib_head"))
	contrib, err := f.srv.Identity.Create("contrib", pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry(contrib.Name, "contribute"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	base := workRepo(t, map[string]string{"readme.md": "base\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("owner push: %v\n%s", err, errs)
	}
	work := workRepo(t, map[string]string{"readme.md": "contribution\n"})
	headRef := "contrib/" + contrib.Name + "/fix"
	if _, errs, err := f.gitWithKey(priv, work, "push", f.sshURL(f.repo), "main:refs/heads/"+headRef); err != nil {
		t.Fatalf("contributor push: %v\n%s", err, errs)
	}

	sess, cookie := f.browserSession(t, contrib.Name)
	resp, body := f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Contributor patch"}, "base": {"main"}, "head": {headRef},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("open: status=%d body=%s", resp.StatusCode, body)
	}
	list, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil || len(list) != 1 {
		t.Fatalf("requests = %v, %v", list, err)
	}
	id := list[0].ID
	first := list[0].Head

	// A fixup lands on the contributor's branch; the request follows it, without a
	// metadata write from the contributor (who could not push one anyway).
	if err := os.WriteFile(filepath.Join(work, "readme.md"), []byte("contribution v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "commit", "-qam", "fixup"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.gitWithKey(priv, work, "push", f.sshURL(f.repo), "HEAD:refs/heads/"+headRef); err != nil {
		t.Fatalf("contributor push 2: %v\n%s", err, errs)
	}
	second, err := m.Git().RevParse("refs/heads/" + headRef)
	if err != nil || second == first {
		t.Fatalf("second tip = %q, %v (first %s)", second, err, first)
	}
	followed, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		t.Fatal(err)
	}
	if followed.Head != second {
		t.Fatalf("request head = %s, want the pushed tip %s", followed.Head, second)
	}

	// The control is offered, with the contributor's own branch as a choice.
	resp, body = f.browserGet(t, "/"+f.repo+"/changes/"+id, cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("request page: status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `action="/`+f.repo+`/changes/`+id+`/target"`) || !strings.Contains(body, headRef) {
		t.Fatalf("the request page does not offer the target control:\n%s", body)
	}
	// The Review header carries the head commit under review.
	if !strings.Contains(body, `title="commit under review"`) {
		t.Fatalf("the Review header does not show the head commit:\n%s", body)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/target", cookie, url.Values{
		"csrf": {sess.CSRF}, "base": {"main"}, "head": {headRef},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("repoint target: status=%d body=%s", resp.StatusCode, body)
	}
	got, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Head != second || got.HeadRef != headRef {
		t.Fatalf("head = %s on %q, want the branch tip %s on %s", got.Head, got.HeadRef, second, headRef)
	}

	// The namespace rule is the one the create form applies: a contributor cannot
	// point their request at a branch they could not have pushed.
	resp, _ = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/target", cookie, url.Values{
		"csrf": {sess.CSRF}, "base": {"main"}, "head": {"main"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("contributor moved the head to main: status=%d", resp.StatusCode)
	}
	if after, _ := metadata.GetRequest(m.Git(), id); after.Head != second {
		t.Fatalf("head moved to %s despite the refusal", after.Head)
	}

	// A maintainer may move any open request, including a contributor's.
	ownerSess, ownerCookie := f.browserSession(t, f.ownerID)
	mainTip, _ := m.Git().RevParse("refs/heads/main")
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/target", ownerCookie, url.Values{
		"csrf": {ownerSess.CSRF}, "base": {"main"}, "head": {"main"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("maintainer repoint: status=%d body=%s", resp.StatusCode, body)
	}
	if got, _ := metadata.GetRequest(m.Git(), id); got.Head != mainTip || got.HeadRef != "main" {
		t.Fatalf("head = %s on %q, want the maintainer's choice %s on main", got.Head, got.HeadRef, mainTip)
	}

	// A stacked request can be retargeted at the branch it should land on now. The
	// same control carries the base change, and the change moves the diff and starts
	// approvals over.
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/parent"); err != nil {
		t.Fatalf("parent push: %v\n%s", err, errs)
	}
	resp, body = f.browserGet(t, "/"+f.repo+"/changes/"+id, cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `action="/`+f.repo+`/changes/`+id+`/target"`) {
		t.Fatalf("the request page does not offer the target control:\n%s", body)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/target", cookie, url.Values{
		"csrf": {sess.CSRF}, "base": {"parent"}, "head": {"main"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("retarget: status=%d body=%s", resp.StatusCode, body)
	}
	if got, _ := metadata.GetRequest(m.Git(), id); got.Base != "parent" {
		t.Fatalf("base = %s, want parent", got.Base)
	}

	// Closed requests are settled: the head and base are history, not settings.
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"closed"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("close: status=%d body=%s", resp.StatusCode, body)
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/target", cookie, url.Values{
		"csrf": {sess.CSRF}, "base": {"main"}, "head": {headRef},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a closed request changed its target: status=%d", resp.StatusCode)
	}
}

func TestContributorCIIsHeldUntilWriterAllows(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 2 })

	pub, priv := keypair(t, filepath.Join(f.cfg.DataDir, "id_ci_contrib"))
	contrib, err := f.srv.Identity.Create("ci-contrib", pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry(contrib.Name, "contribute"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	base := workRepo(t, map[string]string{"readme.md": "base\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "HEAD:refs/heads/main"); err != nil {
		t.Fatalf("owner base push: %v\n%s", err, errs)
	}
	work := workRepo(t, workflowFile(`version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: say hello
        run: echo "held until allowed"
`))
	head, _, err := runGit(t, work, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	head = strings.TrimSpace(head)
	ref := "contrib/" + contrib.Name + "/ci"
	if _, errs, err := f.gitWithKey(priv, work, "push", f.sshURL(f.repo), "HEAD:refs/heads/"+ref); err != nil {
		t.Fatalf("contributor push: %v\n%s", err, errs)
	}

	// The spool ticker is a quarter second; three ticks are enough to see that
	// ingestion deliberately skipped the tip rather than merely not having
	// reached it.
	deadline := time.Now().Add(750 * time.Millisecond)
	for time.Now().Before(deadline) {
		if list, err := f.srv.Runs.Recent(f.repo, 20); err == nil {
			for _, r := range list {
				if r.SHA == head {
					t.Fatalf("CI ran for an unapproved contributor tip: %+v", r)
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}

	contribSess, contribCookie := f.browserSession(t, contrib.Name)
	resp, body := f.browserPost(t, "/"+f.repo+"/changes", contribCookie, url.Values{
		"csrf": {contribSess.CSRF}, "title": {"CI gate"}, "body": {"please review"},
		"base": {"main"}, "head": {ref},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("contributor request: status=%d body=%s", resp.StatusCode, body)
	}
	list, err := metadata.LoadRequests(m.Git(), metadata.Ref)
	if err != nil || len(list) != 1 {
		t.Fatalf("requests = %v, err = %v", list, err)
	}
	requestID := list[0].ID
	requestURL := "/" + f.repo + "/changes/" + requestID

	// The Runs tab is history only; the approval belongs with the code under review.
	resp, body = f.browserGet(t, "/"+f.repo+"/runs", contribCookie)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "waiting for a maintainer") || strings.Contains(body, "Allow CI</button>") {
		t.Fatalf("runs tab still owns CI approval: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = f.browserGet(t, requestURL, contribCookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "waiting for a maintainer") {
		t.Fatalf("contributor request CI status: status=%d body=%s", resp.StatusCode, body)
	}
	if strings.Contains(body, "Allow CI</button>") {
		t.Fatalf("contributor saw the Allow CI control: body=%s", body)
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/ci/allow", contribCookie, url.Values{
		"csrf": {contribSess.CSRF}, "ref": {"refs/heads/" + ref}, "request": {requestID},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("contributor allowed their own CI: status=%d", resp.StatusCode)
	}

	ownerSess, ownerCookie := f.browserSession(t, f.ownerID)
	resp, body = f.browserGet(t, requestURL, ownerCookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Allow CI</button>") ||
		!strings.Contains(body, `class="warn"`) || !strings.Contains(body, `option value="approved"`) ||
		!strings.Contains(body, "View runs") {
		t.Fatalf("maintainer actions missing from request: status=%d body=%s", resp.StatusCode, body)
	}
	resp, runsPage := f.browserGet(t, "/"+f.repo+"/runs", ownerCookie)
	if resp.StatusCode != http.StatusOK || strings.Contains(runsPage, "Allow CI</button>") || strings.Contains(runsPage, "Awaiting CI approval") {
		t.Fatalf("runs tab should not show contributor CI approval: status=%d body=%s", resp.StatusCode, runsPage)
	}
	resp, codePage := f.browserGet(t, "/"+f.repo+"/source", ownerCookie)
	if resp.StatusCode != http.StatusOK || strings.Contains(codePage, "Allow CI</button>") {
		t.Fatalf("contributor CI control should not be in the code browser: status=%d body=%s", resp.StatusCode, codePage)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/ci/allow", ownerCookie, url.Values{
		"csrf": {ownerSess.CSRF}, "ref": {"refs/heads/" + ref}, "request": {requestID},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("maintainer allow: status=%d body=%s", resp.StatusCode, body)
	}
	if loc := resp.Header.Get("Location"); loc != requestURL {
		t.Fatalf("allow redirect = %q, want %q", loc, requestURL)
	}
	run := f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.SHA == head })
	if run.Ref != "refs/heads/"+ref || run.Status != runs.StatusQueued {
		t.Fatalf("queued run = %+v", run)
	}

	resp, body = f.browserGet(t, requestURL+"/runs", ownerCookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "/runs/"+run.ID) ||
		!strings.Contains(body, "queued") || !strings.Contains(body, "Workflow results") ||
		!strings.Contains(body, "View runs") || !strings.Contains(body, "</html>") {
		t.Fatalf("request runs tab: status=%d body=%s", resp.StatusCode, body)
	}
}

func TestOpenRegistrationPagesAndBegin(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) {
		c.PublicURL = "https://forge.test"
		c.OpenRegistration = true
		c.OpenRegistrationRole = "contributor"
	})

	resp, body := f.browserGet(t, "/-/login", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Create an account") || !strings.Contains(body, "Sign in with a passkey") {
		t.Fatalf("login page: status=%d body=%s", resp.StatusCode, body)
	}
	for _, want := range []string{
		`class="auth-layout"`, `class="auth-panel card form-card"`,
		`class="auth-aside"`, "How sign-in works", "Signing in on a new device?",
		`id="login-username-hint"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("login page is missing %q:\n%s", want, body)
		}
	}
	resp, body = f.browserGet(t, "/-/register", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Step 1 of 2") ||
		!strings.Contains(body, "Step 2 of 2") || !strings.Contains(body, "Create passkey") ||
		!strings.Contains(body, "push your own branches") || !strings.Contains(body, "Already have an account?") ||
		!strings.Contains(body, `data-role="contributor"`) {
		t.Fatalf("register page: status=%d body=%s", resp.StatusCode, body)
	}
	for _, want := range []string{
		`class="auth-layout"`, `class="auth-panel card form-card"`,
		`class="auth-progress"`, `class="auth-progress-bar is-half"`,
		`class="auth-aside"`, "What this account can do", "About your passkey",
		`class="auth-callout"`, `id="register-name-hint"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("register page is missing %q:\n%s", want, body)
		}
	}
	resp, out := f.browserJSON(t, "/-/auth/register/begin", "", "", map[string]string{"username": "newbie"})
	if resp.StatusCode != http.StatusOK || out["publicKey"] == nil {
		t.Fatalf("register begin: status=%d body=%v", resp.StatusCode, out)
	}
	resp, _ = f.browserJSON(t, "/-/auth/register/begin", "", "", map[string]string{"username": "keenan"})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("taken name status = %d, want 409", resp.StatusCode)
	}
	resp, _ = f.browserJSON(t, "/-/auth/register/begin", "", "", map[string]string{"username": "Not A Name"})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid name status = %d, want 400", resp.StatusCode)
	}

	// An account is not created until the authenticator completes the ceremony.
	if _, err := f.srv.Identity.Find("newbie"); err == nil {
		t.Fatal("registration begin created an account before a credential existed")
	}
}

func TestLoginPageAllowsDiscoverableSignIn(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	resp, body := f.browserGet(t, "/-/login", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login page status = %d", resp.StatusCode)
	}
	at := strings.Index(body, `name="username"`)
	if at < 0 || !strings.Contains(body, "Sign in with a passkey") {
		t.Fatalf("login page has no passkey form:\n%s", body)
	}
	input := body[strings.LastIndex(body[:at], "<input"):]
	input = input[:strings.Index(input, ">")+1]
	if strings.Contains(input, "required") {
		t.Fatalf("login username is required, so discoverable passkeys cannot start empty: %s", input)
	}
}

func TestWelcomePageRequiresSignInAndPromptsForSSHKey(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	resp, _ := f.browserGet(t, "/-/welcome", "")
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/-/login?next=") {
		t.Fatalf("anonymous welcome status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	acct, _, err := f.srv.Identity.CreateWithInvite("newbie", "test", 0)
	if err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, acct.Name)
	resp, body := f.browserGet(t, "/-/welcome", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Welcome, newbie") ||
		!strings.Contains(body, "Add an SSH key for Git and the command line") ||
		!strings.Contains(body, "Both credentials act as the same account") ||
		!strings.Contains(body, `href="/-/account#ssh-keys"`) {
		t.Fatalf("welcome page: status=%d body=%s", resp.StatusCode, body)
	}
	_, cookie = f.browserSession(t, f.ownerID)
	resp, body = f.browserGet(t, "/-/welcome", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "SSH key added") {
		t.Fatalf("welcome page for an account with a key: status=%d body=%s", resp.StatusCode, body)
	}
}

func TestOpenRegistrationIsOffByDefault(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	resp, body := f.browserGet(t, "/-/login", "")
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "Create an account") {
		t.Fatalf("login page offered registration while disabled: status=%d body=%s", resp.StatusCode, body)
	}
	resp, _ = f.browserGet(t, "/-/register", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("register page status = %d, want 404", resp.StatusCode)
	}
	resp, _ = f.browserJSON(t, "/-/auth/register/begin", "", "", map[string]string{"username": "newbie"})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("register begin status = %d, want 503", resp.StatusCode)
	}
}

func TestAccountAddsAndRemovesItsOwnSSHKey(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_self_service"))
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pub))
	if err != nil {
		t.Fatal(err)
	}
	fp := ssh.FingerprintSHA256(k)

	resp, body := f.browserPost(t, "/-/account/keys", cookie, url.Values{
		"csrf": {sess.CSRF}, "key": {pub},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/account?tab=security&saved=key-added" {
		t.Fatalf("add key: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if _, page := f.browserGet(t, "/-/account?tab=security&saved=key-added", cookie); !strings.Contains(page, "SSH key added.") {
		t.Fatalf("added key has no confirmation:\n%s", page)
	}
	a, err := f.srv.Identity.Find(f.ownerID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, key := range a.Keys {
		if key.Fingerprint == fp {
			found = true
		}
	}
	if !found {
		t.Fatalf("added key %s is not on the account: %+v", fp, a.Keys)
	}

	resp, body = f.browserPost(t, "/-/account/keys/remove", cookie, url.Values{
		"csrf": {sess.CSRF}, "fingerprint": {fp},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/account?tab=security&saved=key-removed" {
		t.Fatalf("remove key: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if _, page := f.browserGet(t, "/-/account?tab=security&saved=key-removed", cookie); !strings.Contains(page, "SSH key removed.") {
		t.Fatalf("removed key has no confirmation:\n%s", page)
	}
	a, _ = f.srv.Identity.Find(f.ownerID)
	for _, key := range a.Keys {
		if key.Fingerprint == fp {
			t.Fatal("removed key is still on the account")
		}
	}
}

// A refused account write keeps the page and the submitted value instead of
// replacing the form with a bare error body.
func TestAccountFormErrorsPreserveInput(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	badKey := "not an SSH public key"
	resp, body := f.browserPost(t, "/-/account/keys", cookie, url.Values{
		"csrf": {sess.CSRF}, "key": {badKey},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid key: status=%d body=%s", resp.StatusCode, body)
	}
	if strings.Contains(body, `<div class="flash bad" role="alert">`) {
		t.Fatalf("invalid key shows a page-level error behind the dialog:\n%s", body)
	}
	for _, want := range []string{
		`<!doctype html>`, `id="credentials"`, `role="alert"`,
		"not an SSH public key", "paste the contents of a .pub file",
		`name="key"`, badKey, `data-open-credential="ssh-key"`,
		`class="error credential-error"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("invalid key response is missing %q:\n%s", want, body)
		}
	}
	if a, err := f.srv.Identity.Find(f.ownerID); err != nil || len(a.Keys) != 1 {
		t.Fatalf("an invalid key changed the account: %+v, %v", a, err)
	}

	cred := identity.Credential{ID: []byte("passkey-laptop"), PublicKey: []byte("key-laptop"), Label: "laptop"}
	if err := f.srv.Identity.AddCredential(f.ownerID, cred, "test"); err != nil {
		t.Fatal(err)
	}
	tooLong := strings.Repeat("x", identity.MaxCredentialLabel+1)
	resp, body = f.browserPost(t, "/-/account/passkeys/rename", cookie, url.Values{
		"csrf": {sess.CSRF}, "credential": {identity.CredentialIDString(cred.ID)}, "label": {tooLong},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("overlong passkey label: status=%d body=%s", resp.StatusCode, body)
	}
	for _, want := range []string{`<!doctype html>`, `role="alert"`, "passkey label", tooLong, `class="inline-edit" open`} {
		if !strings.Contains(body, want) {
			t.Fatalf("invalid passkey response is missing %q:\n%s", want, body)
		}
	}
	creds, err := f.srv.Identity.Credentials(f.ownerID)
	if err != nil || len(creds) != 1 || creds[0].Label != "laptop" {
		t.Fatalf("a refused rename changed the passkey: %+v, %v", creds, err)
	}
}

// The bio is the one piece of public profile prose an account owns: the browser
// writes it with its own session, the profile renders it safely, and a refused
// write leaves the stored one alone.
func TestAccountSavesAndShowsProfileBio(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/-/account", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `action="/-/account/bio"`) {
		t.Fatalf("account page has no bio form: status=%d\n%s", resp.StatusCode, body)
	}

	bio := "  I work on **voles** and @keenan.\n\n<script>alert(1)</script>  "
	resp, body = f.browserPost(t, "/-/account/bio", cookie, url.Values{
		"csrf": {sess.CSRF}, "bio": {bio},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/account?saved=bio#bio" {
		t.Fatalf("save bio: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	want := strings.TrimSpace(bio)
	a, err := f.srv.Identity.Find(f.ownerID)
	if err != nil || a.Bio != want {
		t.Fatalf("stored bio = %q, want %q (err=%v)", a.Bio, want, err)
	}

	resp, page := f.browserGet(t, "/-/account?saved=bio", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, `role="status">Bio saved.</div>`) || !strings.Contains(page, "I work on **voles**") {
		t.Fatalf("saved account page = %d:\n%s", resp.StatusCode, page)
	}
	resp, profile := f.browserGet(t, "/-/u/"+f.ownerID, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("profile = %d: %s", resp.StatusCode, profile)
	}
	for _, want := range []string{
		`class="panel profile-bio"`,
		"<strong>voles</strong>",
		`href="/-/u/` + f.ownerID + `"`,
		`>@` + f.ownerID + `</a>`,
	} {
		if !strings.Contains(profile, want) {
			t.Fatalf("profile is missing %q:\n%s", want, profile)
		}
	}
	if strings.Contains(profile, "<script>alert(1)</script>") {
		t.Fatalf("the profile emitted the bio's script tag:\n%s", profile)
	}

	// CSRF and the length limit are refused without changing the stored bio.
	resp, _ = f.browserPost(t, "/-/account/bio", cookie, url.Values{
		"csrf": {"wrong"}, "bio": {"hijacked"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad CSRF status = %d, want 403", resp.StatusCode)
	}
	resp, body = f.browserPost(t, "/-/account/bio", cookie, url.Values{
		"csrf": {sess.CSRF}, "bio": {strings.Repeat("x", identity.MaxBio+1)},
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "limit") {
		t.Fatalf("overlong bio = %d: %s", resp.StatusCode, body)
	}
	if a, _ := f.srv.Identity.Find(f.ownerID); a.Bio != want {
		t.Fatalf("a refused bio changed the account to %q", a.Bio)
	}

	// Clearing the bio removes the section from the profile.
	resp, body = f.browserPost(t, "/-/account/bio", cookie, url.Values{
		"csrf": {sess.CSRF}, "bio": {"   "},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("clear bio: status=%d body=%s", resp.StatusCode, body)
	}
	_, profile = f.browserGet(t, "/-/u/"+f.ownerID, "")
	if strings.Contains(profile, `class="panel profile-bio"`) {
		t.Fatalf("a cleared bio still renders:\n%s", profile)
	}
}

// The account page separates the public profile form from credentials and
// sessions. The old appearance tab is gone, so an old appearance link falls back
// to Profile.
func TestAccountPageTabsOrganizeProfileAndSecurity(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	cred := identity.Credential{ID: []byte("passkey-laptop"), PublicKey: []byte("key-laptop"), Label: "laptop"}
	if err := f.srv.Identity.AddCredential(f.ownerID, cred, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)

	profile := func(path string) string {
		t.Helper()
		resp, body := f.browserGet(t, path, cookie)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d: %s", path, resp.StatusCode, body)
		}
		return body
	}

	overview := profile("/-/account")
	for _, want := range []string{
		`aria-label="Account"`,
		`class="active" href="/-/account" aria-current="page"`,
		`href="/-/account?tab=security"`,
		`action="/-/account/bio"`,
		`data-md-editor`,
		`data-md-preview-url="/-/account/bio/preview"`,
		`data-md-tab="preview"`,
		`data-md-format="bold"`,
		`value="` + f.ownerID + `" disabled readonly`,
		`>Status`, `>Joined`, `>Instance role`,
		`<p class="page-sub">Manage your public profile`,
		`class="profile-layout"`, `class="card profile-details-card"`,
		`aria-labelledby="account-details-title"`, `>Account details</h2>`,
		`class="card form-card profile-bio-card"`, `id="bio"`,
		`>Profile bio</h2>`, `href="/-/u/` + f.ownerID + `"`,
	} {
		if !strings.Contains(overview, want) {
			t.Fatalf("profile tab is missing %q:\n%s", want, overview)
		}
	}
	for _, other := range []string{
		`href="/-/account?tab=appearance"`, "data-font-scale-select",
		"Add credential", `data-credential-dialog`, "Sessions",
	} {
		if strings.Contains(overview, other) {
			t.Fatalf("profile tab shows another tab's content %q:\n%s", other, overview)
		}
	}

	security := profile("/-/account?tab=security")
	for _, want := range []string{
		`class="active" href="/-/account?tab=security" aria-current="page"`,
		"Credentials", `class="mobile-cards credentials-table"`,
		">Add credential</button>", `data-credential-dialog-open`,
		`data-credential-choice="ssh-key"`, `data-credential-choice="passkey"`, `data-credential-choice="device-link"`,
		"Public SSH key", ">Passkey<", "Device link",
		`data-credential-dialog-title`, `data-credential-back`, `class="credential-dialog-body"`,
		`data-credential-title="Add public SSH key"`, `data-credential-title="Add a passkey"`,
		`data-credential-title="Create a device link"`, `data-device-link-create`, `data-device-link-done`,
		`data-auth="passkey"`, `data-auth="device-link"`,
		`action="/-/account/keys/rename"`, `action="/-/account/passkeys/rename"`,
		`class="inline-edit"`, `data-inline-edit-close`, `class="value-copy"`, `data-copy=`,
		`title="Copy SSH key fingerprint"`, `title="Copy passkey credential ID"`,
		">Type<", ">Label<", ">Identifier<", ">Created<", ">Last used<",
		"SSH key", "Passkey", "Sessions",
	} {
		if !strings.Contains(security, want) {
			t.Fatalf("security tab is missing %q:\n%s", want, security)
		}
	}
	for _, other := range []string{
		`action="/-/account/bio"`, "data-font-scale-select", `>Rename</summary>`,
		`class="add-panel"`, "Appearance",
	} {
		if strings.Contains(security, other) {
			t.Fatalf("security tab shows another tab's content %q:\n%s", other, security)
		}
	}

	// Old appearance links fall back to Profile, not a missing section.
	for _, path := range []string{"/-/account?tab=appearance", "/-/account?tab=bogus"} {
		got := profile(path)
		if !strings.Contains(got, `action="/-/account/bio"`) || strings.Contains(got, "data-font-scale-select") {
			t.Fatalf("%s did not fall back to profile:\n%s", path, got)
		}
	}
}

// SSH keys carry editable labels and usage timestamps, and a rejected label
// keeps the inline editor open with the submitted text.
func TestAccountLabelsSSHKeysAndShowsUsage(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_key_label"))
	parsed, _, _, _, err := ssh.ParseAuthorizedKey([]byte(pub))
	if err != nil {
		t.Fatal(err)
	}
	fp := ssh.FingerprintSHA256(parsed)

	resp, body := f.browserPost(t, "/-/account/keys", cookie, url.Values{
		"csrf": {sess.CSRF}, "key": {pub}, "label": {" work laptop "},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/account?tab=security&saved=key-added" {
		t.Fatalf("add labelled key: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	keys, err := f.srv.Identity.Keys(f.ownerID)
	if err != nil {
		t.Fatal(err)
	}
	var added identity.Key
	for _, key := range keys {
		if key.Fingerprint == fp {
			added = key
		}
	}
	if added.Fingerprint == "" || added.Comment != "work laptop" || added.Created.IsZero() || !added.LastUsed.IsZero() {
		t.Fatalf("added key = %+v, want label, created time, and no last use yet", added)
	}

	used := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	if err := f.srv.Identity.UpdateKeyLastUsed(fp, used); err != nil {
		t.Fatal(err)
	}
	_, page := f.browserGet(t, "/-/account?tab=security", cookie)
	page = html.UnescapeString(page)
	for _, want := range []string{
		"work laptop", "SSH key", ">Created<", ">Last used<",
		`title="` + used.Format("2006-01-02 15:04 MST") + `"`,
		`name="fingerprint" value="` + fp + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("security table is missing %q:\n%s", want, page)
		}
	}

	// Renaming changes only the stored label, not the fingerprint.
	resp, body = f.browserPost(t, "/-/account/keys/rename", cookie, url.Values{
		"csrf": {sess.CSRF}, "fingerprint": {fp}, "label": {"build key"},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/account?tab=security&saved=key-renamed" {
		t.Fatalf("rename key: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if _, page := f.browserGet(t, "/-/account?tab=security&saved=key-renamed", cookie); !strings.Contains(page, "SSH key renamed.") {
		t.Fatalf("renamed key has no confirmation:\n%s", page)
	}
	keys, _ = f.srv.Identity.Keys(f.ownerID)
	for _, key := range keys {
		if key.Fingerprint == fp && key.Comment != "build key" {
			t.Fatalf("renamed key label = %q, want build key", key.Comment)
		}
	}

	overlong := strings.Repeat("x", identity.MaxKeyLabel+1)
	resp, body = f.browserPost(t, "/-/account/keys/rename", cookie, url.Values{
		"csrf": {sess.CSRF}, "fingerprint": {fp}, "label": {overlong},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("overlong key label: status=%d body=%s", resp.StatusCode, body)
	}
	for _, want := range []string{`role="alert"`, "SSH key label", overlong, `class="inline-edit" open`} {
		if !strings.Contains(body, want) {
			t.Fatalf("invalid key label response is missing %q:\n%s", want, body)
		}
	}
	keys, _ = f.srv.Identity.Keys(f.ownerID)
	for _, key := range keys {
		if key.Fingerprint == fp && key.Comment != "build key" {
			t.Fatalf("refused rename changed the key label to %q", key.Comment)
		}
	}
}

// The bio editor has the same Write/Preview toolbar and sanitizer as the issue
// editor, and mentions still link to real accounts in preview.
func TestAccountBioPreviewMatchesProfileRenderer(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, preview := f.browserPost(t, "/-/account/bio/preview", cookie, url.Values{
		"csrf": {sess.CSRF},
		"body": {"Works on **voles** with @" + f.ownerID + ".\n\n<script>alert(1)</script>\n"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bio preview = %d:\n%s", resp.StatusCode, preview)
	}
	for _, want := range []string{
		"<strong>voles</strong>", `href="/-/u/` + f.ownerID + `"`, ">@" + f.ownerID + "</a>",
	} {
		if !strings.Contains(preview, want) {
			t.Fatalf("bio preview is missing %q:\n%s", want, preview)
		}
	}
	if strings.Contains(preview, "<script>") || strings.Contains(preview, "alert(1)") {
		t.Fatalf("bio preview leaked a script:\n%s", preview)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("bio preview Content-Type = %q", ct)
	}
	resp, _ = f.browserPost(t, "/-/account/bio/preview", cookie, url.Values{
		"csrf": {"wrong"}, "body": {"**nope**"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bio preview without CSRF = %d, want 403", resp.StatusCode)
	}
}

// A page left open through another sign-in carries the CSRF token of the old
// session. The write must not happen, and the refusal must say what to do rather
// than leaving the person with "bad request" and no way forward.
func TestAStaleAccountFormSaysToReload(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	stale, _ := f.browserSession(t, f.ownerID)
	current, cookie := f.browserSession(t, f.ownerID)
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_stale_form"))

	resp, body := f.browserPost(t, "/-/account/keys", cookie, url.Values{
		"csrf": {stale.CSRF}, "key": {pub},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("stale token: status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "reload") {
		t.Fatalf("the refusal does not say how to recover:\n%s", body)
	}
	if a, err := f.srv.Identity.Find(f.ownerID); err != nil || len(a.Keys) != 1 {
		t.Fatalf("the refused write changed the account: %+v, %v", a, err)
	}

	// Reloading is the repair: the same form with the current session's token
	// adds the key.
	resp, body = f.browserPost(t, "/-/account/keys", cookie, url.Values{
		"csrf": {current.CSRF}, "key": {pub},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("current token: status=%d body=%s", resp.StatusCode, body)
	}
}

// TestDisplayNameRouteIsGone: an account is only its registered name, so there
// is no second label to change.
func TestDisplayNameRouteIsGone(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	_, cookie := f.browserSession(t, f.ownerID)
	resp, _ := f.browserPost(t, "/-/account/display", cookie, url.Values{"display": {"Keenan O'Brien"}})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("display route status = %d, want 404", resp.StatusCode)
	}
}

// The body of a sign-out is bounded before it is parsed. A request that carries
// more than a CSRF field is refused rather than read.
func TestLogoutRefusesAnOversizedBody(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	req, err := http.NewRequest("POST", f.http.URL+"/-/logout",
		strings.NewReader("csrf="+sess.CSRF+"&padding="+strings.Repeat("a", 128<<10)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", cookie)
	resp, err := noRedirectAuth.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversized logout body = %d, want 400", resp.StatusCode)
	}
	if _, err := f.srv.Sessions.Lookup(sess.Token); err != nil {
		t.Fatal("a refused logout revoked the session")
	}
}

// The begin endpoint answers with the same shape whether or not the account
// exists, and stops answering at all once an address has spent its budget.
func TestLoginBeginIsRateLimited(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)

	var sawOK, sawLimited bool
	for i := 0; i < 100; i++ {
		resp, _ := f.browserJSON(t, "/-/auth/login/begin", "", "", map[string]string{"username": "nobody"})
		switch resp.StatusCode {
		case http.StatusOK:
			if sawLimited {
				t.Fatal("a limited address was served again without waiting")
			}
			sawOK = true
		case http.StatusTooManyRequests:
			sawLimited = true
			if resp.Header.Get("Retry-After") == "" {
				t.Fatal("the rate limit response has no Retry-After")
			}
		default:
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if sawLimited {
			break
		}
	}
	if !sawOK || !sawLimited {
		t.Fatalf("ok=%v limited=%v; the login endpoint is not rate limited", sawOK, sawLimited)
	}
}

// An account page carries the session and the passkeys on it; neither is
// something a cache or another origin should receive.
func TestAccountPageIsNotCached(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	_, cookie := f.browserSession(t, f.ownerID)
	resp, _ := f.browserGet(t, "/-/account", cookie)
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("account page Cache-Control = %q", got)
	}
	if got := resp.Header.Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("account page Referrer-Policy = %q", got)
	}
}

// A cross-origin form post is refused even with a valid CSRF token: the token is
// the first lock, and the browser's own statement about where the request came
// from is the second. A same-origin post is unaffected.
func TestCrossOriginPostIsRefused(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	post := func(origin string) *http.Response {
		body := strings.NewReader(url.Values{"csrf": {sess.CSRF}}.Encode())
		req, err := http.NewRequest("POST", f.http.URL+"/-/logout", body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Cookie", cookie)
		req.Header.Set("Origin", origin)
		resp, err := noRedirectAuth.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	if resp := post("https://evil.example"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin logout = %d, want 403", resp.StatusCode)
	}
	if _, err := f.srv.Sessions.Lookup(sess.Token); err != nil {
		t.Fatal("a refused cross-origin request revoked the session")
	}
	// public_url is the instance's origin, which is what the browser says.
	if resp := post("https://forge.test"); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("same-origin logout = %d, want 303", resp.StatusCode)
	}
}

// The Security tab marks the current session and lets the account sign out one
// other session or all of them without ending the session reading the page.
func TestAccountSignsOutOwnSessions(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	current, cookie := f.browserSession(t, f.ownerID)
	other, _ := f.browserSession(t, f.ownerID)
	extra, _ := f.browserSession(t, f.ownerID)

	resp, page := f.browserGet(t, "/-/account?tab=security", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("security tab = %d: %s", resp.StatusCode, page)
	}
	for _, want := range []string{
		"Sign out other sessions",
		"This session",
		`action="/-/account/sessions/revoke"`,
		`name="session" value="` + other.ID + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("security tab is missing %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, `name="session" value="`+current.ID+`"`) {
		t.Fatalf("the current session was offered a revoke button:\n%s", page)
	}

	// One chosen session goes; the current one stays signed in.
	resp, body := f.browserPost(t, "/-/account/sessions/revoke", cookie, url.Values{
		"csrf": {current.CSRF}, "session": {other.ID},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/account?tab=security&saved=session-revoked" {
		t.Fatalf("revoke session: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if _, err := f.srv.Sessions.Lookup(other.Token); err == nil {
		t.Fatal("the revoked session still works")
	}
	if _, err := f.srv.Sessions.Lookup(current.Token); err != nil {
		t.Fatalf("revoking another session ended the current one: %v", err)
	}
	if _, page := f.browserGet(t, "/-/account?tab=security&saved=session-revoked", cookie); !strings.Contains(page, "Session signed out.") {
		t.Fatalf("revoked session has no confirmation:\n%s", page)
	}

	// A crafted form cannot use this endpoint to end the current session.
	resp, body = f.browserPost(t, "/-/account/sessions/revoke", cookie, url.Values{
		"csrf": {current.CSRF}, "session": {current.ID},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("revoking the current session: status=%d body=%s", resp.StatusCode, body)
	}
	if _, err := f.srv.Sessions.Lookup(current.Token); err != nil {
		t.Fatalf("the refused form ended the current session: %v", err)
	}

	// Sign out every other session; the current one remains.
	resp, body = f.browserPost(t, "/-/account/sessions/revoke-others", cookie, url.Values{
		"csrf": {current.CSRF},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/account?tab=security&saved=sessions-revoked" {
		t.Fatalf("revoke other sessions: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if _, err := f.srv.Sessions.Lookup(extra.Token); err == nil {
		t.Fatal("another session survived revoke-others")
	}
	if _, err := f.srv.Sessions.Lookup(current.Token); err != nil {
		t.Fatalf("revoke-others ended the current session: %v", err)
	}
	if _, page := f.browserGet(t, "/-/account?tab=security&saved=sessions-revoked", cookie); !strings.Contains(page, "Other sessions signed out.") {
		t.Fatalf("revoke-others has no confirmation:\n%s", page)
	}

	// Both writes require the session's CSRF token.
	for _, path := range []string{"/-/account/sessions/revoke", "/-/account/sessions/revoke-others"} {
		resp, _ = f.browserPost(t, path, cookie, url.Values{
			"csrf": {"wrong"}, "session": {extra.ID},
		})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s without CSRF: status=%d, want 403", path, resp.StatusCode)
		}
	}
}

// A passkey can be relabelled and removed from the account page. The writes are the
// person's own, scoped by the session account, and a removal takes its sessions with
// it.
func TestAccountRenamesAndRemovesItsOwnPasskeys(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)
	laptop := identity.Credential{ID: []byte("passkey-laptop"), PublicKey: []byte("key-laptop"), Label: "laptop"}
	phone := identity.Credential{ID: []byte("passkey-phone"), PublicKey: []byte("key-phone"), Label: "phone"}
	for _, cred := range []identity.Credential{laptop, phone} {
		if err := f.srv.Identity.AddCredential(f.ownerID, cred, "test"); err != nil {
			t.Fatal(err)
		}
	}

	resp, body := f.browserPost(t, "/-/account/passkeys/rename", cookie, url.Values{
		"csrf": {sess.CSRF}, "credential": {identity.CredentialIDString(laptop.ID)}, "label": {"desk key"},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/account?tab=security&saved=passkey-renamed" {
		t.Fatalf("rename: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if _, page := f.browserGet(t, "/-/account?tab=security&saved=passkey-renamed", cookie); !strings.Contains(page, "Passkey renamed.") {
		t.Fatalf("renamed passkey has no confirmation:\n%s", page)
	}
	creds, err := f.srv.Identity.Credentials(f.ownerID)
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{}
	for _, cred := range creds {
		labels[identity.CredentialIDString(cred.ID)] = cred.Label
	}
	if got := labels[identity.CredentialIDString(laptop.ID)]; got != "desk key" {
		t.Fatalf("label = %q, want desk key", got)
	}
	if got := labels[identity.CredentialIDString(phone.ID)]; got != "phone" {
		t.Fatalf("the other passkey's label changed to %q", got)
	}

	// One of several goes, and the account keeps the way in it still has.
	resp, body = f.browserPost(t, "/-/account/passkeys/remove", cookie, url.Values{
		"csrf": {sess.CSRF}, "credential": {identity.CredentialIDString(laptop.ID)},
	})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/-/account?tab=security&saved=passkey-removed" {
		t.Fatalf("remove: status=%d location=%q body=%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if _, page := f.browserGet(t, "/-/account?tab=security&saved=passkey-removed", cookie); !strings.Contains(page, "Passkey removed.") {
		t.Fatalf("removed passkey has no confirmation:\n%s", page)
	}
	if creds, _ = f.srv.Identity.Credentials(f.ownerID); len(creds) != 1 {
		t.Fatalf("after the removal the account has %d passkey(s), want 1", len(creds))
	}

	// The forms are writes, so they carry the token like every other one.
	resp, _ = f.browserPost(t, "/-/account/passkeys/remove", cookie, url.Values{
		"csrf": {"not-the-token"}, "credential": {identity.CredentialIDString(phone.ID)},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a post without the token: status=%d, want 403", resp.StatusCode)
	}
	if creds, _ = f.srv.Identity.Credentials(f.ownerID); len(creds) != 1 {
		t.Fatal("a post without the token removed a passkey")
	}
}

// The last passkey is the last way into the account. With an SSH key the account can
// still push, so the removal is allowed; with nothing else it is refused rather than
// locking somebody out of a page they are reading.
func TestTheLastPasskeyIsOnlyRemovedWhenSomethingElseGetsIn(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)
	only := identity.Credential{ID: []byte("passkey-only"), PublicKey: []byte("key-only"), Label: "only"}
	if err := f.srv.Identity.AddCredential(f.ownerID, only, "test"); err != nil {
		t.Fatal(err)
	}
	// Model an account whose only credential is the passkey: the fixture's owner was
	// created with an SSH key.
	a, err := f.srv.Identity.Find(f.ownerID)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range a.Keys {
		if err := f.srv.Identity.RemoveKey(f.ownerID, key.Fingerprint, "test"); err != nil {
			t.Fatal(err)
		}
	}

	resp, body := f.browserPost(t, "/-/account/passkeys/remove", cookie, url.Values{
		"csrf": {sess.CSRF}, "credential": {identity.CredentialIDString(only.ID)},
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("removing the only way in: status=%d body=%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "only way into your account") {
		t.Fatalf("the refusal does not explain itself:\n%s", body)
	}
	if creds, _ := f.srv.Identity.Credentials(f.ownerID); len(creds) != 1 {
		t.Fatal("the refused removal took the passkey anyway")
	}

	// An SSH key is a way in — it pushes and clones — so the same removal is allowed.
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_last_way_in"))
	resp, body = f.browserPost(t, "/-/account/keys", cookie, url.Values{"csrf": {sess.CSRF}, "key": {pub}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("add key: status=%d body=%s", resp.StatusCode, body)
	}
	resp, body = f.browserPost(t, "/-/account/passkeys/remove", cookie, url.Values{
		"csrf": {sess.CSRF}, "credential": {identity.CredentialIDString(only.ID)},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("removing a passkey with an SSH key on the account: status=%d body=%s", resp.StatusCode, body)
	}
}

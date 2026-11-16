package server_test

// Channels are a mutable server-side alias to an immutable release: the page
// redirects, the tree serves the target's files, and moving the pointer is a
// maintainer action with an audit line. The CLI and the releases page's form are
// two transports for the same writes and the same checks.

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/channel"
)

// channelWork is a clone with an origin remote, which is what the CLI resolves
// before it asks the instance over SSH.
func channelWork(t *testing.T, f *fixture) string {
	t.Helper()
	work := workRepo(t, map[string]string{"readme.md": "channels\n"})
	if _, errs, err := runGit(t, work, "remote", "add", "origin", f.sshURL(f.repo)); err != nil {
		t.Fatalf("remote: %v: %s", err, errs)
	}
	return work
}

func setChannelCLI(t *testing.T, f *fixture, key, work, name, tag, description string) {
	t.Helper()
	out, errOut, err := f.cliWithKey(key, work, "release", "channel", "set", name, tag, "-m", description)
	if err != nil {
		t.Fatalf("channel set: %v\n%s%s", err, out, errOut)
	}
}

func TestChannelPageAndTree(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	data := []byte("Package: vole\n")
	attachArtifact(t, f, "v1.0.0", "apt/Packages", data)
	setChannelCLI(t, f, f.keyPath, channelWork(t, f), "stable", "v1.0.0", "Recommended for production.")

	code, page := f.get("/" + f.repo + "/releases")
	if code != 200 {
		t.Fatalf("releases page = %d", code)
	}
	for _, want := range []string{"stable", "v1.0.0", "Recommended for production.", "/channels/stable"} {
		if !strings.Contains(page, want) {
			t.Fatalf("releases page does not show %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "/releases/channels/new") {
		t.Fatalf("anonymous releases page exposes the channel form link:\n%s", page)
	}

	if code, release := f.get("/" + f.repo + "/releases/v1.0.0"); code != 200 ||
		!strings.Contains(release, "/channels/stable") {
		t.Fatalf("release page = %d, badge missing:\n%s", code, release)
	}

	req, _ := http.NewRequest(http.MethodGet, f.http.URL+"/"+f.repo+"/channels/stable", nil)
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/"+f.repo+"/releases/v1.0.0" {
		t.Fatalf("channel redirect = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	resp, err = http.Get(f.http.URL + "/" + f.repo + "/channels/stable/apt/Packages")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != string(data) {
		t.Fatalf("channel file = %d %q", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("channel Content-Type = %q, want octet-stream", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, `filename="Packages"`) {
		t.Fatalf("channel Content-Disposition = %q", cd)
	}
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "must-revalidate") {
		t.Fatalf("channel Cache-Control = %q", cc)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("channel file is served without nosniff")
	}

	if code, _ := f.get("/" + f.repo + "/channels/stable/missing"); code != 404 {
		t.Fatalf("missing channel file = %d, want 404", code)
	}
	if code, _ := f.get("/" + f.repo + "/channels/missing"); code != 404 {
		t.Fatalf("missing channel = %d, want 404", code)
	}
}

func TestChannelWriteFromTheBrowser(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	// The maintainer sees the link to the form; the list itself stays readable to
	// everyone.
	_, page := f.browserGet(t, "/"+f.repo+"/releases", cookie)
	for _, want := range []string{"New channel", "/releases/channels/new"} {
		if !strings.Contains(page, want) {
			t.Fatalf("maintainer releases page does not show %q:\n%s", want, page)
		}
	}

	// The form selects an annotated release; a channel cannot name a tag that is
	// not a release, so there is no free-text target to get wrong.
	_, page = f.browserGet(t, "/"+f.repo+"/releases/channels/new", cookie)
	for _, want := range []string{`<select name="tag"`, "New channel", `value="v1.0.0"`, `value="v0.9.0"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("new channel form does not show %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, `value="scratch-tag"`) {
		t.Fatalf("channel form offers a lightweight tag:\n%s", page)
	}

	resp, body := f.browserPost(t, "/"+f.repo+"/channels", cookie, url.Values{
		"csrf": {sess.CSRF}, "channel": {"stable"}, "tag": {"v1.0.0"},
		"description": {"Recommended for production."},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create channel = %d, want 303:\n%s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Location"); got != "/"+f.repo+"/releases#channels" {
		t.Fatalf("create channel Location = %q", got)
	}
	_, page = f.browserGet(t, "/"+f.repo+"/releases", cookie)
	for _, want := range []string{"Recommended for production.", "v1.0.0", "/channels/stable", "/releases/channels/edit?channel=stable"} {
		if !strings.Contains(page, want) {
			t.Fatalf("releases page after create does not show %q:\n%s", want, page)
		}
	}

	// The edit page selects the current target and keeps the description.
	_, page = f.browserGet(t, "/"+f.repo+"/releases/channels/edit?channel=stable", cookie)
	for _, want := range []string{"Edit channel stable", `value="v1.0.0" selected`, "Recommended for production."} {
		if !strings.Contains(page, want) {
			t.Fatalf("edit channel form does not show %q:\n%s", want, page)
		}
	}

	// A second set moves the same name; it does not create a second channel.
	resp, body = f.browserPost(t, "/"+f.repo+"/channels", cookie, url.Values{
		"csrf": {sess.CSRF}, "channel": {"stable"}, "tag": {"v0.9.0"},
		"description": {"Older but stable."}, "editing": {"1"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("move channel = %d, want 303:\n%s", resp.StatusCode, body)
	}
	_, page = f.get("/" + f.repo + "/releases")
	if !strings.Contains(page, "Older but stable.") || strings.Contains(page, "Recommended for production.") {
		t.Fatalf("releases page after move did not replace the description:\n%s", page)
	}

	// A lightweight tag is refused by the form as it is by the CLI.
	resp, body = f.browserPost(t, "/"+f.repo+"/channels", cookie, url.Values{
		"csrf": {sess.CSRF}, "channel": {"beta"}, "tag": {"scratch-tag"},
	})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "lightweight") {
		t.Fatalf("lightweight channel target = %d, want 400:\n%s", resp.StatusCode, body)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/channels/stable/clear", cookie, url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("clear channel = %d, want 303:\n%s", resp.StatusCode, body)
	}
	_, page = f.get("/" + f.repo + "/releases")
	if strings.Contains(page, "Older but stable.") || strings.Contains(page, "/channels/stable") {
		t.Fatalf("releases page still shows the cleared channel:\n%s", page)
	}

	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"web.channel.set", "web.channel.clear", "stable -> v1.0.0", "stable -> v0.9.0"} {
		if !strings.Contains(string(audit), want) {
			t.Fatalf("audit log does not contain %q:\n%s", want, audit)
		}
	}
}

func TestChannelDanglingTarget(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	m := mustRepo(t, f)
	if err := f.srv.Channels.Set(m.ID, channel.Channel{
		Name:          "stable",
		Release:       "v9.9.9",
		ReleaseObject: strings.Repeat("a", 40),
		UpdatedBy:     "keenan",
		UpdatedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}

	code, page := f.get("/" + f.repo + "/releases")
	if code != 200 || !strings.Contains(page, "dangling") || !strings.Contains(page, "v9.9.9") {
		t.Fatalf("releases page = %d, want a dangling marker:\n%s", code, page)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	if code, form := f.browserGet(t, "/"+f.repo+"/releases/channels/edit?channel=stable", cookie); code.StatusCode != 200 ||
		!strings.Contains(form, "no longer a valid annotated release") || !strings.Contains(form, "v9.9.9") {
		t.Fatalf("dangling channel form = %d, want the missing target:\n%s", code.StatusCode, form)
	}
	if code, _ := f.get("/" + f.repo + "/channels/stable"); code != 404 {
		t.Fatalf("dangling channel = %d, want 404", code)
	}
	if code, _ := f.get("/" + f.repo + "/channels/stable/apt/Packages"); code != 404 {
		t.Fatalf("dangling channel file = %d, want 404", code)
	}
}

func TestChannelMoveRequiresMaintain(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	work := channelWork(t, f)

	pub, priv := keypair(t, filepath.Join(f.cfg.DataDir, "id_contrib"))
	contrib, err := f.srv.Identity.Create("carol", pub, "test")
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

	_, errOut, err := f.cliWithKey(priv, work, "release", "channel", "set", "stable", "v1.0.0", "-m", "move")
	if err == nil || !strings.Contains(errOut, "maintain") {
		t.Fatalf("contributor channel move = %v: %s, want a maintain refusal", err, errOut)
	}

	contribSess, contribCookie := f.browserSession(t, contrib.Name)
	if resp, _ := f.browserPost(t, "/"+f.repo+"/channels", contribCookie, url.Values{
		"csrf": {contribSess.CSRF}, "channel": {"beta"}, "tag": {"v1.0.0"},
	}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("contributor channel write = %d, want 404", resp.StatusCode)
	}
	if resp, _ := f.browserGet(t, "/"+f.repo+"/releases/channels/new", contribCookie); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("contributor channel form = %d, want 404", resp.StatusCode)
	}

	setChannelCLI(t, f, f.addWriter(t), work, "stable", "v1.0.0", "moved")
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "channel.set") || !strings.Contains(string(audit), "stable -> v1.0.0") {
		t.Fatalf("audit log has no channel move:\n%s", audit)
	}
	if code, page := f.get("/" + f.repo + "/releases"); code != 200 || !strings.Contains(page, "v1.0.0") {
		t.Fatalf("releases page after move = %d:\n%s", code, page)
	}
}

func TestChannelFileIsNotPublicOnAPrivateRepo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	work := workRepo(t, map[string]string{"readme.md": "secret\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "notes\n"); err != nil {
		t.Fatalf("tag: %v: %s", err, errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	attachArtifact(t, f, "v1.0.0", "apt/Packages", []byte("Package: vole\n"))
	m := mustRepo(t, f)
	ttag, err := m.Git().Tag("v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Channels.Set(m.ID, channel.Channel{
		Name:          "stable",
		Release:       "v1.0.0",
		ReleaseObject: ttag.OID,
		UpdatedBy:     "keenan",
		UpdatedAt:     time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.get("/" + f.repo + "/channels/stable/apt/Packages"); code != 404 {
		t.Fatalf("private channel file = %d, want 404", code)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/"+f.repo+"/channels/stable/apt/Packages", cookie)
	if resp.StatusCode != 200 || body != "Package: vole\n" {
		t.Fatalf("owner channel file = %d %q", resp.StatusCode, body)
	}
	if cc := resp.Header.Get("Cache-Control"); strings.Contains(cc, "public") {
		t.Fatalf("private channel Cache-Control = %q", cc)
	}
}

func TestChannelCLI(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	work := channelWork(t, f)

	out, errOut, err := f.cli(work, "release", "channel", "set", "stable", "v1.0.0", "-m", "CLI channel")
	if err != nil {
		t.Fatalf("channel set: %v\n%s%s", err, out, errOut)
	}
	if !strings.Contains(out, "stable -> v1.0.0") {
		t.Fatalf("channel set output = %q", out)
	}
	if code, page := f.get("/" + f.repo + "/releases"); code != 200 || !strings.Contains(page, "CLI channel") {
		t.Fatalf("releases page after CLI set = %d:\n%s", code, page)
	}

	out, errOut, err = f.cli(work, "release", "channel", "list")
	if err != nil || !strings.Contains(out, "stable") || !strings.Contains(out, "v1.0.0") {
		t.Fatalf("channel list = %v %q %q", err, out, errOut)
	}

	out, errOut, err = f.cli(work, "release", "channel", "clear", "stable")
	if err != nil {
		t.Fatalf("channel clear: %v\n%s%s", err, out, errOut)
	}
	out, _, err = f.cli(work, "release", "channel", "list")
	if err != nil || !strings.Contains(out, "no channels") {
		t.Fatalf("channel list after clear = %v %q", err, out)
	}
}

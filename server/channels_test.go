package server_test

// Channels are a mutable alias to an immutable release: the page redirects, the
// tree serves the target's files, and moving the pointer is a maintainer action
// with an audit line.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func channelDoc(t *testing.T, f *fixture, tag, by, description string) string {
	t.Helper()
	ttag, err := mustRepo(t, f).Git().Tag(tag)
	if err != nil || !ttag.Annotated {
		t.Fatalf("tag %s: %v (annotated=%v)", tag, err, ttag.Annotated)
	}
	return fmt.Sprintf("---\nrelease: %s\nrelease_object: %s\nupdated_by: %s\nupdated_at: %s\n---\n%s\n",
		tag, ttag.OID, by, time.Now().UTC().Format(time.RFC3339), description)
}

func TestChannelPageAndTree(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	data := []byte("Package: vole\n")
	attachArtifact(t, f, "v1.0.0", "apt/Packages", data)

	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"channels/stable.md": channelDoc(t, f, "v1.0.0", "keenan", "Recommended for production."),
	}, "channel: stable -> v1.0.0"); err != nil {
		t.Fatal(err)
	}

	code, page := f.get("/" + f.repo + "/channels")
	if code != 200 {
		t.Fatalf("channels page = %d", code)
	}
	for _, want := range []string{"stable", "v1.0.0", "Recommended for production."} {
		if !strings.Contains(page, want) {
			t.Fatalf("channels page does not show %q:\n%s", want, page)
		}
	}

	// The release page carries the channel badge, so the pointer is discoverable
	// from the release it names.
	if code, release := f.get("/" + f.repo + "/releases/v1.0.0"); code != 200 ||
		!strings.Contains(release, "/channels/stable") {
		t.Fatalf("release page = %d, badge missing:\n%s", code, release)
	}

	// The stable page is a redirect to the canonical release page.
	req, _ := http.NewRequest(http.MethodGet, f.http.URL+"/"+f.repo+"/channels/stable", nil)
	resp, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/"+f.repo+"/releases/v1.0.0" {
		t.Fatalf("channel redirect = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}

	// The tree is served from the target release, under the channel name.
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

func TestChannelDanglingTarget(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	raw := fmt.Sprintf("---\nrelease: v9.9.9\nrelease_object: %s\nupdated_by: keenan\nupdated_at: %s\n---\n",
		strings.Repeat("a", 40), time.Now().UTC().Format(time.RFC3339))
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{"channels/stable.md": raw}, "channel: stable -> v9.9.9"); err != nil {
		t.Fatal(err)
	}

	code, page := f.get("/" + f.repo + "/channels")
	if code != 200 || !strings.Contains(page, "dangling") || !strings.Contains(page, "v9.9.9") {
		t.Fatalf("channels page = %d, want a dangling marker:\n%s", code, page)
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
	raw := channelDoc(t, f, "v1.0.0", "carol", "move")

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

	if out, err := pushMetaAs(t, f, priv, map[string]string{"channels/stable.md": raw}, nil, "channel: stable"); err == nil ||
		!strings.Contains(out, "maintain") {
		t.Fatalf("contributor channel move = %v: %s, want a maintain refusal", err, out)
	}

	if _, err := pushMetaAs(t, f, f.addWriter(t), map[string]string{"channels/stable.md": raw}, nil, "channel: stable"); err != nil {
		t.Fatalf("maintainer channel move: %v", err)
	}
	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(audit), "channel.set") || !strings.Contains(string(audit), "stable -> v1.0.0") {
		t.Fatalf("audit log has no channel move:\n%s", audit)
	}
	if code, page := f.get("/" + f.repo + "/channels"); code != 200 || !strings.Contains(page, "v1.0.0") {
		t.Fatalf("channel after move = %d:\n%s", code, page)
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
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	attachArtifact(t, f, "v1.0.0", "apt/Packages", []byte("Package: vole\n"))
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"channels/stable.md": channelDoc(t, f, "v1.0.0", "keenan", ""),
	}, "channel: stable -> v1.0.0"); err != nil {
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
	work := workRepo(t, map[string]string{"readme.md": "cli\n"})
	if _, errs, err := runGit(t, work, "remote", "add", "origin", f.sshURL(f.repo)); err != nil {
		t.Fatalf("remote: %v: %s", err, errs)
	}
	if _, errs, err := f.git(work, "fetch", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("fetch tag: %v: %s", err, errs)
	}

	out, errOut, err := f.cli(work, "release", "channel", "set", "stable", "v1.0.0", "-m", "CLI channel")
	if err != nil {
		t.Fatalf("channel set: %v\n%s%s", err, out, errOut)
	}
	if !strings.Contains(out, "stable -> v1.0.0") {
		t.Fatalf("channel set output = %q", out)
	}
	if code, page := f.get("/" + f.repo + "/channels"); code != 200 || !strings.Contains(page, "CLI channel") {
		t.Fatalf("channels page after CLI set = %d:\n%s", code, page)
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

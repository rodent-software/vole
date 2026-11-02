package server_test

import (
	"bytes"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// cliAs runs the built binary in dir with a chosen key and stdin, so a test can
// ask the instance a question as somebody other than the fixture's owner.
func (f *fixture) cliAs(key, dir, stdin string, args ...string) (string, string, error) {
	f.t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_SSH_COMMAND=ssh -i "+key+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"USER=keenan")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err
}

// secretWorkTree is a checkout whose origin points at the instance, which is all
// the secret verbs need: they ask the server, not the clone.
func (f *fixture) secretWorkTree(t *testing.T) string {
	t.Helper()
	work := workRepo(t, map[string]string{"readme.md": "hello\n"})
	if _, errs, err := f.git(work, "remote", "add", "origin", f.sshURL(f.repo)); err != nil {
		t.Fatalf("add remote: %v\n%s", err, errs)
	}
	return work
}

func TestSecretRoundTripOverTheCLI(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := f.secretWorkTree(t)

	out, errs, err := f.cliAs(f.keyPath, work, "s3cret\n", "secret", "set", f.repo, "DEPLOY_KEY")
	if err != nil {
		t.Fatalf("secret set: %v\n%s", err, errs)
	}
	if want := "saved DEPLOY_KEY v1 for " + f.repo + "\n"; out != want {
		t.Fatalf("set said %q, want %q", out, want)
	}

	// get writes the value and nothing else, with no line ending added: a redirect
	// must produce the bytes that were stored.
	out, errs, err = f.cli(work, "secret", "get", f.repo, "DEPLOY_KEY")
	if err != nil {
		t.Fatalf("secret get: %v\n%s", err, errs)
	}
	if out != "s3cret" {
		t.Fatalf("get = %q, want %q", out, "s3cret")
	}

	out, errs, err = f.cli(work, "secret", "list", f.repo)
	if err != nil {
		t.Fatalf("secret list: %v\n%s", err, errs)
	}
	for _, want := range []string{"DEPLOY_KEY", "v1", "last read"} {
		if !strings.Contains(out, want) {
			t.Fatalf("list has no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "s3cret") {
		t.Fatalf("list shows a value:\n%s", out)
	}

	// Saving the same name again rotates it, and the version says so.
	out, errs, err = f.cliAs(f.keyPath, work, "rotated", "secret", "set", f.repo, "DEPLOY_KEY")
	if err != nil {
		t.Fatalf("second secret set: %v\n%s", err, errs)
	}
	if want := "saved DEPLOY_KEY v2 for " + f.repo + "\n"; out != want {
		t.Fatalf("set said %q, want %q", out, want)
	}
	if out, _, err := f.cli(work, "secret", "get", f.repo, "DEPLOY_KEY"); err != nil || out != "rotated" {
		t.Fatalf("get after rotation = %q, %v", out, err)
	}

	audit, err := os.ReadFile(f.cfg.AuditLog())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"secret.write", "secret.read"} {
		if !strings.Contains(string(audit), want) {
			t.Fatalf("audit log has no %q:\n%s", want, audit)
		}
	}
	if strings.Contains(string(audit), "s3cret") || strings.Contains(string(audit), "rotated") {
		t.Fatalf("audit log holds a value:\n%s", audit)
	}

	out, errs, err = f.cli(work, "secret", "rm", f.repo, "DEPLOY_KEY")
	if err != nil {
		t.Fatalf("secret rm: %v\n%s", err, errs)
	}
	if want := "deleted DEPLOY_KEY from " + f.repo + "\n"; out != want {
		t.Fatalf("rm said %q, want %q", out, want)
	}
	if _, errs, err := f.cli(work, "secret", "get", f.repo, "DEPLOY_KEY"); err == nil {
		t.Fatalf("a deleted secret still reads:\n%s", errs)
	} else if !strings.Contains(errs, "has no secret DEPLOY_KEY") {
		t.Fatalf("get after delete = %s", errs)
	}
}

func TestSecretVerbsNeedTheMaintainerRole(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := f.secretWorkTree(t)

	pub, key := keypair(t, filepath.Join(f.cfg.DataDir, "id_reader"))
	if _, err := f.srv.Identity.Create("robin", pub, "test"); err != nil {
		t.Fatal(err)
	}

	// No ACL entry, so the repository's default role is all this account has.
	if _, errs, err := f.cliAs(key, work, "", "secret", "list", f.repo); err == nil {
		t.Fatalf("an account without maintain read the list:\n%s", errs)
	} else if !strings.Contains(errs, "may not manage secrets") {
		t.Fatalf("refusal = %s", errs)
	}
	if _, errs, err := f.cliAs(key, work, "value", "secret", "set", f.repo, "TOKEN"); err == nil {
		t.Fatalf("an account without maintain wrote a secret:\n%s", errs)
	}
}

func TestSecretsOnTheSettingsPage(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	owner, cookie := f.browserSession(t, f.ownerID)

	// The owner is a repository admin, and an admin is a maintainer, so the
	// section is theirs too.
	resp, body := f.browserGet(t, "/r/"+f.repo+"/settings", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `id="secrets"`) {
		t.Fatalf("settings page has no secrets section: %d\n%s", resp.StatusCode, body)
	}

	value := "-----BEGIN KEY-----\nline two\n-----END KEY-----"
	form := url.Values{
		"csrf":         {owner.CSRF},
		"secret_name":  {"PRIVATE_KEY"},
		"secret_value": {strings.ReplaceAll(value, "\n", "\r\n")},
	}
	resp, body = f.browserPost(t, "/r/"+f.repo+"/settings/secrets", cookie, form)
	if resp.StatusCode != 303 {
		t.Fatalf("save = %d: %s", resp.StatusCode, body)
	}
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "secret_saved=PRIVATE_KEY+v1") {
		t.Fatalf("save redirected to %q", loc)
	}

	resp, body = f.browserGet(t, "/r/"+f.repo+"/settings?secret_saved=PRIVATE_KEY+v1", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("settings after save = %d", resp.StatusCode)
	}
	for _, want := range []string{"Saved PRIVATE_KEY v1.", "PRIVATE_KEY", "v1", "never"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the page has no %q:\n%s", want, body)
		}
	}
	// A value never reaches a page: not the whole of it, and not its distinctive
	// line.
	for _, secret := range []string{"BEGIN KEY", "line two"} {
		if strings.Contains(body, secret) {
			t.Fatalf("the page rendered %q:\n%s", secret, body)
		}
	}

	// The stored value is the textarea's value with its line ends normalised, so a
	// pasted key keeps the bytes a file would have.
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	got, version, err := f.srv.Secrets.Read(m.ID, "PRIVATE_KEY", f.ownerID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if got != value || version != 1 {
		t.Fatalf("stored %q v%d", got, version)
	}

	deleteForm := url.Values{"csrf": {owner.CSRF}, "secret_name": {"PRIVATE_KEY"}}
	resp, body = f.browserPost(t, "/r/"+f.repo+"/settings/secrets/delete", cookie, deleteForm)
	if resp.StatusCode != 303 || !strings.Contains(resp.Header.Get("Location"), "secret_deleted=PRIVATE_KEY") {
		t.Fatalf("delete = %d %q: %s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	if _, _, err := f.srv.Secrets.Read(m.ID, "PRIVATE_KEY", f.ownerID, "test"); err == nil {
		t.Fatal("the value survived the delete")
	}
}

func TestAMaintainerSeesTheSettingsTabForSecrets(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t)
	_, cookie := f.browserSession(t, f.writerID)

	resp, body := f.browserGet(t, "/r/"+f.repo+"/settings", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("a maintainer's settings page = %d\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `id="secrets"`) {
		t.Fatalf("a maintainer cannot see the secrets section:\n%s", body)
	}
	// The parts of the page only an admin owns must not be offered.
	for _, adminOnly := range []string{"Default branch", "Danger zone", `id="access"`} {
		if strings.Contains(body, adminOnly) {
			t.Fatalf("a maintainer was offered %q:\n%s", adminOnly, body)
		}
	}

	// An account with no role in the repository gets no page at all.
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_robin"))
	robin, err := f.srv.Identity.Create("robin", pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	_, robinCookie := f.browserSession(t, robin.Name)
	if resp, _ := f.browserGet(t, "/r/"+f.repo+"/settings", robinCookie); resp.StatusCode != 404 {
		t.Fatalf("a non-maintainer's settings page = %d, want 404", resp.StatusCode)
	}
}

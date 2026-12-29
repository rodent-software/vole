package server_test

import (
	"bytes"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/config"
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
	resp, body := f.browserGet(t, "/"+f.repo+"/settings?tab=secrets", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `id="secrets"`) {
		t.Fatalf("settings page has no secrets section: %d\n%s", resp.StatusCode, body)
	}

	value := "-----BEGIN KEY-----\nline two\n-----END KEY-----"
	form := url.Values{
		"csrf":         {owner.CSRF},
		"secret_name":  {"PRIVATE_KEY"},
		"secret_value": {strings.ReplaceAll(value, "\n", "\r\n")},
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/settings/secrets", cookie, form)
	if resp.StatusCode != 303 {
		t.Fatalf("save = %d: %s", resp.StatusCode, body)
	}
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "secret_saved=PRIVATE_KEY+v1") {
		t.Fatalf("save redirected to %q", loc)
	}

	resp, body = f.browserGet(t, "/"+f.repo+"/settings?tab=secrets&secret_saved=PRIVATE_KEY+v1", cookie)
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
	resp, body = f.browserPost(t, "/"+f.repo+"/settings/secrets/delete", cookie, deleteForm)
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

	resp, body := f.browserGet(t, "/"+f.repo+"/settings", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("a maintainer's settings page = %d\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `id="secrets"`) {
		t.Fatalf("a maintainer cannot see the secrets section:\n%s", body)
	}
	// The parts of the page only an admin owns must not be offered.
	for _, adminOnly := range []string{"Default branch", "Rename repository", "Delete repository", `id="access"`} {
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
	if resp, _ := f.browserGet(t, "/"+f.repo+"/settings", robinCookie); resp.StatusCode != 404 {
		t.Fatalf("a non-maintainer's settings page = %d, want 404", resp.StatusCode)
	}
}

// secretRunFile returns the one fake-runtime record matching pattern, or an empty
// string when the run never passed a secret to Paca.
func secretRunFile(t *testing.T, kind, pattern string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(fakeRuntimeState, kind+"."+pattern))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		return ""
	}
	if len(matches) > 1 {
		t.Fatalf("more than one %s record matched %q: %v", kind, pattern, matches)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

// assertSecretSourcesRemoved checks that every host temp file the fake Paca was
// handed as a --secret source was deleted once Vole's start path finished.
func assertSecretSourcesRemoved(t *testing.T, pattern string) {
	t.Helper()
	data := secretRunFile(t, "secret-sources", pattern)
	if data == "" {
		t.Fatalf("no secret source was recorded for %q", pattern)
	}
	for _, source := range strings.Split(data, "\n") {
		source = strings.TrimSpace(source)
		if source == "" {
			continue
		}
		if _, err := os.Stat(source); !os.IsNotExist(err) {
			t.Fatalf("Vole left its host secret source %s behind (stat: %v)", source, err)
		}
	}
}

func TestAJobReadsTheSecretsItDeclares(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	// A value with a newline in it, because a key is not one line and the file the
	// step sources has to keep the line breaks exact.
	value := "s3cret\nsecond line"
	if _, err := f.srv.Secrets.Set(m.ID, "DEPLOY_TOKEN", value, "test"); err != nil {
		t.Fatal(err)
	}

	work := workRepo(t, workflowFile(`version: 1
jobs:
  deploy:
    image-file: verify
    guest: linux-amd64
    secrets: [DEPLOY_TOKEN, NOT_SET]
    steps:
      - run: printf 'length=%s newlines=%s missing=%s\n' "${#DEPLOY_TOKEN}" "$(printf %s "$DEPLOY_TOKEN" | wc -l | tr -d ' ')" "${NOT_SET-unset}"
      - run: printf 'echoed=%s\n' "$DEPLOY_TOKEN"
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)
	done := f.waitForRun(t, 20*time.Second, func(r *runs.Run) bool {
		return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if done.Status != runs.StatusSuccess {
		code, body := f.get("/" + f.repo + "/runs/" + done.ID + "/log")
		t.Fatalf("run = %s (exit %d), log %d:\n%s", done.Status, done.ExitCode, code, body)
	}
	if len(done.Secrets) != 2 || done.Secrets[0] != "DEPLOY_TOKEN" || done.Secrets[1] != "NOT_SET" {
		t.Fatalf("pinned secrets = %v", done.Secrets)
	}

	code, log := f.get("/" + f.repo + "/runs/" + done.ID + "/log")
	if code != 200 {
		t.Fatalf("log = %d", code)
	}
	for _, want := range []string{
		"length=18 newlines=1 missing=unset",
		"NOT_SET is not set for this repository, so this job runs without it.",
		// The step prints the value on purpose: the log has to show the placeholder,
		// including for the line break inside it.
		"echoed=***",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("the log has no %q:\n%s", want, log)
		}
	}
	// The value reaches the step and not the log, even when the step prints it, and a
	// run record names the version rather than the value.
	if strings.Contains(log, "s3cret") || strings.Contains(log, "second line") {
		t.Fatalf("the log holds a value:\n%s", log)
	}

	rec, err := f.srv.Runs.Attempt(done.ID, 1)
	if err != nil || rec == nil {
		t.Fatalf("attempt: %v", err)
	}
	if len(rec.Secrets) != 1 || rec.Secrets[0].Name != "DEPLOY_TOKEN" || rec.Secrets[0].Version != 1 {
		t.Fatalf("the record names %+v", rec.Secrets)
	}
	// The fake Paca saw the read-only secret mount contract, not a writable file
	// inside a writable share, and Vole removed its host source after create.
	pattern := "*" + strings.ToLower(done.ID) + "*"
	calls := secretRunFile(t, "calls", pattern)
	if !strings.Contains(calls, "vole-secrets=file:") || !strings.Contains(calls, ",target=/tmp/vole-secrets.env") {
		t.Fatalf("the runner did not pass the secret mount to Paca: %q", calls)
	}
	if strings.Contains(calls, value) {
		t.Fatalf("a secret value reached Paca's arguments: %q", calls)
	}
	assertSecretSourcesRemoved(t, pattern)
}

func TestAJobWithoutItsSecretStillRuns(t *testing.T) {
	t.Parallel()
	f := newFixtureWith(t, func(c *config.Config) { c.LeaseSeconds = 5 })
	f.publish(f.repo)

	work := workRepo(t, workflowFile(`version: 1
jobs:
  deploy:
    image-file: verify
    guest: linux-amd64
    secrets: [DEPLOY_TOKEN]
    steps:
      - run: printf 'value=%s\n' "${DEPLOY_TOKEN-unset}"
`))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	f.waitForRun(t, 5*time.Second, func(r *runs.Run) bool { return r.Status == runs.StatusQueued })
	f.runOnce(t)
	done := f.waitForRun(t, 20*time.Second, func(r *runs.Run) bool {
		return r.Status != runs.StatusQueued && r.Status != runs.StatusRunning
	})
	if done.Status != runs.StatusSuccess {
		t.Fatalf("a job with an unset secret did not run: %s", done.Status)
	}
	_, log := f.get("/" + f.repo + "/runs/" + done.ID + "/log")
	if !strings.Contains(log, "value=unset") {
		t.Fatalf("the variable was not left unset:\n%s", log)
	}
	if !strings.Contains(log, "DEPLOY_TOKEN is not set for this repository, so this job runs without it.") {
		t.Fatalf("the log does not say the secret was missing:\n%s", log)
	}
	rec, err := f.srv.Runs.Attempt(done.ID, 1)
	if err != nil || rec == nil {
		t.Fatalf("attempt: %v", err)
	}
	if len(rec.Secrets) != 0 {
		t.Fatalf("the record names secrets it did not run with: %+v", rec.Secrets)
	}
	pattern := "*" + strings.ToLower(done.ID) + "*"
	if calls := secretRunFile(t, "calls", pattern); calls != "" {
		t.Fatalf("a job with no delivered secrets passed --secret to Paca: %q", calls)
	}
	if sources := secretRunFile(t, "secret-sources", pattern); sources != "" {
		t.Fatalf("a job with no delivered secrets staged a host source: %q", sources)
	}
}

// TestLocalWorkflowRunUsesPacaSecretMount is the local-run half of the same
// contract: `vole workflow run` renders the file, passes --secret to Paca and
// deletes its host source as soon as create returns.
func TestLocalWorkflowRunUsesPacaSecretMount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	const value = "local-s3cret"
	if _, err := f.srv.Secrets.Set(m.ID, "DEPLOY_TOKEN", value, "test"); err != nil {
		t.Fatal(err)
	}
	work := f.secretWorkTree(t)
	jobID := fmt.Sprintf("secretlocal%d", time.Now().UnixNano()%1_000_000_000)
	writeLocalWorkflow(t, work, fmt.Sprintf(`version: 1
jobs:
  %s:
    image-file: verify
    guest: linux-amd64
    secrets: [DEPLOY_TOKEN, NOT_SET]
    steps:
      - run: |
          printf 'value=%%s\n' "$DEPLOY_TOKEN" > local.txt
          printf 'printed=%%s\n' "$DEPLOY_TOKEN"
`, jobID))

	cmd := exec.Command(binPath, "workflow", "run", "--dir", work, "--guest", "linux-amd64")
	cmd.Dir = work
	cmd.Env = append(f.ciEnv(), "USER=keenan", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("local workflow run: %v\n%s", err, out)
	}
	text := string(out)
	if !strings.Contains(text, "printed=***") || strings.Contains(text, value) {
		t.Fatalf("local run did not mask the secret:\n%s", text)
	}
	if !strings.Contains(text, "NOT_SET cannot be read") || !strings.Contains(text, "runs without it") {
		t.Fatalf("local run did not report the missing secret:\n%s", text)
	}
	got, err := os.ReadFile(filepath.Join(work, "local.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "value="+value+"\n" {
		t.Fatalf("the step did not read the mounted secret: %q", got)
	}
	pattern := "vole-workflow-run-*-" + jobID
	calls := secretRunFile(t, "calls", pattern)
	if !strings.Contains(calls, "vole-secrets=file:") || !strings.Contains(calls, ",target=/tmp/vole-secrets.env") {
		t.Fatalf("the local run did not pass the secret mount to Paca: %q", calls)
	}
	if strings.Contains(calls, value) {
		t.Fatalf("a secret value reached Paca's arguments: %q", calls)
	}
	assertSecretSourcesRemoved(t, pattern)
}

func TestLocalWorkflowRunRemovesSecretSourceWhenCreateFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	const value = "failed-local-s3cret"
	if _, err := f.srv.Secrets.Set(m.ID, "DEPLOY_TOKEN", value, "test"); err != nil {
		t.Fatal(err)
	}
	work := f.secretWorkTree(t)
	jobID := fmt.Sprintf("secretfail%d", time.Now().UnixNano()%1_000_000_000)
	writeLocalWorkflow(t, work, fmt.Sprintf(`version: 1
jobs:
  %s:
    image-file: verify
    guest: linux-amd64
    secrets: [DEPLOY_TOKEN]
    steps:
      - run: echo should-not-run
`, jobID))
	cmd := exec.Command(binPath, "workflow", "run", "--dir", work, "--guest", "linux-amd64")
	cmd.Dir = work
	cmd.Env = append(f.ciEnv(), "FAKE_PACA_CREATE_EXIT=1", "USER=keenan",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("a failed Paca create was reported as success:\n%s", out)
	}
	if strings.Contains(string(out), value) {
		t.Fatalf("the failure output leaked the secret:\n%s", out)
	}
	assertSecretSourcesRemoved(t, "vole-workflow-run-*-"+jobID)
}

func writeLocalWorkflow(t *testing.T, root, body string) {
	t.Helper()
	imagePath := filepath.Join(root, ".vole", "images", "verify.yaml")
	if err := os.MkdirAll(filepath.Dir(imagePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imagePath, []byte(defaultVerifyImage), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".vole", "workflows", "ci.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

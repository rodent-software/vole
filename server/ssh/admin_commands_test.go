package ssh

import (
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
)

type adminFixture struct {
	dir string
	srv *Server
	ins *forge.Instance
}

func newAdminFixture(t *testing.T) *adminFixture {
	t.Helper()
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	cfg.PublicURL = "https://forge.example"
	if err := identity.Init(cfg.InstanceDB()); err != nil {
		t.Fatal(err)
	}
	ins, err := forge.Open(cfg, binPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ins.Close() })
	if _, _, err := ins.Identity.CreateWithInvite("admin", "setup", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := ins.Identity.SetInstanceRole("admin", access.Admin, "test"); err != nil {
		t.Fatal(err)
	}
	s := &Server{cfg: Config{
		Identity: ins.Identity, Repos: ins.Repos, Instance: ins,
		Runs: ins.Runs, Logs: ins.Logs, LFS: ins.LFS, Channels: ins.Channels,
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		AuditPath: cfg.AuditLog(), PublicURL: cfg.PublicURL,
	}}
	return &adminFixture{dir: cfg.DataDir, srv: s, ins: ins}
}

func (f *adminFixture) run(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	sess := &memorySession{}
	if stdin != "" {
		_, _ = sess.stdin.WriteString(stdin)
	}
	code := f.srv.serveAdmin(sess, args, "admin", "203.0.113.9:2222")
	return code, sess.stdout.String(), sess.stderr.String()
}

func (f *adminFixture) mustRun(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	code, out, errOut := f.run(t, stdin, args...)
	if code != 0 {
		t.Fatalf("admin %v = %d stdout=%q stderr=%q", args, code, out, errOut)
	}
	return out
}

func (f *adminFixture) decodeJSON(t *testing.T, stdin string, args ...string) (int, map[string]any) {
	t.Helper()
	code, out, _ := f.run(t, stdin, append([]string{"--json"}, args...)...)
	var response map[string]any
	if err := json.Unmarshal([]byte(out), &response); err != nil {
		t.Fatalf("decode admin JSON %v: %v (%q)", args, err, out)
	}
	return code, response
}

func TestAdminServeAuthorizationAndErrors(t *testing.T) {
	f := newAdminFixture(t)
	// A non-admin is refused.
	sess := &memorySession{}
	if code := f.srv.serveAdmin(sess, []string{"account", "list"}, "nobody", "remote"); code != 1 || !strings.Contains(sess.stderr.String(), "permission_denied") == false {
		// The non-JSON error starts with "vole: instance admin required".
		if code != 1 || !strings.Contains(sess.stderr.String(), "instance admin required") {
			t.Fatalf("non-admin code=%d stderr=%q", code, sess.stderr.String())
		}
	}
	// JSON refusal carries the error code.
	code, response := f.decodeJSON(t, "", "account", "list")
	if code != 0 || response["ok"] != true {
		t.Fatalf("admin JSON list = %d %v", code, response)
	}
	code, _, errOut := f.run(t, "", "account")
	if code != 129 || !strings.Contains(errOut, "usage: vole-admin") {
		t.Fatalf("missing action code=%d stderr=%q", code, errOut)
	}
	code, _, errOut = f.run(t, "", "nope", "list")
	if code != 129 || !strings.Contains(errOut, "unknown admin resource") {
		t.Fatalf("unknown resource code=%d stderr=%q", code, errOut)
	}
	// Without an instance the API is unavailable.
	instance := f.srv.cfg.Instance
	f.srv.cfg.Instance = nil
	sess = &memorySession{}
	if code := f.srv.serveAdmin(sess, []string{"--json", "account", "list"}, "admin", "remote"); code != 1 || !strings.Contains(sess.stdout.String(), `"unavailable"`) {
		f.srv.cfg.Instance = instance
		t.Fatalf("no-instance code=%d stdout=%q", code, sess.stdout.String())
	}
	f.srv.cfg.Instance = instance
	// A non-admin JSON refusal includes permission_denied.
	sess = &memorySession{}
	if code := f.srv.serveAdmin(sess, []string{"--json", "account", "list"}, "nobody", "remote"); code != 1 || !strings.Contains(sess.stdout.String(), `"permission_denied"`) {
		t.Fatalf("non-admin JSON code=%d stdout=%q", code, sess.stdout.String())
	}
	// An unwritable audit log refuses the command in both output modes.
	auditPath := f.srv.cfg.AuditPath
	f.srv.cfg.AuditPath = f.dir // a directory, so opening the log fails
	sess = &memorySession{}
	if code := f.srv.serveAdmin(sess, []string{"account", "list"}, "admin", "remote"); code != 1 || !strings.Contains(sess.stderr.String(), "audit log could not be written") {
		f.srv.cfg.AuditPath = auditPath
		t.Fatalf("bad audit code=%d stderr=%q", code, sess.stderr.String())
	}
	sess = &memorySession{}
	if code := f.srv.serveAdmin(sess, []string{"--json", "account", "list"}, "admin", "remote"); code != 1 || !strings.Contains(sess.stdout.String(), `"audit_unavailable"`) {
		f.srv.cfg.AuditPath = auditPath
		t.Fatalf("bad audit JSON code=%d stdout=%q", code, sess.stdout.String())
	}
	f.srv.cfg.AuditPath = auditPath
}

func TestAdminAccountCommands(t *testing.T) {
	f := newAdminFixture(t)
	out := f.mustRun(t, "", "account", "list")
	if !strings.Contains(out, "admin") {
		t.Fatalf("account list = %q", out)
	}
	out = f.mustRun(t, "", "account", "list")
	_ = out
	out = f.mustRun(t, "", "account", "show", "admin")
	if !strings.Contains(out, "name:    admin") || !strings.Contains(out, "admin:   true") {
		t.Fatalf("account show = %q", out)
	}
	_, response := f.decodeJSON(t, "", "account", "show", "admin")
	if response["ok"] != true {
		t.Fatalf("account show JSON = %v", response)
	}
	if code, _, _ := f.run(t, "", "account", "show"); code != 129 {
		t.Fatalf("account show missing name = %d", code)
	}
	if code, _, _ := f.run(t, "", "account", "show", "missing"); code != 1 {
		t.Fatalf("account show missing account = %d", code)
	}

	// Create by invite (no-key) and by key, bot, and their validation paths.
	out = f.mustRun(t, "", "account", "create", "--no-key", "--role", "reader", "alice")
	if !strings.Contains(out, "alice") || !strings.Contains(out, "enrollment:") {
		t.Fatalf("create invite = %q", out)
	}
	_, pub := keypair(t, filepath.Join(f.dir, "bob-key"))
	out = f.mustRun(t, pub+"\n", "account", "create", "--role", "contributor", "bob")
	if !strings.Contains(out, "bob") {
		t.Fatalf("create key = %q", out)
	}
	_, botPub := keypair(t, filepath.Join(f.dir, "bot-key"))
	out = f.mustRun(t, botPub+"\n", "account", "create", "--bot", "--role", "runner", "bot1")
	if !strings.Contains(out, "bot1") {
		t.Fatalf("create bot = %q", out)
	}
	for _, bad := range []struct {
		args  []string
		stdin string
		code  int
	}{
		{[]string{"account", "create"}, "", 129},
		{[]string{"account", "create", "--role", "bad", "x"}, "", 1},
		{[]string{"account", "create", "--bot", "--no-key", "x"}, "", 129},
		{[]string{"account", "create", "--no-key", "alice"}, "", 1},
		{[]string{"account", "create", "--no-key", "--role", "bad", "carol"}, "", 1},
		{[]string{"account", "create", "emptykey"}, "", 1},
		{[]string{"account", "create", "--role"}, "", 129},
	} {
		code, _, out := f.run(t, bad.stdin, bad.args...)
		if code != bad.code {
			t.Errorf("account %v = %d, want %d: %s", bad.args, code, bad.code, out)
		}
	}
	// Role, invite, credentials, sessions, revoke-sessions, add/rm key, admin flags.
	out = f.mustRun(t, "", "account", "role", "alice", "admin")
	if !strings.Contains(out, "alice: admin") {
		t.Fatalf("account role = %q", out)
	}
	for _, bad := range [][]string{
		{"account", "role", "alice"},
		{"account", "role", "alice", "bad"},
		{"account", "role", "missing", "reader"},
	} {
		if code, _, _ := f.run(t, "", bad...); code == 0 {
			t.Errorf("account role %v succeeded", bad)
		}
	}
	out = f.mustRun(t, "", "account", "invite", "alice")
	if !strings.Contains(out, "enrollment:") {
		t.Fatalf("account invite = %q", out)
	}
	if code, _, _ := f.run(t, "", "account", "invite"); code != 129 {
		t.Fatal("invite without name did not fail usage")
	}
	if code, _, _ := f.run(t, "", "account", "invite", "missing"); code == 0 {
		t.Fatal("invite for missing account succeeded")
	}
	out = f.mustRun(t, "", "account", "credentials", "alice")
	if !strings.Contains(out, "no passkeys") {
		t.Fatalf("account credentials = %q", out)
	}
	if code, _, _ := f.run(t, "", "account", "credentials"); code != 129 {
		t.Fatal("credentials without name did not fail usage")
	}
	if code, _, _ := f.run(t, "", "account", "rm-credential", "alice"); code != 129 {
		t.Fatalf("rm-credential usage = %d", code)
	}
	if code, _, _ := f.run(t, "", "account", "rm-credential", "alice", "bad"); code == 0 {
		t.Fatal("rm-credential bad id succeeded")
	}
	out = f.mustRun(t, "", "account", "sessions", "alice")
	if !strings.Contains(out, "no sessions for alice") {
		t.Fatalf("account sessions = %q", out)
	}
	if code, _, _ := f.run(t, "", "account", "sessions"); code != 129 {
		t.Fatal("sessions usage did not fail")
	}
	if code, _, _ := f.run(t, "", "account", "sessions", "missing"); code == 0 {
		t.Fatal("sessions missing account succeeded")
	}
	out = f.mustRun(t, "", "account", "revoke-sessions", "alice")
	if !strings.Contains(out, "revoked 0 session(s) for alice") {
		t.Fatalf("revoke-sessions = %q", out)
	}
	out = f.mustRun(t, "", "account", "revoke-sessions", "--all")
	if !strings.Contains(out, "revoked 0 session(s)") {
		t.Fatalf("revoke-sessions all = %q", out)
	}
	for _, bad := range [][]string{
		{"account", "revoke-sessions"},
		{"account", "revoke-sessions", "--all", "extra"},
		{"account", "revoke-sessions", "missing"},
	} {
		if code, _, _ := f.run(t, "", bad...); code == 0 {
			t.Errorf("revoke-sessions %v succeeded", bad)
		}
	}

	// Add and remove a key.
	key, pub2 := keypair(t, filepath.Join(f.dir, "alice-key"))
	_ = key
	out = f.mustRun(t, pub2+"\n", "account", "add-key", "alice")
	if !strings.Contains(out, "added key") || !strings.Contains(out, "alice") {
		t.Fatalf("add-key = %q", out)
	}
	if code, _, _ := f.run(t, "", "account", "add-key", "alice"); code == 0 {
		t.Fatal("add-key empty stdin succeeded")
	}
	if code, _, _ := f.run(t, "", "account", "add-key"); code != 129 {
		t.Fatal("add-key usage did not fail")
	}
	alice, _ := f.ins.Identity.Find("alice")
	if len(alice.Keys) != 1 {
		t.Fatalf("alice keys = %+v", alice.Keys)
	}
	fp := alice.Keys[0].Fingerprint
	out = f.mustRun(t, "", "account", "rm-key", "alice", fp)
	if !strings.Contains(out, "revoked "+fp) {
		t.Fatalf("rm-key = %q", out)
	}
	for _, bad := range [][]string{
		{"account", "rm-key", "alice"},
		{"account", "rm-key", "missing", "fp"},
	} {
		if code, _, _ := f.run(t, "", bad...); code == 0 {
			t.Errorf("rm-key %v succeeded", bad)
		}
	}
	// Grant/revoke admin and retire.
	out = f.mustRun(t, "", "account", "grant-admin", "bob")
	if !strings.Contains(out, "granted instance admin to bob") {
		t.Fatalf("grant-admin = %q", out)
	}
	out = f.mustRun(t, "", "account", "revoke-admin", "bob")
	if !strings.Contains(out, "revoked instance admin from bob") {
		t.Fatalf("revoke-admin = %q", out)
	}
	if code, _, _ := f.run(t, "", "account", "grant-admin"); code != 129 {
		t.Fatal("grant-admin usage did not fail")
	}
	out = f.mustRun(t, "", "account", "retire", "bob")
	if !strings.Contains(out, "retired bob") {
		t.Fatalf("retire = %q", out)
	}
	out = f.mustRun(t, "", "account", "list")
	if strings.Contains(out, "bob") || !strings.Contains(out, "admin") {
		t.Fatalf("account list showed a retired account: %q", out)
	}
	out = f.mustRun(t, "", "account", "list", "--all")
	if !strings.Contains(out, "bob") || !strings.Contains(out, "retired") {
		t.Fatalf("account list --all did not include retired accounts: %q", out)
	}
	for _, bad := range [][]string{
		{"account", "retire"},
		{"account", "retire", "missing"},
		{"account", "rename", "alice", "x"},
		{"account", "list", "extra"},
		{"account", "backup"},
		{"account", "bogus"},
	} {
		if code, _, _ := f.run(t, "", bad...); code == 0 {
			t.Errorf("account %v succeeded", bad)
		}
	}
	out = f.mustRun(t, "", "user", "list")
	if !strings.Contains(out, "admin") {
		t.Fatalf("user alias = %q", out)
	}
	// The JSON success path for a render-less response.
	_, response = f.decodeJSON(t, "", "account", "role", "alice", "reader")
	if response["ok"] != true {
		t.Fatalf("account role JSON = %v", response)
	}
}

func TestAdminAccountListEmptyAndAllRetiredInstance(t *testing.T) {
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DataDir = t.TempDir()
	if err := identity.Init(cfg.InstanceDB()); err != nil {
		t.Fatal(err)
	}
	ident, err := identity.Open(cfg.InstanceDB())
	if err != nil {
		t.Fatal(err)
	}
	ident.AuditPath = cfg.AuditLog()
	t.Cleanup(func() { ident.Close() })
	s := &Server{cfg: Config{Identity: ident}}

	renderList := func(args ...string) string {
		t.Helper()
		_, render, err := s.adminAccount("list", args, "admin", strings.NewReader(""))
		if err != nil {
			t.Fatalf("account list %v: %v", args, err)
		}
		var out, errOut strings.Builder
		render(&out, &errOut)
		return out.String()
	}

	if got := strings.TrimSpace(renderList()); got != "no accounts" {
		t.Fatalf("empty account list = %q", got)
	}
	if got := strings.TrimSpace(renderList("--all")); got != "no accounts" {
		t.Fatalf("empty account list --all = %q", got)
	}
	if _, _, err := ident.CreateWithInvite("alice", "setup", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := ident.Retire("alice", "operator"); err != nil {
		t.Fatal(err)
	}
	if got := renderList(); !strings.Contains(got, "no active accounts") {
		t.Fatalf("all-retired account list = %q", got)
	}
	if got := renderList("--all"); !strings.Contains(got, "alice") || !strings.Contains(got, "retired") {
		t.Fatalf("all-retired account list --all = %q", got)
	}
}

func TestAdminRepoAndACLCommands(t *testing.T) {
	f := newAdminFixture(t)
	f.mustRun(t, "", "account", "create", "--no-key", "alice")
	if out := f.mustRun(t, "", "repo", "list"); !strings.Contains(out, "no repositories") {
		t.Fatalf("empty repo list = %q", out)
	}
	out := f.mustRun(t, "", "repo", "create", "pub", "--description", "Public demo", "--visibility", "public")
	if !strings.Contains(out, "created pub") {
		t.Fatalf("repo create public = %q", out)
	}
	out = f.mustRun(t, "", "repo", "create", "priv")
	if !strings.Contains(out, "created priv") {
		t.Fatalf("repo create private = %q", out)
	}
	out = f.mustRun(t, "", "repo", "list")
	if !strings.Contains(out, "pub") || !strings.Contains(out, "priv") {
		t.Fatalf("repo list = %q", out)
	}
	out = f.mustRun(t, "", "repo", "show", "pub")
	if !strings.Contains(out, "visibility:     public") {
		t.Fatalf("repo show pub = %q", out)
	}
	out = f.mustRun(t, "", "repo", "show", "priv")
	if !strings.Contains(out, "visibility:     private") {
		t.Fatalf("repo show priv = %q", out)
	}
	out = f.mustRun(t, "", "repo", "edit", "priv", "--description", "changed", "--visibility", "public")
	if !strings.Contains(out, "updated priv") {
		t.Fatalf("repo edit = %q", out)
	}
	for _, bad := range [][]string{
		{"repo", "create"},
		{"repo", "create", "x", "--visibility", "bogus"},
		{"repo", "create", "pub"},
		{"repo", "show"},
		{"repo", "show", "missing"},
		{"repo", "edit"},
		{"repo", "edit", "priv"},
		{"repo", "edit", "priv", "--visibility", "bogus"},
		{"repo", "rename", "pub"},
		{"repo", "rename", "pub", "priv"},
		{"repo", "delete"},
		{"repo", "delete", "missing"},
		{"repo", "bogus"},
	} {
		if code, _, _ := f.run(t, "", bad...); code == 0 {
			t.Errorf("repo %v succeeded", bad)
		}
	}
	out = f.mustRun(t, "", "repo", "rename", "priv", "renamed")
	if !strings.Contains(out, "renamed priv -> renamed") {
		t.Fatalf("repo rename = %q", out)
	}
	out = f.mustRun(t, "", "repo", "delete", "renamed")
	if !strings.Contains(out, "deleted renamed") {
		t.Fatalf("repo delete = %q", out)
	}
	// ACL show / writes / protection.
	out = f.mustRun(t, "", "acl", "show", "pub")
	if !strings.Contains(out, "repo:    pub (public)") || !strings.Contains(out, "checks: required") {
		t.Fatalf("acl show = %q", out)
	}
	out = f.mustRun(t, "", "acl", "set-role", "pub", "alice", "runner")
	if !strings.Contains(out, "alice") || !strings.Contains(out, "runner alice") {
		t.Fatalf("acl set-role = %q", out)
	}
	out = f.mustRun(t, "", "acl", "set-default-role", "pub", "read")
	if !strings.Contains(out, "(public)") {
		t.Fatalf("acl set-default-role = %q", out)
	}
	out = f.mustRun(t, "", "acl", "set-approvals", "pub", "2")
	if !strings.Contains(out, "approvals: 2 required") {
		t.Fatalf("acl set-approvals = %q", out)
	}
	out = f.mustRun(t, "", "acl", "checks", "disable", "pub")
	if !strings.Contains(out, "checks: not required") {
		t.Fatalf("acl checks disable = %q", out)
	}
	out = f.mustRun(t, "", "acl", "checks", "enable", "pub")
	if !strings.Contains(out, "checks: required") {
		t.Fatalf("acl checks enable = %q", out)
	}
	out = f.mustRun(t, "", "acl", "require-review-threads", "disable", "pub")
	if !strings.Contains(out, "open threads do not block merging") {
		t.Fatalf("acl require-review-threads disable = %q", out)
	}
	out = f.mustRun(t, "", "acl", "require-review-threads", "enable", "pub")
	if !strings.Contains(out, "required to be resolved before merging") {
		t.Fatalf("acl require-review-threads enable = %q", out)
	}
	out = f.mustRun(t, "", "acl", "require-issues", "enable", "pub")
	if !strings.Contains(out, "linked issues: required for new change requests") {
		t.Fatalf("acl require-issues enable = %q", out)
	}
	out = f.mustRun(t, "", "acl", "require-issues", "disable", "pub")
	if !strings.Contains(out, "linked issues: optional for new change requests") {
		t.Fatalf("acl require-issues disable = %q", out)
	}
	out = f.mustRun(t, "", "acl", "show", "pub")
	if !strings.Contains(out, "linked issues: optional for new change requests") ||
		!strings.Contains(out, "requested changes: required to be resolved before merging") {
		t.Fatalf("remote acl show text = %q", out)
	}
	if out := f.mustRun(t, "", "acl", "protect", "list", "pub"); !strings.Contains(out, "protected: none") {
		t.Fatalf("acl protect list = %q", out)
	}
	out = f.mustRun(t, "", "acl", "protect", "add", "pub", "refs/heads/main")
	if !strings.Contains(out, "refs/heads/main") {
		t.Fatalf("acl protect add = %q", out)
	}
	if out := f.mustRun(t, "", "acl", "protect", "add", "pub", "refs/heads/main"); !strings.Contains(out, "refs/heads/main") {
		t.Fatalf("acl protect add duplicate = %q", out)
	}
	out = f.mustRun(t, "", "acl", "protect", "remove", "pub", "refs/heads/main")
	if strings.Contains(out, "protected:") || strings.Contains(out, "refs/heads/main") {
		t.Fatalf("acl protect remove = %q", out)
	}
	out = f.mustRun(t, "", "acl", "protect", "set", "pub", "refs/heads/main", "refs/heads/release/*")
	if !strings.Contains(out, "refs/heads/release/*") {
		t.Fatalf("acl protect set = %q", out)
	}
	out = f.mustRun(t, "", "acl", "protect", "clear", "pub")
	if strings.Contains(out, "protected:") || strings.Contains(out, "refs/heads/release") {
		t.Fatalf("acl protect clear = %q", out)
	}
	for _, bad := range [][]string{
		{"acl"},
		{"acl", "show"},
		{"acl", "show", "missing"},
		{"acl", "set-role", "pub", "alice"},
		{"acl", "set-role", "pub", "alice", "bogus"},
		{"acl", "set-role", "pub", "missing", "reader"},
		{"acl", "set-default-role", "pub"},
		{"acl", "set-default-role", "pub", "bogus"},
		{"acl", "set-approvals", "pub"},
		{"acl", "set-approvals", "pub", "bad"},
		{"acl", "set-approvals", "pub", "-1"},
		{"acl", "checks", "pub"},
		{"acl", "checks", "bogus", "pub"},
		{"acl", "require-review-threads", "pub"},
		{"acl", "require-review-threads", "bogus", "pub"},
		{"acl", "require-issues", "pub"},
		{"acl", "require-issues", "bogus", "pub"},
		{"acl", "protect"},
		{"acl", "protect", "list"},
		{"acl", "protect", "list", "pub", "extra"},
		{"acl", "protect", "add", "pub"},
		{"acl", "protect", "add", "pub", "bad pattern"},
		{"acl", "protect", "remove", "pub", "refs/heads/missing"},
		{"acl", "protect", "clear", "pub", "extra"},
		{"acl", "protect", "bogus", "pub"},
		{"acl", "bogus", "pub"},
	} {
		if code, _, _ := f.run(t, "", bad...); code == 0 {
			t.Errorf("acl %v succeeded", bad)
		}
	}
	// JSON ACL output.
	_, response := f.decodeJSON(t, "", "acl", "show", "pub")
	if response["ok"] != true {
		t.Fatalf("acl show JSON = %v", response)
	}
}

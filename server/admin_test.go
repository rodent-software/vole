package server_test

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/forge/access"
)

// adminSSH runs one `vole-admin` command over the SSH listener and returns
// stdout, stderr, and the exit error.
func (f *fixture) adminSSH(key string, stdin []byte, args ...string) (string, string, error) {
	f.t.Helper()
	host, port, err := net.SplitHostPort(f.sshAddr)
	if err != nil {
		f.t.Fatal(err)
	}
	argv := []string{
		"-i", key,
		"-o", "IdentitiesOnly=yes",
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "LogLevel=ERROR",
		"-p", port,
		"git@" + host,
		"vole-admin",
	}
	argv = append(argv, args...)
	cmd := exec.Command("ssh", argv...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return out.String(), errOut.String(), err
}

func TestRemoteAdminRequiresInstanceAdmin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	out, errOut, err := f.adminSSH(f.keyPath, nil, "account", "list")
	if err == nil {
		t.Fatalf("non-admin used the admin API: %s%s", out, errOut)
	}
	if !strings.Contains(strings.ToLower(out+errOut), "instance admin required") {
		t.Fatalf("refusal did not explain the requirement:\nstdout: %s\nstderr: %s", out, errOut)
	}
}

func TestRemoteAdminManagesAccountsAndRepos(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin("keenan", true, "test"); err != nil {
		t.Fatal(err)
	}

	out, errOut, err := f.adminSSH(f.keyPath, nil, "account", "create", "alice")
	if err == nil {
		t.Fatalf("account create without a key or --no-key succeeded: %s%s", out, errOut)
	}

	// --no-key is the explicit passkey-only path; it must not wait for stdin.
	out, errOut, err = f.adminSSH(f.keyPath, nil, "account", "create", "bob", "--no-key")
	if err != nil {
		t.Fatalf("account create --no-key: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if a, err := f.srv.Identity.Find("bob"); err != nil || len(a.Keys) != 0 {
		t.Fatalf("passkey-only account has keys: %+v, %v", a, err)
	}
	if !strings.Contains(out, "enrollment") {
		t.Fatalf("account create --no-key did not print an enrollment link: %s", out)
	}
	out, errOut, err = f.adminSSH(f.keyPath, nil, "account", "role", "bob", "contribute")
	if err != nil {
		t.Fatalf("account role: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if a, err := f.srv.Identity.Find("bob"); err != nil || a.Role != access.Contribute {
		t.Fatalf("remote role did not land: %+v, %v", a, err)
	}

	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_alice"))
	out, errOut, err = f.adminSSH(f.keyPath, []byte(pub), "account", "create", "alice")
	if err != nil {
		t.Fatalf("account create: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "alice") {
		t.Fatalf("account create did not name alice: %s", out)
	}
	if a, err := f.srv.Identity.Find("alice"); err != nil || len(a.Keys) != 1 {
		t.Fatalf("account create did not attach the key: %+v, %v", a, err)
	}

	second, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_alice_second"))
	out, errOut, err = f.adminSSH(f.keyPath, []byte(second), "account", "add-key", "alice")
	if err != nil {
		t.Fatalf("account add-key: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "added key") {
		t.Fatalf("add-key output = %q", out)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "--json", "account", "list")
	if err != nil {
		t.Fatalf("account list --json: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	var listed struct {
		OK   bool `json:"ok"`
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatalf("account list --json is not JSON: %v\n%s", err, out)
	}
	found := false
	for _, u := range listed.Data {
		if u.Name == "alice" {
			found = true
		}
	}
	if !listed.OK || !found {
		t.Fatalf("account list did not include alice: %s", out)
	}

	// Older clients still send the historical resource spelling.
	out, errOut, err = f.adminSSH(f.keyPath, nil, "user", "list")
	if err != nil || !strings.Contains(out, "alice") {
		t.Fatalf("legacy user list: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "repo", "create", "remote-demo")
	if err != nil {
		t.Fatalf("repo create: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "private") {
		t.Fatalf("repo create did not report visibility: %s", out)
	}
	m, err := f.srv.Repos.Open("remote-demo")
	if err != nil {
		t.Fatalf("repository was not created: %v", err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "none" || len(a.Entries) != 0 {
		t.Fatalf("a new repository carries access rules: %+v", a)
	}

	if _, _, err := f.adminSSH(f.keyPath, nil, "repo", "create", "owned", "--owner", "alice"); err == nil {
		t.Fatal("repo create still accepts --owner")
	}
	if _, _, err := f.adminSSH(f.keyPath, nil, "repo", "create", "bad", "--visibility", "internal"); err == nil {
		t.Fatal("repo create accepted an unknown visibility")
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "repo", "create", "remote-public", "--visibility", "public")
	if err != nil {
		t.Fatalf("public repo create: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	public, err := f.srv.Repos.Open("remote-public")
	if err != nil {
		t.Fatal(err)
	}
	publicACL, err := public.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if !publicACL.Can("", access.Read) || len(publicACL.Entries) != 0 {
		t.Fatalf("public repository rules = %+v", publicACL)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "acl", "set-default-role", "remote-demo", "read")
	if err != nil {
		t.Fatalf("acl set-default-role: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	for _, args := range [][]string{
		{"acl", "set-role", "remote-demo", "bob", "runner"},
		{"acl", "set-approvals", "remote-demo", "2"},
		{"acl", "checks", "disable", "remote-demo"},
		{"acl", "require-review-threads", "disable", "remote-demo"},
		{"acl", "protect", "add", "remote-demo", "refs/heads/main"},
	} {
		if out, errOut, err = f.adminSSH(f.keyPath, nil, args...); err != nil {
			t.Fatalf("%v: %v\nstdout: %s\nstderr: %s", args, err, out, errOut)
		}
	}
	m, err = f.srv.Repos.Open("remote-demo")
	if err != nil {
		t.Fatal(err)
	}
	a, err = m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "reader" {
		t.Fatalf("default role = %q, want reader", a.Default)
	}
	if a.Entries["bob"] != "runner" {
		t.Fatalf("bob role = %q, want runner", a.Entries["bob"])
	}
	if got := a.RequiredApprovals(); got != 2 {
		t.Fatalf("approvals required = %d, want 2", got)
	}
	if a.RequiresChecks() {
		t.Fatal("checks disable left checks required")
	}
	if a.RequiresResolvedFindings() {
		t.Fatal("require-review-threads disable left the gate enabled")
	}
	if got := strings.Join(a.Protected, ","); got != "refs/heads/main" {
		t.Fatalf("protected = %q", got)
	}

	// The remote surface applies the same rule as the local one: a pattern the
	// hook can never match is refused and nothing is stored.
	out, errOut, err = f.adminSSH(f.keyPath, nil, "acl", "protect", "add", "remote-demo", "refs/head/main")
	if err == nil {
		t.Fatalf("the remote admin stored a pattern that cannot match:\n%s", out)
	}
	if !strings.Contains(errOut, "refs/heads/main") {
		t.Fatalf("the remote refusal does not name the fix:\n%s", errOut)
	}
	if fresh, err := f.srv.Repos.Open("remote-demo"); err != nil {
		t.Fatal(err)
	} else if acl, err := fresh.ACL(); err != nil {
		t.Fatal(err)
	} else if got := strings.Join(acl.Protected, ","); got != "refs/heads/main" {
		t.Fatalf("the remote refusal changed the list: %q", got)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "repo", "rename", "remote-demo", "renamed-demo")
	if err != nil {
		t.Fatalf("repo rename: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if _, err := f.srv.Repos.Open("renamed-demo"); err != nil {
		t.Fatalf("renamed repository is missing: %v", err)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "repo", "delete", "renamed-demo")
	if err != nil {
		t.Fatalf("repo delete: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if _, err := f.srv.Repos.Open("renamed-demo"); err == nil {
		t.Fatal("deleted repository still exists")
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "account", "retire", "alice")
	if err != nil {
		t.Fatalf("account retire: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if a, err := f.srv.Identity.Find("alice"); err == nil && a.Active() {
		t.Fatal("retired account is still active")
	}
	out, errOut, err = f.adminSSH(f.keyPath, nil, "account", "list")
	if err != nil {
		t.Fatalf("account list: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if strings.Contains(out, "alice") {
		t.Fatalf("account list showed the retired account: %s", out)
	}
	out, errOut, err = f.adminSSH(f.keyPath, nil, "account", "list", "--all")
	if err != nil {
		t.Fatalf("account list --all: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "alice") || !strings.Contains(out, "retired") {
		t.Fatalf("account list --all did not include retired accounts: %s", out)
	}
}

func TestRemoteAdminManagesPathRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin("keenan", true, "test"); err != nil {
		t.Fatal(err)
	}
	out, errOut, err := f.adminSSH(f.keyPath, nil, "acl", "path", "add", "demo", `"config/** approvals=2 role=maintainer human"`)
	if err != nil {
		t.Fatalf("path add: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "config/** approvals=2 role=maintainer human") {
		t.Fatalf("path add output = %q", out)
	}
	out, errOut, err = f.adminSSH(f.keyPath, nil, "acl", "path", "list", "demo")
	if err != nil || !strings.Contains(out, "config/** approvals=2 role=maintainer human") {
		t.Fatalf("path list = %q, %v, %s", out, err, errOut)
	}
	out, errOut, err = f.adminSSH(f.keyPath, nil, "--json", "acl", "show", "demo")
	if err != nil {
		t.Fatalf("acl show JSON: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	var shown struct {
		OK   bool `json:"ok"`
		Data struct {
			PathRules []access.PathRule `json:"path_rules"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &shown); err != nil || !shown.OK {
		t.Fatalf("acl show JSON = %q, %v", out, err)
	}
	if len(shown.Data.PathRules) != 1 || shown.Data.PathRules[0].Pattern != "config/**" ||
		shown.Data.PathRules[0].Approvals != 2 || !shown.Data.PathRules[0].RequireHuman {
		t.Fatalf("shown path rules = %+v", shown.Data.PathRules)
	}

	// A rejected rule is not stored.
	if out, errOut, err = f.adminSSH(f.keyPath, nil, "acl", "path", "add", "demo", `"config/** approvals=1 approvers=alice"`); err == nil {
		t.Fatalf("invalid path rule was accepted: %s%s", out, errOut)
	}
	if out, errOut, err = f.adminSSH(f.keyPath, nil, "acl", "path", "set", "demo", `"release/** approvals=1"`, "/absolute"); err == nil {
		t.Fatalf("invalid path rule set was accepted: %s%s", out, errOut)
	}
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if len(acl.PathRules) != 1 || acl.PathRules[0].Pattern != "config/**" {
		t.Fatalf("rejected edits changed path rules = %+v", acl.PathRules)
	}
	if out, errOut, err = f.adminSSH(f.keyPath, nil, "acl", "path", "remove", "demo", "config/**"); err != nil {
		t.Fatalf("path remove: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if out, errOut, err = f.adminSSH(f.keyPath, nil, "acl", "path", "clear", "demo"); err != nil || !strings.Contains(out, "path rules: none") {
		t.Fatalf("path clear = %q, %v, %s", out, err, errOut)
	}
}

func TestRemoteAdminEditsRepoSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin("keenan", true, "test"); err != nil {
		t.Fatal(err)
	}
	work := workRepo(t, map[string]string{"readme.md": "hello\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main", "main:refs/heads/trunk"); err != nil {
		t.Fatalf("seed push: %v\n%s", err, errs)
	}

	out, errOut, err := f.adminSSH(f.keyPath, nil,
		"repo", "edit", "demo", "--description=remote-edited", "--default-branch=trunk", "--visibility=public")
	if err != nil {
		t.Fatalf("repo edit: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "updated demo") {
		t.Fatalf("repo edit output = %q", out)
	}
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "remote-edited" || m.DefaultBranch != "trunk" || m.Git().Symref() != "trunk" || !acl.Can("", access.Read) {
		t.Fatalf("edit did not land: desc=%q branch=%q HEAD=%q default=%q", m.Description, m.DefaultBranch, m.Git().Symref(), acl.Default)
	}
	entry, err := f.srv.Index.Get(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Description != "remote-edited" || entry.DefaultBranch != "trunk" || entry.ACLDefault != "reader" {
		t.Fatalf("index entry = %+v", entry)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "--json", "repo", "edit", "demo", "--description=json-edited")
	if err != nil {
		t.Fatalf("json repo edit: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	var edited struct {
		OK   bool `json:"ok"`
		Data struct {
			Description   string `json:"description"`
			DefaultBranch string `json:"default_branch"`
			Visibility    string `json:"visibility"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &edited); err != nil || !edited.OK {
		t.Fatalf("json repo edit response = %q, %v", out, err)
	}
	if edited.Data.Description != "json-edited" || edited.Data.DefaultBranch != "trunk" || edited.Data.Visibility != "public" {
		t.Fatalf("json repo edit data = %+v", edited.Data)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "repo", "edit", "demo", "--description=")
	if err != nil {
		t.Fatalf("clear description: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	m, err = f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "" || m.DefaultBranch != "trunk" {
		t.Fatalf("clear description changed other fields: desc=%q branch=%q", m.Description, m.DefaultBranch)
	}

	for _, args := range [][]string{
		{"repo", "edit", "demo"},
		{"repo", "edit", "demo", "--visibility", "internal"},
		{"repo", "edit", "demo", "--default-branch", "vole"},
		{"repo", "edit", "demo", "--description", strings.Repeat("a", 501)},
	} {
		if out, errOut, err := f.adminSSH(f.keyPath, nil, args...); err == nil {
			t.Fatalf("%v succeeded: %s%s", args, out, errOut)
		}
	}
	m, err = f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "" || m.DefaultBranch != "trunk" {
		t.Fatalf("refused edits changed the repository: desc=%q branch=%q", m.Description, m.DefaultBranch)
	}
}

// A runner's account is a bot. The admin API creates one the same way the local
// CLI does: --bot with a public key. The keyless form is refused because the
// enrollment link a keyless account would get is a secret a bot cannot use.
func TestRemoteAdminCreatesBots(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin("keenan", true, "test"); err != nil {
		t.Fatal(err)
	}

	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_ci_runner"))
	out, errOut, err := f.adminSSH(f.keyPath, []byte(pub), "account", "create", "ci-runner", "--bot", "--role", "read")
	if err != nil {
		t.Fatalf("remote bot create: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	a, err := f.srv.Identity.Find("ci-runner")
	if err != nil {
		t.Fatal(err)
	}
	if !a.Bot() || len(a.Keys) != 1 || a.Role != access.Read {
		t.Fatalf("remote bot = %+v", a)
	}

	// An enrollment link is the keyless path, and a bot has no browser to use it.
	out, errOut, err = f.adminSSH(f.keyPath, nil, "account", "create", "keyless-bot", "--bot", "--no-key")
	if err == nil {
		t.Fatalf("a bot was created with an enrollment link: %s%s", out, errOut)
	}
	if !strings.Contains(out+errOut, "needs a key") {
		t.Fatalf("refusal did not explain the key requirement:\nstdout: %s\nstderr: %s", out, errOut)
	}
	if a, err := f.srv.Identity.Find("keyless-bot"); err == nil && a != nil {
		t.Fatal("the refused bot was created anyway")
	}

	// A bot cannot hold instance admin, so the create fails rather than making a
	// machine that reaches every repository.
	out, errOut, err = f.adminSSH(f.keyPath, []byte(pub), "account", "create", "admin-bot", "--bot", "--role", "admin")
	if err == nil {
		t.Fatalf("a bot was created as an instance admin: %s%s", out, errOut)
	}
	if a, err := f.srv.Identity.Find("admin-bot"); err == nil && a != nil {
		t.Fatal("the refused admin bot was created anyway")
	}
}

func TestAdminCLIForwardsToRemote(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin("keenan", true, "test"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr, "account", "list")
	cmd.Env = append(cmd.Environ(),
		"VOLE_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("vole admin --remote: %v\nstdout: %s\nstderr: %s", err, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "keenan") {
		t.Fatalf("remote admin output did not list the admin:\n%s", out.String())
	}

	// The client reads a key file and sends it on stdin; the server never sees
	// the client's filesystem.
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_cli_alice"))
	pubPath := filepath.Join(f.cfg.DataDir, "id_cli_alice.pub")
	if err := os.WriteFile(pubPath, []byte(pub), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr, "account", "create", "alice", "--key", pubPath)
	cmd.Env = append(cmd.Environ(),
		"VOLE_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	if err := cmd.Run(); err != nil {
		t.Fatalf("remote account create: %v", err)
	}
	second, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_cli_alice_second"))
	cmd = exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr, "account", "add-key", "alice")
	cmd.Env = append(cmd.Environ(),
		"VOLE_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	cmd.Stdin = strings.NewReader(second)
	if err := cmd.Run(); err != nil {
		t.Fatalf("remote account add-key: %v", err)
	}
	if a, err := f.srv.Identity.Find("alice"); err != nil || len(a.Keys) != 2 {
		t.Fatalf("alice's keys did not land: %+v, %v", a, err)
	}

	// The client reads --key locally and still forwards --bot, so a runner on
	// another machine can be given an account without a local instance.
	botPub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_cli_ci_runner"))
	botPubPath := filepath.Join(f.cfg.DataDir, "id_cli_ci_runner.pub")
	if err := os.WriteFile(botPubPath, []byte(botPub), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr, "account", "create", "ci-runner", "--bot", "--key", botPubPath)
	cmd.Env = append(cmd.Environ(),
		"VOLE_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	if err := cmd.Run(); err != nil {
		t.Fatalf("remote bot create via the CLI: %v", err)
	}
	if a, err := f.srv.Identity.Find("ci-runner"); err != nil || !a.Bot() || len(a.Keys) != 1 {
		t.Fatalf("the remotely created bot = %+v, %v", a, err)
	}

	// A path rule is one argument containing spaces; the remote command quoting
	// must keep it intact all the way into the ACL parser.
	cmd = exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr,
		"acl", "path", "add", f.repo, "config/** approvals=2 role=maintainer human")
	cmd.Env = append(cmd.Environ(),
		"VOLE_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	var ruleOut, ruleErr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &ruleOut, &ruleErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("remote acl path add: %v\nstdout: %s\nstderr: %s", err, ruleOut.String(), ruleErr.String())
	}
	if !strings.Contains(ruleOut.String(), "config/** approvals=2 role=maintainer human") {
		t.Fatalf("remote acl path add output = %q", ruleOut.String())
	}

	// The ordinary admin forwarding path must preserve spaces and an explicit
	// empty value for repo settings.
	cmd = exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr, "repo", "edit", f.repo,
		"--description", "edited from cli", "--visibility", "public")
	cmd.Env = append(cmd.Environ(),
		"VOLE_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	var editOut, editErr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &editOut, &editErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("remote repo edit: %v\nstdout: %s\nstderr: %s", err, editOut.String(), editErr.String())
	}
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "edited from cli" {
		t.Fatalf("remote CLI description = %q", m.Description)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if !acl.Can("", access.Read) {
		t.Fatal("remote CLI visibility did not make the repo public")
	}
	if len(acl.PathRules) != 1 || acl.PathRules[0].Pattern != "config/**" ||
		acl.PathRules[0].Approvals != 2 || !acl.PathRules[0].RequireHuman {
		t.Fatalf("remote CLI path rules = %+v", acl.PathRules)
	}

	cmd = exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr, "repo", "edit", f.repo, "--description", "")
	cmd.Env = append(cmd.Environ(),
		"VOLE_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	editOut.Reset()
	editErr.Reset()
	cmd.Stdout, cmd.Stderr = &editOut, &editErr
	if err := cmd.Run(); err != nil {
		t.Fatalf("remote repo edit clear description: %v\nstdout: %s\nstderr: %s", err, editOut.String(), editErr.String())
	}
	if m, err = f.srv.Repos.Open(f.repo); err != nil || m.Description != "" {
		t.Fatalf("remote CLI clear description: %+v, %v", m, err)
	}
}

// An administrative change that cannot be recorded is not made. The log is the
// only history of the roster, so a successful command with no line is the one
// outcome the CLI must never report.
func TestRemoteAdminRefusesWhenTheAuditLogIsUnwritable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin("keenan", true, "test"); err != nil {
		t.Fatal(err)
	}
	// A directory where the log should be: opening it for append fails, which is
	// also what a read-only data filesystem looks like.
	logPath := f.cfg.AuditLog()
	if err := os.RemoveAll(logPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(logPath, 0o700); err != nil {
		t.Fatal(err)
	}

	out, errOut, err := f.adminSSH(f.keyPath, nil, "account", "create", "eve", "--no-key")
	if err == nil {
		t.Fatalf("an unrecorded admin change succeeded: %s%s", out, errOut)
	}
	if !strings.Contains(out+errOut, "audit log could not be written") {
		t.Fatalf("the refusal did not say why:\nstdout: %s\nstderr: %s", out, errOut)
	}
	if a, err := f.srv.Identity.Find("eve"); err == nil && a != nil {
		t.Fatalf("the account was created anyway: %+v", a)
	}
}

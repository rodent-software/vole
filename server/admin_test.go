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

	"github.com/rodent-software/vole/forge/access"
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
	out, errOut, err := f.adminSSH(f.keyPath, nil, "user", "list")
	if err == nil {
		t.Fatalf("non-admin used the admin API: %s%s", out, errOut)
	}
	if !strings.Contains(strings.ToLower(out+errOut), "instance admin required") {
		t.Fatalf("refusal did not explain the requirement:\nstdout: %s\nstderr: %s", out, errOut)
	}
}

func TestRemoteAdminManagesUsersAndRepos(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin("keenan", true, "test"); err != nil {
		t.Fatal(err)
	}

	out, errOut, err := f.adminSSH(f.keyPath, nil, "user", "create", "alice")
	if err == nil {
		t.Fatalf("user create without a key or --no-key succeeded: %s%s", out, errOut)
	}

	// --no-key is the explicit passkey-only path; it must not wait for stdin.
	out, errOut, err = f.adminSSH(f.keyPath, nil, "user", "create", "bob", "--no-key")
	if err != nil {
		t.Fatalf("user create --no-key: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if a, err := f.srv.Identity.Find("bob"); err != nil || len(a.Keys) != 0 {
		t.Fatalf("passkey-only account has keys: %+v, %v", a, err)
	}
	if !strings.Contains(out, "enrollment") {
		t.Fatalf("user create --no-key did not print an enrollment link: %s", out)
	}
	out, errOut, err = f.adminSSH(f.keyPath, nil, "user", "role", "bob", "contribute")
	if err != nil {
		t.Fatalf("user role: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if a, err := f.srv.Identity.Find("bob"); err != nil || a.Role != access.Contribute {
		t.Fatalf("remote role did not land: %+v, %v", a, err)
	}

	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_alice"))
	out, errOut, err = f.adminSSH(f.keyPath, []byte(pub), "user", "create", "alice")
	if err != nil {
		t.Fatalf("user create: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "alice") {
		t.Fatalf("user create did not name alice: %s", out)
	}
	if a, err := f.srv.Identity.Find("alice"); err != nil || len(a.Keys) != 1 {
		t.Fatalf("user create did not attach the key: %+v, %v", a, err)
	}

	second, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_alice_second"))
	out, errOut, err = f.adminSSH(f.keyPath, []byte(second), "user", "add-key", "alice")
	if err != nil {
		t.Fatalf("user add-key: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if !strings.Contains(out, "added key") {
		t.Fatalf("add-key output = %q", out)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "--json", "user", "list")
	if err != nil {
		t.Fatalf("user list --json: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	var listed struct {
		OK   bool `json:"ok"`
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatalf("user list --json is not JSON: %v\n%s", err, out)
	}
	found := false
	for _, u := range listed.Data {
		if u.Name == "alice" {
			found = true
		}
	}
	if !listed.OK || !found {
		t.Fatalf("user list did not include alice: %s", out)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "repo", "create", "remote-demo", "--owner", "alice")
	if err != nil {
		t.Fatalf("repo create: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if _, err := f.srv.Repos.Open("remote-demo"); err != nil {
		t.Fatalf("repository was not created: %v", err)
	}

	out, errOut, err = f.adminSSH(f.keyPath, nil, "acl", "default", "remote-demo", "read")
	if err != nil {
		t.Fatalf("acl default: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	m, err := f.srv.Repos.Open("remote-demo")
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "read" {
		t.Fatalf("default role = %q, want read", a.Default)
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

	out, errOut, err = f.adminSSH(f.keyPath, nil, "user", "retire", "alice")
	if err != nil {
		t.Fatalf("user retire: %v\nstdout: %s\nstderr: %s", err, out, errOut)
	}
	if a, err := f.srv.Identity.Find("alice"); err == nil && a.Active() {
		t.Fatal("retired account is still active")
	}
}

func TestAdminCLIForwardsToRemote(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.srv.Identity.SetAdmin("keenan", true, "test"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr, "user", "list")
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
	cmd = exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr, "user", "create", "alice", "--key", pubPath)
	cmd.Env = append(cmd.Environ(),
		"VOLE_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	if err := cmd.Run(); err != nil {
		t.Fatalf("remote user create: %v", err)
	}
	second, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_cli_alice_second"))
	cmd = exec.Command(binPath, "admin", "--remote", "ssh://git@"+f.sshAddr, "user", "add-key", "alice")
	cmd.Env = append(cmd.Environ(),
		"VOLE_SSH_COMMAND=ssh -i "+f.keyPath+" -o IdentitiesOnly=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
	)
	cmd.Stdin = strings.NewReader(second)
	if err := cmd.Run(); err != nil {
		t.Fatalf("remote user add-key: %v", err)
	}
	if a, err := f.srv.Identity.Find("alice"); err != nil || len(a.Keys) != 2 {
		t.Fatalf("alice's keys did not land: %+v, %v", a, err)
	}
}

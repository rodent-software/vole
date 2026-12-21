package agent

import (
	"strings"
	"testing"

	"rodent.software/vole/ci"
)

// The job pushes to the instance it was leased from, so the known_hosts entry has to
// name the same host and port. OpenSSH brackets a non-default port, and getting that
// wrong turns every push into a host-key failure.
func TestKnownHostsLineNamesTheLeaseHost(t *testing.T) {
	t.Parallel()
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIexample"
	cases := []struct{ remote, want string }{
		{"ssh://git@forge.example.com/demo", "forge.example.com " + key + "\n"},
		{"ssh://git@forge.example.com:22/demo", "forge.example.com " + key + "\n"},
		{"ssh://git@127.0.0.1:2222/vole", "[127.0.0.1]:2222 " + key + "\n"},
	}
	for _, c := range cases {
		got, err := knownHostsLine(c.remote, key)
		if err != nil {
			t.Fatalf("%s: %v", c.remote, err)
		}
		if got != c.want {
			t.Fatalf("%s: known_hosts = %q, want %q", c.remote, got, c.want)
		}
	}
	// A job that cannot be told how to verify the host must not run with the key: a
	// credential pointed at an unverified host is worse than no credential.
	if _, err := knownHostsLine("https://forge.example.com/demo", key); err == nil {
		t.Fatal("a non-ssh remote was accepted")
	}
	if _, err := knownHostsLine("ssh://git@forge.example.com/demo", ""); err == nil {
		t.Fatal("an empty host key was accepted")
	}
}

// The environment points git and the CLI at the key without a step doing anything,
// and it does not edit the run's pinned environment.
func TestCredentialEnvironmentPointsAtTheKey(t *testing.T) {
	t.Parallel()
	pinned := map[string]string{"GOCACHE": "/cache/go-build"}
	job := &runnerJob{ID: "01M6FFY0BARR9YDQ3KK64VQ0MG", Repo: "demo"}
	env, err := withCredentialEnv(pinned, "ssh://git@forge.example.com:2222/demo", job)
	if err != nil {
		t.Fatal(err)
	}
	if env["VOLE_RUN_ID"] != job.ID || env["VOLE_REPO"] != "demo" {
		t.Fatalf("run identity = %q/%q", env["VOLE_RUN_ID"], env["VOLE_REPO"])
	}
	if !strings.Contains(env["GIT_SSH_COMMAND"], "-i "+RunCredentialPath) ||
		!strings.Contains(env["GIT_SSH_COMMAND"], RunKnownHostsPath) {
		t.Fatalf("GIT_SSH_COMMAND = %q", env["GIT_SSH_COMMAND"])
	}
	if env["GIT_SSH_COMMAND"] != env["VOLE_SSH_COMMAND"] {
		t.Fatalf("the CLI and git disagree: %q vs %q", env["VOLE_SSH_COMMAND"], env["GIT_SSH_COMMAND"])
	}
	if env["GOCACHE"] != "/cache/go-build" {
		t.Fatalf("the job's own environment was lost: %q", env["GOCACHE"])
	}
	if _, ok := pinned["VOLE_RUN_ID"]; ok {
		t.Fatal("the pinned environment was edited in place")
	}
}

// A Windows job gets Windows guest paths, but Git for Windows parses
// GIT_SSH_COMMAND through an MSYS shell, so the command uses forward slashes.
func TestCredentialEnvironmentUsesWindowsPaths(t *testing.T) {
	t.Parallel()
	job := &runnerJob{
		ID: "01M6FFY0BARR9YDQ3KK64VQ0MG", Repo: "demo",
		Platform: ci.PlatformWindows, Architecture: ci.ArchAMD64,
	}
	env, err := withCredentialEnv(map[string]string{}, "ssh://git@forge.example.com:2222/demo", job)
	if err != nil {
		t.Fatal(err)
	}
	if env["VOLE_KNOWN_HOSTS"] != `C:\run\vole\known_hosts` {
		t.Fatalf("VOLE_KNOWN_HOSTS = %q", env["VOLE_KNOWN_HOSTS"])
	}
	if !strings.Contains(env["GIT_SSH_COMMAND"], "-i C:/run/vole/id_bot") ||
		!strings.Contains(env["GIT_SSH_COMMAND"], "UserKnownHostsFile=C:/run/vole/known_hosts") {
		t.Fatalf("GIT_SSH_COMMAND = %q", env["GIT_SSH_COMMAND"])
	}
	if strings.Contains(env["GIT_SSH_COMMAND"], `\`) {
		t.Fatalf("GIT_SSH_COMMAND contains backslashes: %q", env["GIT_SSH_COMMAND"])
	}
}

package client

// The host-key policy is the thing that decides which instance a runner trusts,
// so it is worth pinning: strict unless the caller says otherwise, and an
// environment variable cannot loosen it.

import (
	"os"
	"strings"
	"testing"
)

func argv(t *testing.T, host, port string, args ...string) []string {
	t.Helper()
	return SSHCommand(host, port, args...).Args
}

func containsOption(args []string, want string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-o" && args[i+1] == want {
			return true
		}
	}
	return false
}

func TestSSHCommandVerifiesHostKeysByDefault(t *testing.T) {
	SetHostKeys(HostKeys{})
	t.Cleanup(func() { SetHostKeys(HostKeys{}) })
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("VOLE_SSH_COMMAND", "")

	got := argv(t, "git@forge.example.com", "2222", "vole-whoami")
	if !containsOption(got, "StrictHostKeyChecking=yes") {
		t.Fatalf("no strict host-key check in %q", got)
	}
	if containsOption(got, "UserKnownHostsFile=/dev/null") {
		t.Fatalf("the default policy discards known_hosts: %q", got)
	}
}

func TestSSHCommandUsesTheConfiguredKnownHosts(t *testing.T) {
	SetHostKeys(HostKeys{KnownHosts: "/etc/vole/known_hosts"})
	t.Cleanup(func() { SetHostKeys(HostKeys{}) })
	got := argv(t, "git@forge.example.com", "", "vole-whoami")
	if !containsOption(got, "StrictHostKeyChecking=yes") ||
		!containsOption(got, "UserKnownHostsFile=/etc/vole/known_hosts") {
		t.Fatalf("the known_hosts policy is not applied: %q", got)
	}
}

// A configured ssh command may carry its own options; ours go first because ssh
// takes the first value for an option, so an environment variable cannot turn the
// check off behind the caller's back.
func TestSSHCommandKeepsHostKeyCheckingAheadOfTheEnvironment(t *testing.T) {
	SetHostKeys(HostKeys{})
	t.Cleanup(func() { SetHostKeys(HostKeys{}) })
	t.Setenv("GIT_SSH_COMMAND", "ssh -i /tmp/key -o StrictHostKeyChecking=no")
	got := argv(t, "git@forge.example.com", "", "vole-whoami")
	strict, loose := -1, -1
	for i := 0; i+1 < len(got); i++ {
		if got[i] != "-o" {
			continue
		}
		switch got[i+1] {
		case "StrictHostKeyChecking=yes":
			if strict < 0 {
				strict = i
			}
		case "StrictHostKeyChecking=no":
			if loose < 0 {
				loose = i
			}
		}
	}
	if strict < 0 || loose < 0 {
		t.Fatalf("expected both options in %q", got)
	}
	if strict > loose {
		t.Fatalf("the environment's StrictHostKeyChecking=no comes first in %q", got)
	}
	if !containsOption(got, "IdentitiesOnly=yes") && !strings.Contains(strings.Join(got, " "), "-i /tmp/key") {
		t.Fatalf("the configured key was dropped: %q", got)
	}
}

func TestSSHCommandInsecureIsExplicit(t *testing.T) {
	SetHostKeys(HostKeys{Insecure: true})
	t.Cleanup(func() { SetHostKeys(HostKeys{}) })
	got := argv(t, "git@forge.example.com", "", "vole-whoami")
	if !containsOption(got, "StrictHostKeyChecking=no") ||
		!containsOption(got, "UserKnownHostsFile=/dev/null") {
		t.Fatalf("the explicit override is not applied: %q", got)
	}
}

func TestHostKeysFromEnv(t *testing.T) {
	t.Setenv("VOLE_KNOWN_HOSTS", " /tmp/kh ")
	t.Setenv("VOLE_INSECURE_HOST_KEY", "1")
	h := HostKeysFromEnv()
	if h.KnownHosts != "/tmp/kh" || !h.Insecure {
		t.Fatalf("HostKeysFromEnv() = %+v", h)
	}
	t.Setenv("VOLE_INSECURE_HOST_KEY", "")
	h = HostKeysFromEnv()
	if h.Insecure {
		t.Fatalf("an empty VOLE_INSECURE_HOST_KEY enabled the override: %+v", h)
	}
}

func TestGitSSHCommandCarriesThePolicy(t *testing.T) {
	SetHostKeys(HostKeys{KnownHosts: "/tmp/kh"})
	t.Cleanup(func() { SetHostKeys(HostKeys{}) })
	t.Setenv("GIT_SSH_COMMAND", "ssh -i /key")
	got := GitSSHCommand()
	for _, want := range []string{"ssh", "-o StrictHostKeyChecking=yes", "UserKnownHostsFile=/tmp/kh", "-i /key"} {
		if !strings.Contains(got, want) {
			t.Fatalf("GitSSHCommand() = %q, missing %q", got, want)
		}
	}
	if os.Getenv("GIT_SSH_COMMAND") != "ssh -i /key" {
		t.Fatal("GitSSHCommand modified the environment")
	}
}

// A Windows known_hosts path has backslashes that a shell would consume as
// escapes; a path with spaces would be split. The command git runs must keep
// each option and path as one shell word.
func TestGitSSHCommandQuotesKnownHostsPath(t *testing.T) {
	t.Cleanup(func() { SetHostKeys(HostKeys{}) })
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("VOLE_SSH_COMMAND", "")
	for _, tc := range []struct {
		path string
		want string
	}{
		{
			path: `C:\Users\ci runner\.ssh\known_hosts`,
			want: `'UserKnownHostsFile=C:\Users\ci runner\.ssh\known_hosts'`,
		},
		{
			path: `/tmp/it's known_hosts`,
			want: `'UserKnownHostsFile=/tmp/it'\''s known_hosts'`,
		},
	} {
		SetHostKeys(HostKeys{KnownHosts: tc.path})
		got := GitSSHCommand()
		if !strings.Contains(got, tc.want) {
			t.Errorf("GitSSHCommand() = %q, want %q", got, tc.want)
		}
	}
}

// TestRepoURLKeepsTheSSHUser: the user in an instance URL is the account sshd
// runs as. Vole's own listener ignored it, so dropping it was invisible; behind
// sshd a checkout without it asks for an account that cannot exist.
func TestRepoURLKeepsTheSSHUser(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ remote, want string }{
		{"ssh://git@forge.example.com", "ssh://git@forge.example.com/demo.git"},
		{"ssh://git@forge.example.com:2222", "ssh://git@forge.example.com:2222/demo.git"},
		{"ssh://git@forge.example.com/demo.git", "ssh://git@forge.example.com/demo.git"},
		{"ssh://forge.example.com", "ssh://forge.example.com/demo.git"},
	} {
		got, err := RepoURL(tc.remote, "demo")
		if err != nil {
			t.Fatalf("RepoURL(%q) = %v", tc.remote, err)
		}
		if got != tc.want {
			t.Errorf("RepoURL(%q) = %q, want %q", tc.remote, got, tc.want)
		}
	}
}

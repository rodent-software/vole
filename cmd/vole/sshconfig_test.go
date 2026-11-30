package main

// `vole ssh-config` is the one command an operator runs to produce the front-door
// drop-in with the real paths. The renderer itself is tested in
// internal/sshdconfig; these tests cover the command's flag handling: the
// platform selects the commands, and each explicit flag overrides its default
// rather than being ignored.

import (
	"runtime"
	"strings"
	"testing"
)

func TestSSHConfigChoosesThePlatform(t *testing.T) {
	got := captureStdout(t, func() error { return cmdSSHConfig([]string{"--platform", "darwin"}) })
	for _, want := range []string{
		"sudo sshd -t && sudo launchctl kickstart -k system/com.openssh.sshd",
		"systemsetup -setremotelogin on",
		"brew services restart vole",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("darwin render is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "systemctl") || strings.Contains(got, "useradd") {
		t.Errorf("darwin render names a Linux command:\n%s", got)
	}

	got = captureStdout(t, func() error { return cmdSSHConfig([]string{"--platform", "linux"}) })
	if !strings.Contains(got, "systemctl reload ssh") {
		t.Errorf("linux render is missing systemctl reload:\n%s", got)
	}
	if strings.Contains(got, "launchctl") || strings.Contains(got, "sysadminctl") {
		t.Errorf("linux render names a macOS command:\n%s", got)
	}
}

func TestSSHConfigDefaultsToThisMachine(t *testing.T) {
	got := captureStdout(t, func() error { return cmdSSHConfig(nil) })
	want := "launchctl" // darwin, the host these tests run on
	if runtime.GOOS == "linux" {
		want = "systemctl"
	}
	if !strings.Contains(got, want) {
		t.Errorf("no --platform did not follow the host (expected %q):\n%s", want, got)
	}
}

func TestSSHConfigAppliesOverrides(t *testing.T) {
	got := captureStdout(t, func() error {
		return cmdSSHConfig([]string{
			"--platform", "darwin",
			"--user", "git-clone",
			"--service-user", "forge",
			"--vole", "/opt/homebrew/bin/vole",
			"--config", "/opt/homebrew/etc/vole/vole.toml",
			"--socket", "/opt/homebrew/var/vole/ssh.sock",
		})
	})
	for _, want := range []string{
		"Match User git-clone",
		"AuthorizedKeysCommandUser forge",
		"AuthorizedKeysCommand /opt/homebrew/bin/vole ssh-authorized-keys --config /opt/homebrew/etc/vole/vole.toml",
		`ssh_socket = "/opt/homebrew/var/vole/ssh.sock"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("override render is missing %q:\n%s", want, got)
		}
	}
}

func TestSSHConfigRejectsABadPlatform(t *testing.T) {
	err := cmdSSHConfig([]string{"--platform", "windows"})
	if err == nil || !strings.Contains(err.Error(), "not linux or darwin") {
		t.Errorf("a bad platform was accepted: %v", err)
	}
}

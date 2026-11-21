package sshdconfig

// The shipped drop-ins are rendered results, not hand-written files: the test
// below compares each one with the renderer, so what the package installs and
// what the binary expects cannot drift. `go test ./internal/sshdconfig -update`
// rewrites both, which is the only way they should ever change.

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the shipped drop-ins from the renderer")

// shippedDropIn is one committed file and the defaults it is rendered from.
type shippedDropIn struct {
	platform string
	path     string
	options  Options
}

func shippedDropIns() []shippedDropIn {
	return []shippedDropIn{
		{"linux", "../../packaging/sshd/vole-linux.conf", LinuxDefaults()},
		{"darwin", "../../packaging/sshd/vole-darwin.conf", DarwinDefaults()},
	}
}

func TestShippedDropInsMatchTheRenderer(t *testing.T) {
	for _, dropIn := range shippedDropIns() {
		got := Render(dropIn.options)
		if *update {
			if err := os.WriteFile(dropIn.path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(dropIn.path)
		if err != nil {
			t.Fatalf("read %s: %v (run: go test ./internal/sshdconfig -update)", dropIn.path, err)
		}
		if string(want) != got {
			t.Errorf("%s (%s) is not what the renderer produces (run: go test ./internal/sshdconfig -update)",
				dropIn.platform, dropIn.path)
		}
	}
}

func TestRenderNamesTheConfiguredAccountAndPaths(t *testing.T) {
	t.Parallel()
	got := Render(Options{User: "vole-git", Vole: "/opt/vole", Config: "/srv/vole.toml"})
	for _, want := range []string{
		"Match User vole-git",
		`AuthorizedKeysCommand /opt/vole ssh-authorized-keys --config /srv/vole.toml --fingerprint %f --type %t --key %k --connection %C`,
		"AuthorizedKeysCommandUser vole",
		"AuthorizedKeysFile none",
		"DisableForwarding yes",
		"PermitTTY no",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the rendered drop-in is missing %q:\n%s", want, got)
		}
	}
}

// TestDarwinRenderNamesTheMacCommands is the whole reason the renderer knows a
// platform: the Match block is the same, and every command around it is not.
func TestDarwinRenderNamesTheMacCommands(t *testing.T) {
	t.Parallel()
	got := Render(Options{
		Platform: "darwin",
		User:     "you",
		Vole:     "/opt/homebrew/bin/vole",
		Config:   "/opt/homebrew/etc/vole/vole.toml",
		Socket:   "/opt/homebrew/var/vole/ssh.sock",
	})
	for _, want := range []string{
		"sudo sshd -t && sudo launchctl kickstart -k system/com.openssh.sshd",
		"systemsetup -setremotelogin on",
		"brew services restart vole",
		"sudo sysadminctl -addUser you -shell /usr/local/lib/vole/ssh-shell ...",
		`ssh_socket = "/opt/homebrew/var/vole/ssh.sock"`,
		"Include /etc/ssh/vole.conf",
		"AuthorizedKeysCommand /opt/homebrew/bin/vole ssh-authorized-keys --config /opt/homebrew/etc/vole/vole.toml",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the macOS render is missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"systemctl", "useradd"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("the macOS render names %q, which does not exist there", unwanted)
		}
	}
}

func TestDropInDisablesEverythingButTheForcedCommand(t *testing.T) {
	t.Parallel()
	got := Render(LinuxDefaults())
	// Every one of these is a way in that must not exist for this account. A
	// dropped line is silent, so each is checked by name.
	for _, line := range []string{
		"AuthorizedKeysFile none",
		"PasswordAuthentication no",
		"KbdInteractiveAuthentication no",
		"DisableForwarding yes",
		"PermitTTY no",
		"PermitUserRC no",
	} {
		if !strings.Contains(got, "\n    "+line+"\n") {
			t.Errorf("the drop-in does not set %q as a Match directive", line)
		}
	}
}

// TestSshdAcceptsTheDropIn runs the real sshd over the rendered file when sshd
// and ssh-keygen are installed. The verify image has neither, so it skips there;
// on a host that can check it, this is the answer that matters.
func TestSshdAcceptsTheDropIn(t *testing.T) {
	t.Parallel()
	sshd, err := exec.LookPath("sshd")
	if err != nil {
		t.Skip("sshd is not installed")
	}
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen is not installed")
	}

	dir := t.TempDir()
	key := filepath.Join(dir, "host_ed25519")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	// Both files carry the same directives; only the comments around them differ
	// by platform, and sshd ignores those. So Linux sshd checks the macOS file too.
	for _, dropIn := range shippedDropIns() {
		// A host key is the minimum sshd needs to consider a file a whole config; the
		// drop-in itself is only a Match block.
		config := filepath.Join(dir, dropIn.platform+"_sshd_config")
		body := "HostKey " + key + "\nPidFile none\n" + Render(dropIn.options)
		if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		// -T parses the file and prints the effective configuration. -C supplies a
		// connection spec, without which the dump is the global context and the Match
		// block would not be applied at all: a drop-in that sshd ignored would pass.
		out, err := exec.Command(sshd, "-T", "-f", config,
			"-C", "user="+dropIn.options.User+",host=example.test,addr=127.0.0.1").CombinedOutput()
		if err != nil {
			if strings.Contains(string(out), "privilege separation") {
				t.Skipf("sshd cannot validate a config in this environment: %s", strings.TrimSpace(string(out)))
			}
			t.Fatalf("sshd rejected the %s drop-in: %v\n%s", dropIn.platform, err, out)
		}
		effective := strings.ToLower(string(out))
		for _, want := range []string{
			"authorizedkeysfile none",
			"authorizedkeyscommand " + strings.ToLower(dropIn.options.Vole) + " ssh-authorized-keys",
			"authorizedkeyscommanduser " + strings.ToLower(dropIn.options.ServiceUser),
			"permittty no",
			"permituserrc no",
			"disableforwarding yes",
		} {
			if !strings.Contains(effective, want) {
				t.Errorf("sshd did not apply %q to the %s drop-in:\n%s", want, dropIn.platform, effective)
			}
		}
	}
}

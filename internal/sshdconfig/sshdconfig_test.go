package sshdconfig

// The shipped drop-in is a rendered result, not a hand-written file: the test
// below compares it with Render(PackageDefaults()), so what the package installs
// and what the binary expects cannot drift. `go test ./internal/sshdconfig
// -update` rewrites it, which is the only way it should ever change.

import (
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite packaging/sshd/vole.conf from PackageDefaults")

const shippedPath = "../../packaging/sshd/vole.conf"

func TestShippedDropInMatchesTheRenderer(t *testing.T) {
	got := Render(PackageDefaults())
	if *update {
		if err := os.WriteFile(shippedPath, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(shippedPath)
	if err != nil {
		t.Fatalf("read %s: %v (run: go test ./internal/sshdconfig -update)", shippedPath, err)
	}
	if string(want) != got {
		t.Errorf("%s is not what the renderer produces (run: go test ./internal/sshdconfig -update)", shippedPath)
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

func TestDropInDisablesEverythingButTheForcedCommand(t *testing.T) {
	t.Parallel()
	got := Render(PackageDefaults())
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
	// A host key is the minimum sshd needs to consider a file a whole config; the
	// drop-in itself is only a Match block.
	config := filepath.Join(dir, "sshd_config")
	body := "HostKey " + key + "\nPidFile none\n" + Render(PackageDefaults())
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	// -T parses the file and prints the effective configuration. -C supplies a
	// connection spec, without which the dump is the global context and the Match
	// block would not be applied at all: a drop-in that sshd ignored would pass.
	out, err := exec.Command(sshd, "-T", "-f", config,
		"-C", "user="+PackageDefaults().User+",host=example.test,addr=127.0.0.1").CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "privilege separation") {
			t.Skipf("sshd cannot validate a config in this environment: %s", strings.TrimSpace(string(out)))
		}
		t.Fatalf("sshd rejected the drop-in: %v\n%s", err, out)
	}
	effective := string(out)
	for _, want := range []string{
		"authorizedkeysfile none",
		"authorizedkeyscommand /usr/bin/vole ssh-authorized-keys",
		"authorizedkeyscommanduser vole",
		"permittty no",
		"permituserrc no",
		"disableforwarding yes",
	} {
		if !strings.Contains(strings.ToLower(effective), want) {
			t.Errorf("sshd did not apply %q:\n%s", want, effective)
		}
	}
}

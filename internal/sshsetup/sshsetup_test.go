package sshsetup

import (
	"strings"
	"testing"
)

func TestOverlayNamesAllThreeFields(t *testing.T) {
	got := string((Result{
		Listen:  "socket",
		Addr:    "0.0.0.0:22",
		HostKey: "/etc/ssh/ssh_host_ed25519_key.pub",
	}).Overlay())
	for _, want := range []string{
		`ssh_listen = "socket"`,
		`ssh_addr = "0.0.0.0:22"`,
		`ssh_public_host_key_file = "/etc/ssh/ssh_host_ed25519_key.pub"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("overlay is missing %q:\n%s", want, got)
		}
	}
	direct := string((Result{Listen: "tcp", Addr: "0.0.0.0:2222"}).Overlay())
	if !strings.Contains(direct, `ssh_public_host_key_file = ""`) {
		t.Errorf("direct overlay did not clear the host key:\n%s", direct)
	}
}

func TestEnsureIncludeAppendsExactlyOnce(t *testing.T) {
	original := []byte("Port 22\nUsePAM yes")
	if IncludeConfigured(original) {
		t.Fatal("a config with no Include was reported as configured")
	}
	got, added := EnsureInclude(original, "/etc/ssh/vole.conf")
	if !added {
		t.Fatal("the first include was not added")
	}
	text := string(got)
	if !strings.Contains(text, "\nInclude /etc/ssh/vole.conf\n") {
		t.Fatalf("include line is missing:\n%s", text)
	}
	if !strings.HasSuffix(text, "Include /etc/ssh/vole.conf\n") {
		t.Fatalf("include is not last, so its Match block would scope later settings:\n%s", text)
	}
	again, added := EnsureInclude(got, "/etc/ssh/vole.conf")
	if added || string(again) != string(got) {
		t.Fatalf("second EnsureInclude changed the file:\n%s", again)
	}
}

func TestEnsureIncludeRecognisesTheShippedDropIn(t *testing.T) {
	config := []byte("Include /usr/share/vole/sshd/vole.conf\nPort 22\n")
	if !IncludeConfigured(config) {
		t.Fatal("the package's shipped drop-in path was not recognised")
	}
	if got, added := EnsureInclude(config, "/etc/ssh/vole.conf"); added || string(got) != string(config) {
		t.Fatal("a config already including the shipped drop-in was edited")
	}
}

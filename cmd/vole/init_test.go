package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge"
	"golang.org/x/crypto/ssh"
)

// TestInitInHomeIsFoundWithoutConfig is the reported flow: initialise into
// ~/.vole, then run an admin command from somewhere else without --config.
func TestInitInHomeIsFoundWithoutConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VOLE_CONFIG", "")
	t.Chdir(t.TempDir())

	if err := cmdInit([]string{"--dir", filepath.Join(home, ".vole")}); err != nil {
		t.Fatalf("init: %v", err)
	}

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "id.pub")
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + "\n"
	if err := os.WriteFile(keyPath, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := cmdUser([]string{"create", "alice", "--key", keyPath}); err != nil {
		t.Fatalf("user create from outside the instance: %v", err)
	}

	inst, err := forge.OpenPath("")
	if err != nil {
		t.Fatalf("open discovered instance: %v", err)
	}
	defer inst.Close()
	if a, err := inst.Identity.Find("alice"); err != nil || len(a.Keys) != 1 {
		t.Fatalf("alice = %+v, %v; want one key", a, err)
	}
}

// TestUserCreateWithoutKeyUsesAnInvite: an account with no SSH key is still a
// complete account, because the creation transaction also writes the one-time
// enrollment link that will register its first passkey.
func TestUserCreateWithoutKeyUsesAnInvite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VOLE_CONFIG", "")
	t.Chdir(t.TempDir())

	root := filepath.Join(home, ".vole")
	if err := cmdInit([]string{"--dir", root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := cmdUser([]string{"create", "alice"}); err != nil {
		t.Fatalf("user create without a key: %v", err)
	}
	inst, err := forge.OpenPath("")
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	a, err := inst.Identity.Find("alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Keys) != 0 {
		t.Fatalf("keyless create attached a key: %+v", a.Keys)
	}
	if inst.Sessions == nil {
		t.Fatal("the instance did not open the session store")
	}
	for _, args := range [][]string{
		{"invite", "alice"},
		{"credentials", "alice"},
		{"sessions", "alice"},
		{"revoke-sessions", "alice"},
	} {
		if err := cmdUser(args); err != nil {
			t.Fatalf("user %v: %v", args, err)
		}
	}
}

// TestHelpDoesNotTouchTheInstance: parsing help must happen before opening or
// initialising anything, or `vole admin init --help` creates the instance the
// reader was only asking about.
func TestHelpDoesNotTouchTheInstance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VOLE_CONFIG", "")
	work := t.TempDir()
	t.Chdir(work)

	if out := captureStdout(t, func() error { return cmdInit([]string{"--help"}) }); !strings.Contains(out, "usage: vole admin init") {
		t.Fatalf("init help = %q", out)
	}
	if _, err := os.Stat(filepath.Join(work, "vole.toml")); !os.IsNotExist(err) {
		t.Fatalf("init --help touched the working directory: %v", err)
	}
	if out := captureStdout(t, func() error { return cmdUser([]string{"--help"}) }); !strings.Contains(out, "usage: vole admin user") {
		t.Fatalf("user help = %q", out)
	}
	if out := captureStdout(t, func() error { return cmdServe([]string{"--help"}) }); !strings.Contains(out, "usage: vole serve") {
		t.Fatalf("serve help = %q", out)
	}
}

// TestUsageMistakesAreUsageErrors: the documented exit status is 129 for a
// command-line mistake, and plain errors would make these exit 1 instead.
func TestUsageMistakesAreUsageErrors(t *testing.T) {
	for name, err := range map[string]error{
		"user":  cmdUser(nil),
		"repo":  cmdRepo(nil),
		"acl":   cmdACL(nil),
		"index": cmdIndex(nil),
	} {
		if err == nil || !isUsageErr(err) {
			t.Fatalf("%s with no subcommand = %v, want a usage error", name, err)
		}
	}
	if err := cmdInit([]string{"surprise"}); err == nil || !isUsageErr(err) {
		t.Fatalf("init with an argument = %v, want a usage error", err)
	}
}

// TestUserDisplayIsTheOnlyThingAnAccountMayCallItself: the name is fixed because
// it names contributor branches; a display name is a label and can move freely.
func TestUserDisplayIsTheOnlyThingAnAccountMayCallItself(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VOLE_CONFIG", "")
	t.Chdir(t.TempDir())

	if err := cmdInit([]string{"--dir", filepath.Join(home, ".vole")}); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := cmdUser([]string{"create", "alice", "--display", "Alice O'Brien"}); err != nil {
		t.Fatalf("user create --display: %v", err)
	}
	inst, err := forge.OpenPath("")
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	a, err := inst.Identity.Find("alice")
	if err != nil {
		t.Fatal(err)
	}
	if a.Display != "Alice O'Brien" || a.Label() != "Alice O'Brien" {
		t.Fatalf("display = %q, label = %q", a.Display, a.Label())
	}

	if err := cmdUser([]string{"display", "alice", "Alice"}); err != nil {
		t.Fatalf("user display: %v", err)
	}
	if err := cmdUser([]string{"display", "alice", ""}); err != nil {
		t.Fatalf("clearing the display: %v", err)
	}
	if err := inst.Identity.Reload(); err != nil {
		t.Fatal(err)
	}
	if a, err := inst.Identity.Find("alice"); err != nil || a.Display != "" || a.Name != "alice" {
		t.Fatalf("after clear: %+v, %v", a, err)
	}

	// A rename is refused with an explanation, and nothing changes.
	err = cmdUser([]string{"rename", "alice", "bob"})
	if err == nil || !strings.Contains(err.Error(), "permanent") {
		t.Fatalf("rename error = %v", err)
	}
	if _, err := inst.Identity.Find("bob"); err == nil {
		t.Fatal("rename renamed the account")
	}
}

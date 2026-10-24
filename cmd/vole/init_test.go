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

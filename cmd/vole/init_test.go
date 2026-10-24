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

package forge

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge/config"
	"golang.org/x/crypto/ssh"
)

func TestInitOpenAndRepoLifecycle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root, err := Init(dir)
	if err != nil {
		t.Fatalf("init: %v", err)
	}
	cfg, err := config.Load(filepath.Join(root, "vole.toml"))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := Open(cfg, "vole")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer inst.Close()

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	alice, err := inst.Identity.Create("alice", "", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), "test")
	if err != nil {
		t.Fatal(err)
	}
	m, err := inst.Repos.Create("demo", alice.ID, "a demo")
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
	if _, err := inst.Index.Get("demo"); err != nil {
		t.Fatalf("index does not know the repo: %v", err)
	}

	if err := inst.RenameRepo("demo", "renamed"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if _, err := inst.Repos.Open("renamed"); err != nil {
		t.Fatalf("renamed repo is missing: %v", err)
	}
	if _, err := inst.Index.Get("renamed"); err != nil {
		t.Fatalf("index did not follow the rename: %v", err)
	}

	if err := inst.DeleteRepo("renamed"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := inst.Repos.Open("renamed"); !os.IsNotExist(err) {
		t.Fatalf("repo survived delete: %v", err)
	}
	if _, err := inst.Index.Get("renamed"); err == nil {
		t.Fatal("index row survived delete")
	}
}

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

	// init creates the instance repository with the starter files, and indexes it
	// so the home page lists it like any other repository.
	theme, err := inst.Repos.Open(cfg.InstanceRepo)
	if err != nil {
		t.Fatalf("init did not create the instance repository: %v", err)
	}
	if _, err := inst.Index.Get(cfg.InstanceRepo); err != nil {
		t.Fatalf("the instance repository is not indexed: %v", err)
	}
	readme, err := theme.Git().BlobAt("refs/heads/"+theme.DefaultBranch, "README.md")
	if err != nil || !strings.Contains(string(readme), "Instance customization") {
		t.Fatalf("instance README = %q, %v", readme, err)
	}
	custom, err := theme.Git().BlobAt("refs/heads/"+theme.DefaultBranch, "profile/custom.css")
	if err != nil || !strings.Contains(string(custom), ":root[data-theme]") {
		t.Fatalf("starter custom.css does not show the override selector: %q, %v", custom, err)
	}
	themes, err := theme.Git().BlobAt("refs/heads/"+theme.DefaultBranch, "profile/themes/index.json")
	if err != nil || !strings.Contains(string(themes), `"themes"`) {
		t.Fatalf("starter theme manifest = %q, %v", themes, err)
	}
	if !strings.Contains(string(readme), "profile/themes/index.json") {
		t.Fatal("the starter README does not document the theme manifest")
	}

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	alice, err := inst.Identity.Create("alice", strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), "test")
	if err != nil {
		t.Fatal(err)
	}
	m, err := inst.Repos.Create("demo", alice.Name, "a demo")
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

	if err := inst.DeleteRepo("renamed", "keenan"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := inst.Repos.Open("renamed"); !os.IsNotExist(err) {
		t.Fatalf("repo survived delete: %v", err)
	}
	if _, err := inst.Index.Get("renamed"); err == nil {
		t.Fatal("index row survived delete")
	}
}

// An instance that cannot write its audit log refuses to start. Discovering that
// during an incident is too late: every privileged change it served would have
// been unrecorded.
func TestOpenRefusesAnUnwritableAuditLog(t *testing.T) {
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
	if err := os.RemoveAll(cfg.AuditLog()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cfg.AuditLog(), 0o700); err != nil {
		t.Fatal(err)
	}
	if inst, err := Open(cfg, "vole"); err == nil {
		inst.Close()
		t.Fatal("an instance opened with a directory in place of its audit log")
	}
}

// A symlink lets somebody outside the service point the log at /dev/null, which
// is the same as not having one.
func TestOpenRefusesASymlinkedAuditLog(t *testing.T) {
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
	if err := os.RemoveAll(cfg.AuditLog()); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "elsewhere.log")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, cfg.AuditLog()); err != nil {
		t.Fatal(err)
	}
	if inst, err := Open(cfg, "vole"); err == nil {
		inst.Close()
		t.Fatal("an instance opened with a symlinked audit log")
	}
}

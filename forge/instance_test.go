package forge

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/repo"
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
	if !strings.Contains(string(readme), "profile/themes/<id>.css") {
		t.Fatal("the starter README does not document the theme file convention")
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
	m, err := inst.Repos.Create("demo", repo.CreateOptions{Owner: alice.Name, Description: "a demo"})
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

// TestChannelsShareTheInstanceDatabase is the merge: a channel is written to
// instance.db, survives a restart, and creates no channels.db beside it.
func TestChannelsShareTheInstanceDatabase(t *testing.T) {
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
	ch := channel.Channel{
		Name:          "stable",
		Release:       "v1.0.0",
		ReleaseObject: strings.Repeat("a", 40),
		UpdatedBy:     "keenan",
		UpdatedAt:     time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC),
	}
	if err := inst.Channels.Set("repo1", ch); err != nil {
		t.Fatalf("set channel: %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := os.Stat(cfg.LegacyChannelsDB()); err == nil {
		t.Fatal("channels.db was created; channels belong in instance.db")
	}
	again, err := Open(cfg, "vole")
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer again.Close()
	got, ok, err := again.Channels.Get("repo1", "stable")
	if err != nil || !ok {
		t.Fatalf("channel after restart = %v, %v", ok, err)
	}
	if got.Release != ch.Release || got.ReleaseObject != ch.ReleaseObject {
		t.Fatalf("channel after restart = %+v", got)
	}
}

// TestRefusesALegacyDataLayout: the move to instance.db is an operator step, so
// the two wrong layouts must fail loudly instead of starting a second roster or
// quietly ignoring the channel rows left in channels.db.
func TestRefusesALegacyDataLayout(t *testing.T) {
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
	if err := os.Rename(cfg.InstanceDB(), cfg.LegacyInstanceDB()); err != nil {
		t.Fatal(err)
	}
	if inst, err := Open(cfg, "vole"); err == nil {
		inst.Close()
		t.Fatal("opened an instance whose accounts are still in users.db")
	} else if !strings.Contains(err.Error(), "instance.db") {
		t.Fatalf("error does not name the file to move: %v", err)
	}
	// init is an upgrade path too, and must not create an empty instance.db
	// beside the old file.
	if _, err := InitAt(cfg.Path); err == nil {
		t.Fatal("init created a second account database")
	} else if !strings.Contains(err.Error(), "users.db") {
		t.Fatalf("init error does not name the old file: %v", err)
	}
	if err := os.Rename(cfg.LegacyInstanceDB(), cfg.InstanceDB()); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(cfg.LegacyChannelsDB(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if inst, err := Open(cfg, "vole"); err == nil {
		inst.Close()
		t.Fatal("opened an instance with a stray channels.db")
	} else if !strings.Contains(err.Error(), "channels.db") {
		t.Fatalf("error does not name the stray file: %v", err)
	}
	if err := os.Remove(cfg.LegacyChannelsDB()); err != nil {
		t.Fatal(err)
	}
}

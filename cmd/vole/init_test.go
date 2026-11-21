package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"rodent.software/vole/forge"
)

// TestSamePathResolvesSymlinkedDirectories is macOS's /var: it is a symlink to
// /private/var, so an instance named through one spelling and later through the
// other is the same instance and init must not print a --config hint it does not
// need.
func TestSamePathResolvesSymlinkedDirectories(t *testing.T) {
	t.Parallel()
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	if !samePath(filepath.Join(link, "vole.toml"), filepath.Join(real, "vole.toml")) {
		t.Error("the same file reached through a symlink compared unequal")
	}
	if samePath(filepath.Join(real, "vole.toml"), filepath.Join(real, "other.toml")) {
		t.Error("two different config files compared equal")
	}
}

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

	if err := cmdAccount([]string{"create", "alice", "--key", keyPath}); err != nil {
		t.Fatalf("account create from outside the instance: %v", err)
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

// TestAccountCreateWithoutKeyUsesAnInvite: an account with no SSH key is still a
// complete account, because the creation transaction also writes the one-time
// enrollment link that will register its first passkey.
func TestAccountCreateWithoutKeyUsesAnInvite(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VOLE_CONFIG", "")
	t.Chdir(t.TempDir())

	root := filepath.Join(home, ".vole")
	if err := cmdInit([]string{"--dir", root}); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := cmdAccount([]string{"create", "alice"}); err != nil {
		t.Fatalf("account create without a key: %v", err)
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
		if err := cmdAccount(args); err != nil {
			t.Fatalf("account %v: %v", args, err)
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
	if out := captureStdout(t, func() error { return cmdAccount([]string{"--help"}) }); !strings.Contains(out, "usage: vole admin account") {
		t.Fatalf("account help = %q", out)
	}
	if out := captureStdout(t, func() error { return cmdServe([]string{"--help"}) }); !strings.Contains(out, "usage: vole serve") {
		t.Fatalf("serve help = %q", out)
	}
}

// TestAccountCommandKeepsTheUserAlias: account is the canonical CLI spelling,
// but old scripts and muscle memory still reach the command as user.
func TestAccountCommandKeepsTheUserAlias(t *testing.T) {
	for _, args := range [][]string{
		{"account", "--help"},
		{"user", "--help"},
		{"admin", "account", "--help"},
		{"admin", "user", "--help"},
	} {
		out := captureStdout(t, func() error { return run(args) })
		if !strings.Contains(out, "usage: vole admin account") {
			t.Fatalf("%v help = %q", args, out)
		}
	}
}

// TestUsageMistakesAreUsageErrors: the documented exit status is 129 for a
// command-line mistake, and plain errors would make these exit 1 instead.
func TestUsageMistakesAreUsageErrors(t *testing.T) {
	for name, err := range map[string]error{
		"account": cmdAccount(nil),
		"repo":    cmdRepo(nil),
		"acl":     cmdACL(nil),
		"index":   cmdIndex(nil),
	} {
		if err == nil || !isUsageErr(err) {
			t.Fatalf("%s with no subcommand = %v, want a usage error", name, err)
		}
	}
	if err := cmdInit([]string{"surprise"}); err == nil || !isUsageErr(err) {
		t.Fatalf("init with an argument = %v, want a usage error", err)
	}
}

// TestInitWithConfigIsThePackagedFlow: a package ships /etc/vole/vole.toml and
// lets init create the repository tree and database that file names, rather than
// inventing a second config beside the data.
func TestInitWithConfigIsThePackagedFlow(t *testing.T) {
	root := t.TempDir()
	cfgPath := filepath.Join(root, "etc", "vole.toml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(root, "var", "data")
	shipped := "data_dir = " + strconv.Quote(data) + "\n" +
		`http_addr = "127.0.0.1:8080"` + "\n" +
		`ssh_addr = "0.0.0.0:2222"` + "\n"
	if err := os.WriteFile(cfgPath, []byte(shipped), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := cmdInit([]string{"--config", cfgPath}); err != nil {
		t.Fatalf("init --config: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "instance.db")); err != nil {
		t.Fatalf("instance.db was not created where the config points: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "repos")); err != nil {
		t.Fatalf("repos directory was not created where the config points: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "etc", "data")); err == nil {
		t.Fatal("init created data beside the config instead of using data_dir")
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != shipped {
		t.Fatalf("init rewrote the shipped config:\n%s", got)
	}
}

// TestInitRefusesTwoInstancePaths: --dir and --config name the same thing, so
// accepting both would leave the caller guessing which one won.
func TestInitRefusesTwoInstancePaths(t *testing.T) {
	dir := t.TempDir()
	err := cmdInit([]string{"--dir", dir, "--config", filepath.Join(dir, "vole.toml")})
	if err == nil || !isUsageErr(err) {
		t.Fatalf("init with --dir and --config = %v, want a usage error", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "vole.toml")); !os.IsNotExist(statErr) {
		t.Fatalf("a usage mistake created an instance: %v", statErr)
	}
}

// TestAccountNameIsPermanent: the name is the only identifier an account has, and
// it names contributor branches, so no command may change it.
func TestAccountNameIsPermanent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VOLE_CONFIG", "")
	t.Chdir(t.TempDir())

	if err := cmdInit([]string{"--dir", filepath.Join(home, ".vole")}); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := cmdAccount([]string{"create", "alice"}); err != nil {
		t.Fatalf("account create: %v", err)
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
	if a.Name != "alice" {
		t.Fatalf("account name = %q", a.Name)
	}

	for _, args := range [][]string{{"display", "alice", "Alice"}, {"rename", "alice", "bob"}} {
		err := cmdAccount(args)
		if err == nil || !strings.Contains(err.Error(), "permanent") {
			t.Fatalf("%v error = %v", args, err)
		}
	}
	if _, err := inst.Identity.Find("bob"); err == nil {
		t.Fatal("a refused rename renamed the account")
	}
}

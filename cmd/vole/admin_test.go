package main

// Where --config may appear. The flag convention (see flags.go) says options may
// come before or after arguments, and `vole admin` peels the flag out of the
// command line before dispatching. The bug this covers: the peeled value was
// handed back *ahead* of the resource's subcommand, and each resource command
// reads its subcommand from the first argument, so `vole admin --config P
// account list` accused "--config" of being a subcommand.

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge"
	"rodent.software/vole/forge/access"
)

// newInstance initialises an instance in its own directory with one account and
// returns its config path. Setup deliberately uses the spelling that already
// worked (`... create <name> --key K --config P`), so a test of the broken
// spelling cannot be the reason the fixture exists.
func newInstance(t *testing.T, account string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "vole")
	if err := cmdInit([]string{"--dir", root}); err != nil {
		t.Fatalf("init %s: %v", root, err)
	}
	cfg := filepath.Join(root, "vole.toml")
	key := writePublicKey(t)

	var createErr error
	captureStdout(t, func() error {
		createErr = cmdAccount([]string{"create", account, "--key", key, "--config", cfg})
		return createErr
	})
	if createErr != nil {
		t.Fatalf("create %s: %v", account, createErr)
	}
	return cfg
}

func TestRepoCreateTakesVisibilityInsteadOfAnOwner(t *testing.T) {
	cfg := newInstance(t, "alice")

	out := captureStdout(t, func() error {
		return cmdRepo([]string{"create", "demo", "--config", cfg})
	})
	if !strings.Contains(out, "private") {
		t.Fatalf("private create output = %q", out)
	}
	inst, err := forge.OpenPath(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer inst.Close()
	m, err := inst.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "none" || len(a.Entries) != 0 {
		t.Fatalf("no-owner private repository rules = %+v", a)
	}

	out = captureStdout(t, func() error {
		return cmdRepo([]string{"create", "readme", "--visibility", "public", "--config", cfg})
	})
	if !strings.Contains(out, "public") {
		t.Fatalf("public create output = %q", out)
	}
	m, err = inst.Repos.Open("readme")
	if err != nil {
		t.Fatal(err)
	}
	a, err = m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if a.Default != "reader" || len(a.Entries) != 0 {
		t.Fatalf("public repository rules = %+v", a)
	}

	if err := cmdRepo([]string{"create", "bad", "--visibility", "internal", "--config", cfg}); err == nil || !isUsageErr(err) {
		t.Fatalf("unknown visibility = %v, want a usage error", err)
	}
}

func writePublicKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "id.pub")
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + "\n"
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestConfigMayAppearBeforeTheSubcommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("VOLE_CONFIG", "")
	t.Chdir(t.TempDir())

	// Two instances with different accounts, so a listed name proves the flag was
	// not merely accepted but applied.
	first := newInstance(t, "alice")
	second := newInstance(t, "bob")
	var repoErr error
	captureStdout(t, func() error {
		repoErr = cmdRepo([]string{"create", "demo", "--config", first})
		return repoErr
	})
	if repoErr != nil {
		t.Fatalf("repo create: %v", repoErr)
	}
	// The repository has no owner, so name alice in its rules; the acl case below
	// then proves the flag selected the first instance rather than an empty list.
	captureStdout(t, func() error {
		return cmdACL([]string{"set-role", "demo", "alice", "admin", "--config", first})
	})

	cases := []struct {
		name string
		cmd  func([]string) error
		args []string
		want []string
		not  []string
	}{
		{
			name: "flag before the resource", cmd: cmdAdmin,
			args: []string{"--config", first, "account", "list"},
			want: []string{"alice"}, not: []string{"bob"},
		},
		{
			name: "flag before the resource, other instance", cmd: cmdAdmin,
			args: []string{"--config", second, "account", "list"},
			want: []string{"bob"}, not: []string{"alice"},
		},
		{
			name: "flag after the subcommand", cmd: cmdAdmin,
			args: []string{"account", "list", "--config", second},
			want: []string{"bob"}, not: []string{"alice"},
		},
		{
			name: "attached long value", cmd: cmdAdmin,
			args: []string{"--config=" + second, "account", "list"},
			want: []string{"bob"}, not: []string{"alice"},
		},
		{
			name: "short flag before the resource", cmd: cmdAdmin,
			args: []string{"-c", second, "account", "list"},
			want: []string{"bob"}, not: []string{"alice"},
		},
		{
			name: "attached short value", cmd: cmdAdmin,
			args: []string{"-c" + second, "account", "list"},
			want: []string{"bob"}, not: []string{"alice"},
		},
		{
			name: "legacy alias spelling", cmd: cmdAccount,
			args: []string{"--config", second, "list"},
			want: []string{"bob"}, not: []string{"alice"},
		},
		{
			name: "repo list", cmd: cmdAdmin,
			args: []string{"--config", first, "repo", "list"},
			want: []string{"demo"},
		},
		{
			name: "acl show", cmd: cmdAdmin,
			args: []string{"--config", first, "acl", "show", "demo"},
			want: []string{"alice"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var runErr error
			out := captureStdout(t, func() error {
				runErr = tc.cmd(tc.args)
				return runErr
			})
			if runErr != nil {
				t.Fatalf("%v: %v", tc.args, runErr)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Fatalf("%v did not print %q:\n%s", tc.args, want, out)
				}
			}
			for _, unwanted := range tc.not {
				if strings.Contains(out, unwanted) {
					t.Fatalf("%v printed %q from the other instance:\n%s", tc.args, unwanted, out)
				}
			}
		})
	}

	// The environment variable keeps working, and is what a command with no flag
	// still reads.
	t.Setenv("VOLE_CONFIG", second)
	var envErr error
	out := captureStdout(t, func() error {
		envErr = cmdAdmin([]string{"account", "list"})
		return envErr
	})
	if envErr != nil {
		t.Fatalf("VOLE_CONFIG: %v", envErr)
	}
	if !strings.Contains(out, "bob") || strings.Contains(out, "alice") {
		t.Fatalf("VOLE_CONFIG did not choose the second instance:\n%s", out)
	}
}

// A bot account is created with --bot. It has no browser sign-in, so the keyless
// form — which would otherwise mint an enrollment link — is refused instead of
// creating an account nobody can act as.
func TestAccountCreateCanMakeABot(t *testing.T) {
	cfg := newInstance(t, "alice")
	key := writePublicKey(t)

	var createErr error
	captureStdout(t, func() error {
		createErr = cmdAccount([]string{"create", "coding-agent", "--bot", "--key", key, "--config", cfg})
		return createErr
	})
	if createErr != nil {
		t.Fatalf("create bot: %v", createErr)
	}
	out := captureStdout(t, func() error {
		return cmdAccount([]string{"show", "coding-agent", "--config", cfg})
	})
	if !strings.Contains(out, "coding-agent") {
		t.Fatalf("show does not name the bot:\n%s", out)
	}

	// No key: refused, because the alternative is an enrollment link a bot can never
	// use. The message names what to pass.
	_, noKeyErr := captureStderrErr(t, func() error {
		return cmdAccount([]string{"create", "other-bot", "--bot", "--config", cfg})
	})
	if noKeyErr == nil {
		t.Fatal("a bot was created without a key")
	}
	if !strings.Contains(noKeyErr.Error(), "--key") {
		t.Fatalf("error = %v, want it to name --key", noKeyErr)
	}
}

func seedRepoBranch(t *testing.T, m interface {
	Git() *git.Repo
}, name string) {
	t.Helper()
	g := m.Git()
	blob, err := g.HashObject([]byte("content\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: "README"}})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(tree, "", "seed "+name)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef("refs/heads/"+name, commit); err != nil {
		t.Fatal(err)
	}
}

func TestRepoEditChangesSettings(t *testing.T) {
	cfg := newInstance(t, "alice")
	captureStdout(t, func() error {
		return cmdRepo([]string{"create", "demo", "--config", cfg})
	})
	st, err := forge.OpenPath(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m, err := st.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	seedRepoBranch(t, m, "trunk")

	out := captureStdout(t, func() error {
		return cmdRepo([]string{"edit", "demo",
			"--description", "new description",
			"--default-branch", "refs/heads/trunk",
			"--visibility", "public",
			"--config", cfg})
	})
	if !strings.Contains(out, "updated demo") {
		t.Fatalf("edit output = %q", out)
	}
	m, err = st.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "new description" || m.DefaultBranch != "trunk" || m.Git().Symref() != "trunk" || !acl.Can("", access.Read) {
		t.Fatalf("edit did not land: desc=%q branch=%q HEAD=%q default=%q", m.Description, m.DefaultBranch, m.Git().Symref(), acl.Default)
	}
	entry, err := st.Index.Get("demo")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Description != "new description" || entry.DefaultBranch != "trunk" || entry.ACLDefault != "reader" {
		t.Fatalf("index entry = %+v", entry)
	}

	// Only the field named changes; an empty description clears it without
	// disturbing the branch or visibility.
	captureStdout(t, func() error {
		return cmdRepo([]string{"edit", "demo", "--description", "", "--config", cfg})
	})
	m, err = st.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	acl, err = m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if m.Description != "" || m.DefaultBranch != "trunk" || !acl.Can("", access.Read) {
		t.Fatalf("clearing description changed other fields: desc=%q branch=%q default=%q", m.Description, m.DefaultBranch, acl.Default)
	}

	if err := cmdRepo([]string{"edit", "demo", "--config", cfg}); err == nil || !isUsageErr(err) {
		t.Fatalf("edit with no fields = %v, want a usage error", err)
	}
	if err := cmdRepo([]string{"edit", "demo", "--visibility", "internal", "--config", cfg}); err == nil || !isUsageErr(err) {
		t.Fatalf("edit with bad visibility = %v, want a usage error", err)
	}
	if err := cmdRepo([]string{"edit", "demo", "--default-branch", "vole", "--config", cfg}); err == nil {
		t.Fatal("edit accepted the metadata branch as the default")
	}
	if err := cmdRepo([]string{"edit", "demo", "--description", strings.Repeat("a", 501), "--config", cfg}); err == nil {
		t.Fatal("edit accepted an overlong description")
	}
}

func TestACLRequireReviewThreadsSetting(t *testing.T) {
	cfg := newInstance(t, "alice")
	captureStdout(t, func() error {
		return cmdRepo([]string{"create", "demo", "--config", cfg})
	})
	out := captureStdout(t, func() error {
		return cmdACL([]string{"show", "demo", "--config", cfg})
	})
	if !strings.Contains(out, "requested changes: required to be resolved before merging") {
		t.Fatalf("default ACL show = %q", out)
	}
	out = captureStdout(t, func() error {
		return cmdACL([]string{"require-review-threads", "disable", "demo", "--config", cfg})
	})
	if !strings.Contains(out, "open threads no longer block merging") {
		t.Fatalf("disable output = %q", out)
	}
	out = captureStdout(t, func() error {
		return cmdACL([]string{"show", "demo", "--config", cfg})
	})
	if !strings.Contains(out, "requested changes: open threads do not block merging") {
		t.Fatalf("disabled ACL show = %q", out)
	}
	out = captureStdout(t, func() error {
		return cmdACL([]string{"require-review-threads", "enable", "demo", "--config", cfg})
	})
	if !strings.Contains(out, "required to be resolved before merging") {
		t.Fatalf("enable output = %q", out)
	}
	if err := cmdACL([]string{"require-review-threads", "demo", "--config", cfg}); err == nil {
		t.Fatal("require-review-threads without enable/disable succeeded")
	}
}

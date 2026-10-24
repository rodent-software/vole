// Command vole is a small software forge built on git.
//
// Writes go over SSH and are authenticated by the key presented at handshake.
// The HTTP surface is read-only, so there is no password to store and no login
// to build. Administration is the CLI: if you can run vole on the box, you are
// the operator.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/rodent-software/vole/internal/access"
	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/config"
	"github.com/rodent-software/vole/internal/hook"
	"github.com/rodent-software/vole/internal/identity"
	"github.com/rodent-software/vole/internal/index"
	"github.com/rodent-software/vole/internal/issues"
	"github.com/rodent-software/vole/internal/lfs"
	"github.com/rodent-software/vole/internal/locks"
	"github.com/rodent-software/vole/internal/repo"
	"github.com/rodent-software/vole/internal/runs"
	"github.com/rodent-software/vole/internal/server"
)

const version = "0.2.0"

func main() {
	err := run(os.Args[1:])
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "vole: "+err.Error())
	if isUsageErr(err) {
		// git exits 129 for a command-line mistake, and scripts rely on it.
		os.Exit(129)
	}
	os.Exit(1)
}

func usage() {
	fmt.Fprint(os.Stderr, `vole - a small software forge built on git

Writes go over SSH, authenticated by your key. The web is read-only.

Usage:
  vole init [--dir path]
  vole serve [--config path]
  vole user create <name>
  vole user add-key --key file <name>
  vole user rm-key <name> <fingerprint>
  vole user list
  vole repo create --owner user <name> [--description text]
  vole repo list
  vole repo rename <old> <new>
  vole repo delete <name>
  vole acl show <repo>
  vole acl set <repo> <user> <none|read|write|admin>
  vole acl default <repo> <none|read|write|admin>
  vole acl protect <repo> <ref-pattern>...
  vole acl approvals <repo> <n>
  vole acl checks <repo> <on|off>
  vole issue new --title "..." [-m text | -F file] [-l label]... [-a user]...
  vole issue comment <id> [-m text | -F file]
  vole issue edit-comment|rm-comment <id> <comment-id> [-m text | -F file]
  vole issue edit <id> [--title t] [-m text | -F file] [-l label]... [-a user]... [--unassign user]...
  vole issue assign|unassign <id> <user>...
  vole issue close|reopen <id>
  vole issue list [--state open|closed|all] [-l label]... [--assignee user]... [--format fmt]
  vole issue show <id>
  vole request new --title "..." --base <branch> [--head rev] [-m text | -F file]
  vole request list [--state open|closed]
  vole request show <id>
  vole request update <id> --head <rev>
  vole release create <tag> (-m <text> | -F <file|->)
  vole release attach <tag> <file>...
  vole pages deploy|status|unpublish [--branch <name>]
  vole gc [--dry-run] [--grace duration]
  vole whoami [--id] [--remote <name>]
  vole request approve <id> [--as <user>]
  vole request close|reopen <id>
  vole runner --remote ssh://git@host:port
  vole workflow check [--dir path]
  vole workflow list [--dir path]

Options follow git convention: --long value, --long=value, -o value, -ovalue.
Options come before arguments; -- ends option parsing.
  vole index rebuild
  vole hook pre-receive
  vole version
`)
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return usageErr{msg: "no command given"}
	}
	switch args[0] {
	case "serve":
		return cmdServe(args[1:])
	case "init":
		return cmdInit(args[1:])
	case "user":
		return cmdUser(args[1:])
	case "repo":
		return cmdRepo(args[1:])
	case "acl":
		return cmdACL(args[1:])
	case "index":
		return cmdIndex(args[1:])
	case "issue":
		return cmdIssue(args[1:])
	case "request", "requests", "cr":
		return cmdRequest(args[1:])
	case "workflow":
		return cmdWorkflow(args[1:])
	case "runner":
		return cmdRunner(args[1:])
	case "hook":
		return cmdHook(args[1:])
	case "release":
		return cmdRelease(args[1:])
	case "pages":
		return cmdPages(args[1:])
	case "gc":
		return cmdGC(args[1:])
	case "whoami":
		return cmdWhoami(args[1:])
	case "version", "-v", "--version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		usage()
		return nil
	}
	usage()
	return usagef("unknown command %q", args[0])
}

// ---------- serve ----------

func cmdServe(args []string) error {
	f, err := parseFlags(args, configFlag(), flagSpec{long: "log"})
	if err != nil {
		return err
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	if f.one("log") == "debug" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)

	bin, err := os.Executable()
	if err != nil {
		return err
	}
	bin, _ = filepath.Abs(bin)

	srv, err := server.New(cfg, bin, log)
	if err != nil {
		return err
	}
	defer srv.Close()

	if n := srv.Identity.Snapshot().Count; n == 0 {
		log.Warn("no users yet; add one with: vole user create <name> && vole user add-key <name>")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.Run(ctx)
}

// ---------- init ----------

func cmdInit(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "dir", short: "d"})
	if err != nil {
		return err
	}
	dir := f.one("dir")
	if dir == "" {
		dir = "."
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "vole.toml")
	dataDir := filepath.Join(dir, "data")
	if _, err := os.Stat(path); err == nil {
		fmt.Printf("%s already exists, leaving it alone\n", path)
	} else {
		// Write an absolute data_dir so `serve` works from any working directory.
		body := strings.Replace(config.Sample(),
			`data_dir = "./data"`, fmt.Sprintf("data_dir = %q", dataDir), 1)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			return err
		}
	}

	// The instance lives in three places, and init creates all of them: config,
	// the user roster database, and the repos directory.
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.ReposDir(), 0o755); err != nil {
		return err
	}
	if err := identity.Init(cfg.UsersDB()); err != nil {
		return err
	}

	fmt.Printf("initialised in %s\n\nNext:\n  vole user create <you>\n  vole user add-key <you> -key ~/.ssh/id_ed25519.pub\n  vole repo create demo -owner <you>\n  vole serve\n", dir)
	return nil
}

// ---------- shared open ----------

type stores struct {
	cfg   *config.Config
	repos *repo.Store
	ident *identity.Store
	index *index.Store
	runs  *runs.Store
	acls  *access.Store
	locks *locks.Store
}

func openStores(cfgPath string) (*stores, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	ident, err := identity.Open(cfg.UsersDB())
	if err != nil {
		return nil, fmt.Errorf("%w\nrun `vole init` first", err)
	}
	ident.AuditPath = cfg.AuditLog()
	ix, err := index.Open(cfg.IndexDB())
	if err != nil {
		return nil, err
	}
	bin, err := os.Executable()
	if err != nil {
		ix.Close()
		return nil, err
	}
	acls, err := access.Open(cfg.UsersDB())
	if err != nil {
		ix.Close()
		return nil, err
	}
	acls.AuditPath = cfg.AuditLog()
	rs := repo.New(cfg.ReposDir(), bin, acls)
	rs.MaxInputBytes = cfg.ReceiveMaxBytes
	// An instance that stored its rules in refs/vole/acl keeps them: the CLI is often
	// the first thing run on a box after an upgrade, and `vole acl` reading nothing
	// would look like everybody lost access.
	if _, err := rs.ImportACLs(); err != nil {
		acls.Close()
		ix.Close()
		return nil, err
	}
	rn, err := runs.Open(cfg.RunsDB())
	if err != nil {
		acls.Close()
		ix.Close()
		return nil, err
	}
	lk, err := locks.Open(cfg.UsersDB())
	if err != nil {
		rn.Close()
		acls.Close()
		ix.Close()
		return nil, err
	}
	lk.AuditPath = cfg.AuditLog()
	return &stores{cfg: cfg, repos: rs, ident: ident, index: ix, runs: rn, acls: acls, locks: lk}, nil
}

func (s *stores) Close() {
	if s.locks != nil {
		s.locks.Close()
	}
	if s.acls != nil {
		s.acls.Close()
	}
	if s.runs != nil {
		s.runs.Close()
	}
	if s.index != nil {
		s.index.Close()
	}
	if s.ident != nil {
		s.ident.Close()
	}
}

// ---------- user ----------

func cmdUser(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole user create|add-key|rm-key|rename|retire|list|backup")
	}
	sub := args[0]
	f, err := parseFlags(args[1:], configFlag(), flagSpec{long: "key", short: "k"})
	if err != nil {
		return err
	}
	st, err := openStores(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()
	actor := os.Getenv("USER")

	switch sub {
	case "create":
		if len(f.rest) != 1 {
			return errors.New("usage: vole user create <name>")
		}
		a, err := st.ident.Create(f.rest[0], actor)
		if err != nil {
			return err
		}
		fmt.Printf("%s\t%s\n", a.Name, a.ID)
		fmt.Fprintln(os.Stderr, "no keys yet: this account cannot authenticate until you add one")
		return nil

	case "add-key":
		if len(f.rest) != 1 {
			return errors.New("usage: vole user add-key --key <file|-> <name|id>")
		}
		src := f.one("key")
		var line []byte
		if src == "" || src == "-" {
			line, err = io.ReadAll(os.Stdin)
		} else {
			line, err = os.ReadFile(src)
		}
		if err != nil {
			return err
		}
		fp, err := st.ident.AddKey(f.rest[0], string(line), actor)
		if err != nil {
			return err
		}
		a, _ := st.ident.Find(f.rest[0])
		fmt.Printf("added key %s for %s\n", fp, a.Name)
		return nil

	case "rm-key":
		if len(f.rest) != 2 {
			return errors.New("usage: vole user rm-key <name|id> <fingerprint>")
		}
		if err := st.ident.RemoveKey(f.rest[0], f.rest[1], actor); err != nil {
			return err
		}
		fmt.Printf("revoked %s\n", f.rest[1])
		return nil

	case "rename":
		if len(f.rest) != 2 {
			return errors.New("usage: vole user rename <name|id> <new-name>")
		}
		a, err := st.ident.Rename(f.rest[0], f.rest[1], actor)
		if err != nil {
			return err
		}
		// Access and approvals follow the id, so nothing else needs rewriting.
		fmt.Printf("%s\t%s\n", a.Name, a.ID)
		fmt.Fprintln(os.Stderr, "ACL entries and approvals refer to this id and are unaffected")
		return nil

	case "retire", "rm", "delete":
		if len(f.rest) != 1 {
			return errors.New("usage: vole user retire <name|id>")
		}
		a, err := st.ident.Retire(f.rest[0], actor)
		if err != nil {
			return err
		}
		fmt.Printf("retired %s\t%s\n", a.Name, a.ID)
		fmt.Fprintln(os.Stderr, "keys stop working within 5s; the name is never reissued")
		return nil

	case "backup":
		if len(f.rest) != 1 {
			return errors.New("usage: vole user backup <path>")
		}
		if err := st.ident.Backup(f.rest[0]); err != nil {
			return err
		}
		// Safe against a running instance: VACUUM INTO takes a read transaction,
		// so the copy cannot lose the rows still sitting in the -wal file.
		fmt.Printf("wrote %s (every account and key; nothing in it is secret)\n", f.rest[0])
		return nil

	case "list":
		all := st.ident.All()
		if len(all) == 0 {
			fmt.Println("no users")
			return nil
		}
		for _, a := range all {
			status := a.Status
			if len(a.Former) > 0 {
				status += ", formerly " + strings.Join(a.Former, ", ")
			}
			fmt.Printf("%-16s %s  %-28s keys=%d\n", a.Name, a.ID, status, len(a.Keys))
			for _, k := range a.Keys {
				fmt.Printf("  %s  %s %s\n", k.Fingerprint, k.Type, k.Comment)
			}
		}
		return nil
	}
	return fmt.Errorf("unknown user subcommand %q", sub)
}

// ---------- repo ----------

func cmdRepo(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole repo create|list|rename|delete")
	}
	sub := args[0]
	f, err := parseFlags(args[1:], configFlag(),
		flagSpec{long: "owner", short: "o"},
		flagSpec{long: "description", short: "d"})
	if err != nil {
		return err
	}
	st, err := openStores(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()

	switch sub {
	case "create":
		if len(f.rest) != 1 {
			return errors.New("usage: vole repo create <name> -owner <user>")
		}
		owner := f.one("owner")
		if owner == "" {
			return errors.New("--owner is required: it becomes the repository's first admin")
		}
		// ACLs are keyed by account id, so the owner is resolved once here and the
		// id is what gets stored; renaming the owner later changes nothing.
		ownerAccount, err := st.ident.Find(owner)
		if err != nil {
			return err
		}
		if !ownerAccount.Active() {
			return fmt.Errorf("owner %q is retired", ownerAccount.Name)
		}
		m, err := st.repos.Create(f.rest[0], ownerAccount.ID, f.one("description"))
		if err != nil {
			return err
		}
		if err := st.index.Upsert(m); err != nil {
			return err
		}
		fmt.Printf("created %s (id %s)\n", m.Name, m.ID)
		fmt.Printf("  new repos are private; publish with: vole acl default %s read\n", m.Name)
		return nil

	case "list":
		repos, err := st.repos.List()
		if err != nil {
			return err
		}
		for _, m := range repos {
			a, _ := m.ACL()
			vis := "private"
			if a.Can("", acl.Read) {
				vis = "public"
			}
			fmt.Printf("%-32s id=%s principals=%d %s\n", m.Name, m.ID, len(a.Entries), vis)
		}
		return nil

	case "rename":
		if len(f.rest) != 2 {
			return errors.New("usage: vole repo rename <old> <new>")
		}
		old, err := st.repos.Open(f.rest[0])
		if err != nil {
			return err
		}
		if err := st.repos.Rename(f.rest[0], f.rest[1]); err != nil {
			return err
		}
		_ = st.index.Remove(old.ID)
		if m, err := st.repos.Open(f.rest[1]); err == nil {
			_ = st.index.Upsert(m)
		}
		// The queue keys its rows by repository name, so it has to follow the rename or
		// the jobs become unleaseable and the cursors forget which tips were built.
		if st.runs != nil {
			if err := st.runs.RenameRepo(f.rest[0], f.rest[1]); err != nil {
				return err
			}
		}
		// Objects are served through a per-repository namespace, so it has to move too.
		// Leaving it behind would 404 every LFS fetch of the renamed repository, and the
		// objects would look like garbage to the sweep.
		if err := lfs.New(st.cfg.LFSDir(), 0).RenameRepo(f.rest[0], f.rest[1]); err != nil {
			return fmt.Errorf("renamed in the database, but the object namespace did not move: %w", err)
		}
		fmt.Printf("renamed %s -> %s\n", f.rest[0], f.rest[1])
		return nil

	case "delete":
		if len(f.rest) != 1 {
			return errors.New("usage: vole repo delete <name>")
		}
		e, _ := st.index.Get(f.rest[0])
		if err := st.repos.Delete(f.rest[0]); err != nil {
			return err
		}
		if e != nil {
			_ = st.index.Remove(e.ID)
		}
		// A queue row or a ref cursor for a repository that no longer exists is a
		// build of something nobody can clone; the queue is derived from the refs, so
		// forgetting the cursors lets a new repository of the same name start clean.
		if st.runs != nil {
			_ = st.runs.ForgetRepo(f.rest[0])
		}
		// A lock is keyed by the repository's stable id, and a lock on a repository
		// that no longer exists can never be released through the API, so nothing else
		// would ever clear it.
		if st.locks != nil && e != nil {
			_, _ = st.locks.ForgetRepo(e.ID)
		}
		fmt.Println("deleted")
		return nil
	}
	return fmt.Errorf("unknown repo subcommand %q", sub)
}

// ---------- acl ----------

func cmdACL(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole acl show|set|default|protect|checks|approvals|runners")
	}
	sub := args[0]
	f, err := parseFlags(args[1:], configFlag(),
		flagSpec{long: "add", boolean: true}, flagSpec{long: "remove", boolean: true},
		flagSpec{long: "clear", boolean: true})
	if err != nil {
		return err
	}
	st, err := openStores(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()

	if sub != "runners" && (f.has("add") || f.has("remove") || f.has("clear")) {
		return usagef("--add, --remove and --clear are for `acl runners`")
	}
	if len(f.rest) == 0 {
		return usagef("repository name required")
	}
	m, err := st.repos.Open(f.rest[0])
	if err != nil {
		return err
	}
	a, err := m.ACL()
	if err != nil {
		return err
	}

	switch sub {
	case "show":
		vis := "private"
		if a.Can("", acl.Read) {
			vis = "public"
		}
		fmt.Printf("repo:    %s (%s)\n", m.Name, vis)
		fmt.Printf("default: %s\n", a.Default)
		for _, p := range a.Principals() {
			// Entries are account ids; render the current name beside them so a
			// rename is visible without decoding ULIDs by hand.
			name := p
			if a2, err := st.ident.Find(p); err == nil {
				name = a2.Name
			}
			fmt.Printf("  %-16s %-28s %s\n", name, p, a.Entries[p])
		}
		if len(a.Protected) > 0 {
			fmt.Printf("protected: %s\n", strings.Join(a.Protected, ", "))
		}
		// Admins are implicit runners, so an empty list is not "nobody": it is
		// "nobody beyond the people who can edit this file".
		if len(a.Runners) == 0 {
			fmt.Println("runners: none named (admins may report CI results)")
		} else {
			names := make([]string, 0, len(a.Runners))
			for _, r := range a.Runners {
				names = append(names, st.ident.Name(r)+" ("+r+")")
			}
			fmt.Printf("runners: %s (admins too)\n", strings.Join(names, ", "))
		}
		return nil

	case "set":
		if len(f.rest) != 3 {
			return errors.New("usage: vole acl set <repo> <user> <none|read|write|admin>")
		}
		if _, err := acl.ParseRole(f.rest[2]); err != nil {
			return err
		}
		account, err := st.ident.Find(f.rest[1])
		if err != nil {
			return err
		}
		if err := a.SetEntry(account.ID, strings.ToLower(f.rest[2])); err != nil {
			return err
		}
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.index.Upsert(m)
		fmt.Printf("%s: %s\n", account.Name, strings.ToLower(f.rest[2]))
		return nil

	case "default":
		if len(f.rest) != 2 {
			return errors.New("usage: vole acl default <repo> <none|read|write|admin>")
		}
		if _, err := acl.ParseRole(f.rest[1]); err != nil {
			return err
		}
		a.Default = strings.ToLower(f.rest[1])
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.index.Upsert(m)
		if a.Can("", acl.Read) {
			fmt.Printf("default: %s (repo is now public: web + anonymous HTTP clone)\n", a.Default)
		} else {
			fmt.Printf("default: %s (repo is private: 404 on the web and over HTTP)\n", a.Default)
		}
		return nil

	case "protect":
		if len(f.rest) < 2 {
			return errors.New("usage: vole acl protect <repo> <ref-pattern>...")
		}
		a.Protected = f.rest[1:]
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.index.Upsert(m)
		fmt.Printf("protected: %s\n", strings.Join(a.Protected, ", "))
		return nil

	case "checks":
		if len(f.rest) != 2 {
			return errors.New("usage: vole acl checks <repo> <on|off>")
		}
		switch strings.ToLower(f.rest[1]) {
		case "on", "true", "yes", "1":
			v := true
			a.ChecksRequired = &v
		case "off", "false", "no", "0":
			v := false
			a.ChecksRequired = &v
		default:
			return fmt.Errorf("%q is not on or off", f.rest[1])
		}
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.index.Upsert(m)
		if a.RequiresChecks() {
			fmt.Println("checks: required on protected branches (a commit lands only after its CI jobs pass)")
		} else {
			fmt.Println("checks: not required; approvals alone allow a merge")
		}
		return nil

	case "runners":
		// `runners <repo>` lists the allowlist and `<name>...` replaces it, the same
		// shape as `acl protect`. `--add` and `--remove` change it one name at a time
		// and `--clear` empties it, which is how git edits a list (`config --add`,
		// `config --unset-all`, `remote set-url --add`) rather than with signs.
		edits := 0
		for _, b := range []string{"add", "remove", "clear"} {
			if f.has(b) {
				edits++
			}
		}
		if edits > 1 {
			return usagef("use one of --add, --remove or --clear")
		}
		names := f.rest[1:]
		if len(names) == 0 && !f.has("clear") {
			printRunners(st, a, m.Name)
			return nil
		}
		var next []string
		switch {
		case f.has("clear"):
			if len(names) > 0 {
				return usagef("--clear takes no names: it empties the list")
			}
			// next stays empty
		case f.has("add"), f.has("remove"):
			if len(names) == 0 {
				return usagef("--add and --remove need at least one account")
			}
			next = append(next, a.Runners...)
			for _, name := range names {
				id, err := runnerAccount(st, name)
				if err != nil {
					return err
				}
				if !f.has("remove") {
					next = append(next, id)
					continue
				}
				// `git config --unset` fails when there is nothing to unset, and so
				// does this: a revoked trust that was never granted is a mistake
				// worth hearing about.
				kept, found := next[:0], false
				for _, r := range next {
					if r == id {
						found = true
						continue
					}
					kept = append(kept, r)
				}
				if !found {
					return fmt.Errorf("%s is not a runner for %s", name, m.Name)
				}
				next = kept
			}
		default:
			for _, name := range names {
				id, err := runnerAccount(st, name)
				if err != nil {
					return err
				}
				next = append(next, id)
			}
		}
		a.SetRunners(next)
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.index.Upsert(m)
		printRunners(st, a, m.Name)
		return nil

	case "approvals":
		if len(f.rest) != 2 {
			return errors.New("usage: vole acl approvals <repo> <n>")
		}
		n, err := strconv.Atoi(f.rest[1])
		if err != nil || n < 0 {
			return fmt.Errorf("%q is not a number of approvals", f.rest[1])
		}
		a.ApprovalsRequired = &n
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.index.Upsert(m)
		if n == 0 {
			fmt.Println("approvals: 0 (protected branches are admin-only)")
		} else {
			fmt.Printf("approvals: %d required on protected branches\n", n)
		}
		return nil
	}
	return fmt.Errorf("unknown acl subcommand %q", sub)
}

// runnerAccount resolves a name or id to an account id, refusing an unknown one
// rather than writing a typo that silently permits nobody.
func runnerAccount(st *stores, name string) (string, error) {
	if name == "" {
		return "", usagef("a runner needs an account name or id")
	}
	account, err := st.ident.Find(name)
	if err != nil {
		return "", err
	}
	return account.ID, nil
}

// printRunners renders the allowlist as names with ids, and says what an empty list
// means, since "no runners" reads like "CI cannot count" rather than "admins still
// count".
func printRunners(st *stores, a *acl.ACL, repo string) {
	for _, r := range a.Runners {
		fmt.Printf("runner %-28s %s\n", r, st.ident.Name(r))
	}
	if len(a.Runners) > 0 {
		fmt.Println("(admins may also report CI results)")
		return
	}
	fmt.Printf("runners: none named; only admins may report CI results for %s\n", repo)
	for _, p := range a.Principals() {
		if a.CanReport(p) {
			fmt.Printf("  admin        %-28s %s\n", p, st.ident.Name(p))
		}
	}
}

// ---------- index ----------

func cmdIndex(args []string) error {
	if len(args) == 0 || args[0] != "rebuild" {
		return errors.New("usage: vole index rebuild")
	}
	f, err := parseFlags(args[1:], configFlag())
	if err != nil {
		return err
	}
	st, err := openStores(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()
	n, err := st.index.Rebuild(st.repos)
	if err != nil {
		return err
	}
	fmt.Printf("index rebuilt: %d repo(s)\n", n)
	// The finished half of the run queue is derived too: the records on the
	// metadata branch are the copy a clone carries, so a fresh box rebuilds the
	// run history from git rather than asking for a backup of runs.db.
	repos, err := st.repos.List()
	if err != nil {
		return err
	}
	recorded, err := st.runs.RestoreFinished(repos, issues.Ref)
	if err != nil {
		return err
	}
	fmt.Printf("runs rebuilt: %d run(s) from records on %s\n", recorded, issues.Ref)
	return nil
}

// ---------- hook ----------

// cmdHook runs inside a git push. It must never be optimistic: anything it
// cannot verify is a rejection.
func cmdHook(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole hook pre-receive|post-receive")
	}
	dir := os.Getenv("GIT_DIR")
	if dir == "" {
		dir = "."
	}
	if args[0] == "post-receive" {
		hook.PostReceive(hook.Config{
			RepoDir:   dir,
			Actor:     os.Getenv("VOLE_ACTOR"),
			ActorID:   os.Getenv("VOLE_ACTOR_ID"),
			AuditPath: os.Getenv("VOLE_AUDIT"),
			SpoolDir:  os.Getenv("VOLE_SPOOL"),
			In:        os.Stdin,
			Out:       os.Stderr,
		})
		return nil
	}
	if args[0] != "pre-receive" {
		return usagef("unknown hook %q", args[0])
	}
	maxBlob := int64(0)
	if v := os.Getenv("VOLE_MAX_BLOB"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			maxBlob = n
		}
	}
	code := hook.PreReceive(hook.Config{
		RepoDir:      dir,
		Actor:        os.Getenv("VOLE_ACTOR"),
		ActorID:      os.Getenv("VOLE_ACTOR_ID"),
		MaxBlobBytes: maxBlob,
		LFS:          lfsFromEnv(),
		LFSWarnBytes: envInt("VOLE_LFS_WARN"),
		AuditPath:    os.Getenv("VOLE_AUDIT"),
		UsersDB:      os.Getenv("VOLE_USERS_DB"),
		RunsDB:       os.Getenv("VOLE_RUNS_DB"),
		In:           os.Stdin,
		Out:          os.Stderr,
	})
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

// lfsFromEnv opens the instance's LFS store for the hook. The hook is a
// short-lived process, so an existing store is referenced, never created: a push
// must not be the reason an empty store directory appears.
func lfsFromEnv() *lfs.Store {
	dir := os.Getenv("VOLE_LFS_DIR")
	if dir == "" {
		return nil
	}
	return lfs.New(dir, envInt("VOLE_LFS_MAX"))
}

func envInt(key string) int64 {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return 0
}

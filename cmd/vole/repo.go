package main

import (
	"fmt"
	"os"

	"rodent.software/vole/forge"
	"rodent.software/vole/forge/access"
)

// ---------- repo ----------

var repoGroup = &group{
	Name:    "repo",
	Parent:  "admin",
	Summary: "create, inspect, rename, and delete repositories",
	Flags: []flagSpec{
		configFlag(),
		{long: "owner", short: "o", arg: "<account>", desc: "the account that owns the new repository and becomes its first admin"},
		{long: "description", short: "d", arg: "<text>", desc: "one line shown beside the repository"},
	},
	Subs: []subcommand{
		{Name: "create", Synopsis: "admin repo create --owner <account> <name> [--description <text>]", Flags: []string{"config", "owner", "description"}},
		{Name: "list", Synopsis: "admin repo list", Flags: []string{"config"}},
		{Name: "show", Synopsis: "admin repo show <name>", Flags: []string{"config"}},
		{Name: "rename", Synopsis: "admin repo rename <old> <new>", Flags: []string{"config"}},
		{Name: "delete", Synopsis: "admin repo delete <name>", Flags: []string{"config"}, Notes: []string{"Deleting a repository removes its refs, its metadata branch, its LFS objects and its CI history. It is audited, and there is no undo."}},
	},
	Notes: []string{"New repositories are private. The owner becomes the first admin."},
	See:   []seeAlso{{"Accounts and access", "accounts-and-access.md"}},
}

func cmdRepo(args []string) error {
	cfgPath, args, err := peelConfig(args)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(repoGroup))
		return usageErr{msg: "no repo subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(os.Stdout, renderHelpText(repoGroup))
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], repoGroup.Flags...)
	if err != nil {
		return err
	}
	if f.cfgPath == "" {
		f.cfgPath = cfgPath
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(repoGroup))
		return nil
	}
	if !hasSubcommand("admin repo", sub) {
		fmt.Fprint(os.Stderr, renderHelpText(repoGroup))
		return usagef("unknown repo subcommand %q", sub)
	}
	if err := f.checkAllowed("vole admin repo " + sub); err != nil {
		return err
	}
	st, err := forge.OpenPath(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()

	switch sub {
	case "create":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin repo create --owner <account> <name>"}
		}
		owner := f.one("owner")
		if owner == "" {
			return usageErr{msg: "--owner is required: it becomes the repository's first admin"}
		}
		// ACLs are keyed by account name, so the owner is resolved once here and
		// the name is what gets stored.
		ownerAccount, err := st.Identity.Find(owner)
		if err != nil {
			return err
		}
		if !ownerAccount.Active() {
			return fmt.Errorf("owner %q is retired", ownerAccount.Name)
		}
		m, err := st.Repos.Create(f.rest[0], ownerAccount.Name, f.one("description"))
		if err != nil {
			return err
		}
		if err := st.Index.Upsert(m); err != nil {
			return err
		}
		fmt.Printf("created %s (id %s)\n", m.Name, m.ID)
		fmt.Printf("  new repos are private; publish with: vole admin acl set-default-role %s read\n", m.Name)
		return nil

	case "list":
		if len(f.rest) > 0 {
			return usagef("unexpected argument %q", f.rest[0])
		}
		repos, err := st.Repos.List()
		if err != nil {
			return err
		}
		for _, m := range repos {
			a, _ := m.ACL()
			vis := "private"
			if a.Can("", access.Read) {
				vis = "public"
			}
			fmt.Printf("%-32s id=%s principals=%d %s\n", m.Name, m.ID, len(a.Entries), vis)
		}
		return nil

	case "show":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin repo show <name>"}
		}
		m, err := st.Repos.Open(f.rest[0])
		if err != nil {
			return fmt.Errorf("repository %q not found", f.rest[0])
		}
		a, err := m.ACL()
		if err != nil {
			return err
		}
		vis := "private"
		if a.Can("", access.Read) {
			vis = "public"
		}
		fmt.Printf("name:           %s\nid:             %s\nvisibility:     %s\ndefault branch: %s\ndescription:    %s\n",
			m.Name, m.ID, vis, m.DefaultBranch, m.Description)
		return nil

	case "rename":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin repo rename <old> <new>"}
		}
		if err := st.RenameRepo(f.rest[0], f.rest[1]); err != nil {
			return err
		}
		fmt.Printf("renamed %s -> %s\n", f.rest[0], f.rest[1])
		return nil

	case "delete":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin repo delete <name>"}
		}
		// A local admin command has no SSH identity behind it; the operator's OS
		// account is the only name there is, and it is recorded with the deletion.
		if err := st.DeleteRepo(f.rest[0], os.Getenv("USER")); err != nil {
			return err
		}
		fmt.Println("deleted")
		return nil
	}
	fmt.Fprint(os.Stderr, renderHelpText(repoGroup))
	return usagef("unknown repo subcommand %q", sub)
}

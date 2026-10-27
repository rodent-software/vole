package main

import (
	"fmt"
	"os"

	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/forge/access"
)

// ---------- repo ----------

// repoUsage is the help for the repository command group.
const repoUsage = `usage: vole admin repo <command> [options] [args]

  create --owner <account> <name> [--description <text>]
  list
  show <name>
  rename <old> <new>
  delete <name>`

func cmdRepo(args []string) error {
	cfgPath, args, err := peelConfig(args)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, repoUsage)
		return usageErr{msg: "no repo subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(os.Stdout, repoUsage)
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], configFlag(),
		flagSpec{long: "owner", short: "o"},
		flagSpec{long: "description", short: "d"})
	if err != nil {
		return err
	}
	if f.cfgPath == "" {
		f.cfgPath = cfgPath
	}
	if f.help {
		fmt.Fprintln(os.Stdout, repoUsage)
		return nil
	}
	repoFlags := map[string][]string{
		"create": {"config", "owner", "description"},
		"list":   {"config"},
		"show":   {"config"},
		"rename": {"config"},
		"delete": {"config"},
	}
	names, ok := repoFlags[sub]
	if !ok {
		fmt.Fprintln(os.Stderr, repoUsage)
		return usagef("unknown repo subcommand %q", sub)
	}
	if err := f.checkAllowed("vole admin repo "+sub, names...); err != nil {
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
	fmt.Fprintln(os.Stderr, repoUsage)
	return usagef("unknown repo subcommand %q", sub)
}

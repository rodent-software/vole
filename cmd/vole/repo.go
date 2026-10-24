package main

import (
	"errors"
	"fmt"

	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/forge/access"
)

// ---------- repo ----------

func cmdRepo(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: vole admin repo create|list|show|rename|delete")
	}
	sub := args[0]
	f, err := parseFlags(args[1:], configFlag(),
		flagSpec{long: "owner", short: "o"},
		flagSpec{long: "description", short: "d"})
	if err != nil {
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
			return errors.New("usage: vole admin repo create <name> -owner <user>")
		}
		owner := f.one("owner")
		if owner == "" {
			return errors.New("--owner is required: it becomes the repository's first admin")
		}
		// ACLs are keyed by account id, so the owner is resolved once here and the
		// id is what gets stored; renaming the owner later changes nothing.
		ownerAccount, err := st.Identity.Find(owner)
		if err != nil {
			return err
		}
		if !ownerAccount.Active() {
			return fmt.Errorf("owner %q is retired", ownerAccount.Name)
		}
		m, err := st.Repos.Create(f.rest[0], ownerAccount.ID, f.one("description"))
		if err != nil {
			return err
		}
		if err := st.Index.Upsert(m); err != nil {
			return err
		}
		fmt.Printf("created %s (id %s)\n", m.Name, m.ID)
		fmt.Printf("  new repos are private; publish with: vole admin acl default %s read\n", m.Name)
		return nil

	case "list":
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
			return errors.New("usage: vole admin repo show <name>")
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
			return errors.New("usage: vole admin repo rename <old> <new>")
		}
		if err := st.RenameRepo(f.rest[0], f.rest[1]); err != nil {
			return err
		}
		fmt.Printf("renamed %s -> %s\n", f.rest[0], f.rest[1])
		return nil

	case "delete":
		if len(f.rest) != 1 {
			return errors.New("usage: vole admin repo delete <name>")
		}
		if err := st.DeleteRepo(f.rest[0]); err != nil {
			return err
		}
		fmt.Println("deleted")
		return nil
	}
	return fmt.Errorf("unknown repo subcommand %q", sub)
}

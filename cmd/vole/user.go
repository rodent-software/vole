package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rodent-software/vole/forge"
)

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
	st, err := forge.OpenPath(f.cfgPath)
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
		a, err := st.Identity.Create(f.rest[0], actor)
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
		fp, err := st.Identity.AddKey(f.rest[0], string(line), actor)
		if err != nil {
			return err
		}
		a, _ := st.Identity.Find(f.rest[0])
		fmt.Printf("added key %s for %s\n", fp, a.Name)
		return nil

	case "rm-key":
		if len(f.rest) != 2 {
			return errors.New("usage: vole user rm-key <name|id> <fingerprint>")
		}
		if err := st.Identity.RemoveKey(f.rest[0], f.rest[1], actor); err != nil {
			return err
		}
		fmt.Printf("revoked %s\n", f.rest[1])
		return nil

	case "rename":
		if len(f.rest) != 2 {
			return errors.New("usage: vole user rename <name|id> <new-name>")
		}
		a, err := st.Identity.Rename(f.rest[0], f.rest[1], actor)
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
		a, err := st.Identity.Retire(f.rest[0], actor)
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
		if err := st.Identity.Backup(f.rest[0]); err != nil {
			return err
		}
		// Safe against a running instance: VACUUM INTO takes a read transaction,
		// so the copy cannot lose the rows still sitting in the -wal file.
		fmt.Printf("wrote %s (every account and key; nothing in it is secret)\n", f.rest[0])
		return nil

	case "list":
		all := st.Identity.All()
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

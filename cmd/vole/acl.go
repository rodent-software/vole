package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/forge/access"
)

// ---------- acl ----------

// aclUsage is the help for the access-control command group.
const aclUsage = `usage: vole admin acl <command> [options] [args]

  show <repo>
  set <repo> <user> <none|read|contributor|maintain|admin>
  default <repo> <none|read|contributor|maintain|admin>
  protect <repo> <ref-pattern>...
  approvals <repo> <n>
  checks <repo> <on|off>
  runners <repo> [<user>...] [--add <user> | --remove <user> | --clear]`

func cmdACL(args []string) error {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, aclUsage)
		return usageErr{msg: "no acl subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(os.Stdout, aclUsage)
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], configFlag(),
		flagSpec{long: "add", boolean: true}, flagSpec{long: "remove", boolean: true},
		flagSpec{long: "clear", boolean: true})
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, aclUsage)
		return nil
	}
	aclFlags := map[string][]string{
		"show":      {"config"},
		"set":       {"config"},
		"default":   {"config"},
		"protect":   {"config"},
		"checks":    {"config"},
		"approvals": {"config"},
		"runners":   {"config", "add", "remove", "clear"},
	}
	names, ok := aclFlags[sub]
	if !ok {
		fmt.Fprintln(os.Stderr, aclUsage)
		return usagef("unknown acl subcommand %q", sub)
	}
	if err := f.checkAllowed("vole admin acl "+sub, names...); err != nil {
		return err
	}
	st, err := forge.OpenPath(f.cfgPath)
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
	m, err := st.Repos.Open(f.rest[0])
	if err != nil {
		return err
	}
	a, err := m.ACL()
	if err != nil {
		return err
	}

	switch sub {
	case "show":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin acl show <repo>"}
		}
		vis := "private"
		if a.Can("", access.Read) {
			vis = "public"
		}
		fmt.Printf("repo:    %s (%s)\n", m.Name, vis)
		fmt.Printf("default: %s\n", a.Default)
		for _, p := range a.Principals() {
			// Entries are account ids; render the fixed name beside them — with the
			// display label when there is one — so the list is readable without
			// decoding ULIDs by hand.
			name := p
			if a2, err := st.Identity.Find(p); err == nil {
				name = a2.Name
				if a2.Display != "" {
					name = a2.Display + " (" + a2.Name + ")"
				}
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
				names = append(names, st.Identity.Label(r)+" ("+r+")")
			}
			fmt.Printf("runners: %s (admins too)\n", strings.Join(names, ", "))
		}
		return nil

	case "set":
		if len(f.rest) != 3 {
			return usageErr{msg: "usage: vole admin acl set <repo> <user> <none|read|contributor|maintain|admin>"}
		}
		role, err := access.ParseRole(f.rest[2])
		if err != nil {
			return err
		}
		account, err := st.Identity.Find(f.rest[1])
		if err != nil {
			return err
		}
		if err := a.SetEntry(account.ID, role.String()); err != nil {
			return err
		}
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.Index.Upsert(m)
		fmt.Printf("%s: %s\n", account.Name, role.String())
		return nil

	case "default":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin acl default <repo> <none|read|contributor|maintain|admin>"}
		}
		role, err := access.ParseRole(f.rest[1])
		if err != nil {
			return err
		}
		a.Default = role.String()
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.Index.Upsert(m)
		if a.Can("", access.Read) {
			fmt.Printf("default: %s (repo is now public: web + anonymous HTTP clone)\n", a.Default)
		} else {
			fmt.Printf("default: %s (repo is private: 404 on the web and over HTTP)\n", a.Default)
		}
		return nil

	case "protect":
		if len(f.rest) < 2 {
			return usageErr{msg: "usage: vole admin acl protect <repo> <ref-pattern>..."}
		}
		a.Protected = f.rest[1:]
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.Index.Upsert(m)
		fmt.Printf("protected: %s\n", strings.Join(a.Protected, ", "))
		return nil

	case "checks":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin acl checks <repo> <on|off>"}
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
		_ = st.Index.Upsert(m)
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
		_ = st.Index.Upsert(m)
		printRunners(st, a, m.Name)
		return nil

	case "approvals":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin acl approvals <repo> <n>"}
		}
		n, err := strconv.Atoi(f.rest[1])
		if err != nil || n < 0 {
			return fmt.Errorf("%q is not a number of approvals", f.rest[1])
		}
		a.ApprovalsRequired = &n
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.Index.Upsert(m)
		if n == 0 {
			fmt.Println("approvals: 0 (protected branches are admin-only)")
		} else {
			fmt.Printf("approvals: %d required on protected branches\n", n)
		}
		return nil
	}
	fmt.Fprintln(os.Stderr, aclUsage)
	return usagef("unknown acl subcommand %q", sub)
}

// runnerAccount resolves a name or id to an account id, refusing an unknown one
// rather than writing a typo that silently permits nobody.
func runnerAccount(st *forge.Instance, name string) (string, error) {
	if name == "" {
		return "", usagef("a runner needs an account name or id")
	}
	account, err := st.Identity.Find(name)
	if err != nil {
		return "", err
	}
	return account.ID, nil
}

// printRunners renders the allowlist as names with ids, and says what an empty list
// means, since "no runners" reads like "CI cannot count" rather than "admins still
// count".
func printRunners(st *forge.Instance, a *access.ACL, repo string) {
	for _, r := range a.Runners {
		fmt.Printf("runner %-28s %s\n", r, st.Identity.Label(r))
	}
	if len(a.Runners) > 0 {
		fmt.Println("(admins may also report CI results)")
		return
	}
	fmt.Printf("runners: none named; only admins may report CI results for %s\n", repo)
	for _, p := range a.Principals() {
		if a.CanReport(p) {
			fmt.Printf("  admin        %-28s %s\n", p, st.Identity.Label(p))
		}
	}
}

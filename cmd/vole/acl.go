package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"rodent.software/vole/forge"
	"rodent.software/vole/forge/access"
)

// ---------- acl ----------

// aclUsage is the help for the access-control command group.
var aclGroup = &group{
	Name:    "acl",
	Parent:  "admin",
	Summary: "repository access rules: roles, approvals, checks, and protected refs",
	Flags:   []flagSpec{configFlag()},
	Subs: []subcommand{
		{Name: "show", Synopsis: "admin acl show <repo>", Flags: []string{"config"}},
		{Name: "set-role", Synopsis: "admin acl set-role <repo> <account> <none|read|contribute|maintain|admin>", Flags: []string{"config"}},
		{Name: "set-default-role", Synopsis: "admin acl set-default-role <repo> <none|read|contribute|maintain|admin>", Flags: []string{"config"}},
		{Name: "set-approvals", Synopsis: "admin acl set-approvals <repo> <n>", Flags: []string{"config"}, Notes: []string{"How many approvals landing a change request needs."}},
		{Name: "checks enable", Synopsis: "admin acl checks enable <repo>", Flags: []string{"config"}},
		{Name: "checks disable", Synopsis: "admin acl checks disable <repo>", Flags: []string{"config"}},
		{Name: "require-issues enable", Synopsis: "admin acl require-issues enable <repo>", Flags: []string{"config"}, Notes: []string{"Makes a linked issue mandatory when a new change request is opened."}},
		{Name: "require-issues disable", Synopsis: "admin acl require-issues disable <repo>", Flags: []string{"config"}},
		{Name: "protect list", Synopsis: "admin acl protect list <repo>", Flags: []string{"config"}},
		{Name: "protect add", Synopsis: "admin acl protect add <repo> <ref-pattern>...", Flags: []string{"config"}},
		{Name: "protect remove", Synopsis: "admin acl protect remove <repo> <ref-pattern>...", Flags: []string{"config"}},
		{Name: "protect set", Synopsis: "admin acl protect set <repo> <ref-pattern>...", Flags: []string{"config"}},
		{Name: "protect clear", Synopsis: "admin acl protect clear <repo>", Flags: []string{"config"}},
		{Name: "runners list", Synopsis: "admin acl runners list <repo>", Flags: []string{"config"}},
		{Name: "runners add", Synopsis: "admin acl runners add <repo> <account>...", Flags: []string{"config"}},
		{Name: "runners remove", Synopsis: "admin acl runners remove <repo> <account>...", Flags: []string{"config"}},
		{Name: "runners set", Synopsis: "admin acl runners set <repo> <account>...", Flags: []string{"config"}},
		{Name: "runners clear", Synopsis: "admin acl runners clear <repo>", Flags: []string{"config"}},
	},
	Notes: []string{
		"`set-role` and `set-default-role` accept `none` to remove access. `protect set`\n" +
			"and `runners set` replace the whole list; the `add` and `remove` forms change one\n" +
			"entry at a time.",
		"A protected ref pattern is either an exact ref (`refs/heads/main`) or a ref\n" +
			"prefix ending in one `*` (`refs/heads/release/*`), the two shapes the hook\n" +
			"understands. `protect add` and `protect set` refuse anything else, because a\n" +
			"pattern that can never match would leave the branch open while `acl show`\n" +
			"listed it as protected.",
	},
	See: []seeAlso{
		{"Accounts and access", "accounts-and-access.md"},
		{"Runners", "runner.md#who-can-run-jobs-and-report-results"},
	},
}

func cmdACL(args []string) error {
	cfgPath, args, err := peelConfig(args)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(aclGroup))
		return usageErr{msg: "no acl subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(os.Stdout, renderHelpText(aclGroup))
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], configFlag())
	if err != nil {
		return err
	}
	if f.cfgPath == "" {
		f.cfgPath = cfgPath
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(aclGroup))
		return nil
	}
	switch sub {
	case "show", "set-role", "set-default-role", "set-approvals",
		"checks", "require-issues", "protect", "runners":
	default:
		fmt.Fprint(os.Stderr, renderHelpText(aclGroup))
		return usagef("unknown acl subcommand %q", sub)
	}
	if !hasSubcommand("admin acl", sub) {
		fmt.Fprint(os.Stderr, renderHelpText(aclGroup))
		return usagef("unknown acl subcommand %q", sub)
	}
	if err := f.checkAllowed("vole admin acl " + sub); err != nil {
		return err
	}

	var (
		repo      string
		action    string
		account   string
		role      access.Role
		approvals int
		values    []string
	)
	switch sub {
	case "show":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin acl show <repo>"}
		}
		repo = f.rest[0]

	case "set-role":
		if len(f.rest) != 3 {
			return usageErr{msg: "usage: vole admin acl set-role <repo> <account> <none|read|contribute|maintain|admin>"}
		}
		repo, account = f.rest[0], f.rest[1]
		role, err = access.ParseRole(f.rest[2])
		if err != nil {
			return err
		}

	case "set-default-role":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin acl set-default-role <repo> <none|read|contribute|maintain|admin>"}
		}
		repo = f.rest[0]
		role, err = access.ParseRole(f.rest[1])
		if err != nil {
			return err
		}

	case "set-approvals":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin acl set-approvals <repo> <n>"}
		}
		repo = f.rest[0]
		approvals, err = strconv.Atoi(f.rest[1])
		if err != nil || approvals < 0 {
			return fmt.Errorf("%q is not a number of approvals", f.rest[1])
		}

	case "checks":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin acl checks enable|disable <repo>"}
		}
		action, repo = f.rest[0], f.rest[1]
		if action != "enable" && action != "disable" {
			return usagef("checks takes enable or disable, not %q", action)
		}

	case "require-issues":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin acl require-issues enable|disable <repo>"}
		}
		action, repo = f.rest[0], f.rest[1]
		if action != "enable" && action != "disable" {
			return usagef("require-issues takes enable or disable, not %q", action)
		}

	case "protect", "runners":
		if len(f.rest) < 2 {
			return usageErr{msg: fmt.Sprintf("usage: vole admin acl %s list|add|remove|set|clear <repo> ...", sub)}
		}
		action, repo, values = f.rest[0], f.rest[1], f.rest[2:]
		switch action {
		case "list", "clear":
			if len(values) > 0 {
				return usagef("acl %s %s takes only a repository", sub, action)
			}
		case "add", "remove", "set":
			if len(values) == 0 {
				if sub == "protect" {
					return usagef("acl protect %s needs at least one ref pattern", action)
				}
				return usagef("acl runners %s needs at least one account", action)
			}
		default:
			return usagef("unknown acl %s command %q", sub, action)
		}
	}

	st, err := forge.OpenPath(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()

	m, err := st.Repos.Open(repo)
	if err != nil {
		return err
	}
	a, err := m.ACL()
	if err != nil {
		return err
	}
	save := func() error {
		if err := m.SetACL(a, os.Getenv("USER")); err != nil {
			return err
		}
		_ = st.Index.Upsert(m)
		return nil
	}

	switch sub {
	case "show":
		vis := "private"
		if a.Can("", access.Read) {
			vis = "public"
		}
		fmt.Printf("repo:    %s (%s)\n", m.Name, vis)
		fmt.Printf("default: %s\n", a.Default)
		for _, p := range a.Principals() {
			fmt.Printf("  %-32s %s\n", p, a.Entries[p])
		}
		if len(a.Protected) > 0 {
			fmt.Printf("protected: %s\n", strings.Join(a.Protected, ", "))
		}
		if a.RequiresLinkedIssue() {
			fmt.Println("linked issues: required for new change requests")
		} else {
			fmt.Println("linked issues: optional for new change requests")
		}
		// Admins are implicit runners, so an empty list is not "nobody": it is
		// "nobody beyond the people who can edit this file".
		if len(a.Runners) == 0 {
			fmt.Println("runners: none named (admins may report CI results)")
		} else {
			fmt.Printf("runners: %s (admins too)\n", strings.Join(a.Runners, ", "))
		}
		return nil

	case "set-role":
		accountRec, err := st.Identity.Find(account)
		if err != nil {
			return err
		}
		if err := a.SetEntry(accountRec.Name, role.String()); err != nil {
			return err
		}
		if err := save(); err != nil {
			return err
		}
		fmt.Printf("%s: %s\n", accountRec.Name, role.String())
		return nil

	case "set-default-role":
		a.Default = role.String()
		if err := save(); err != nil {
			return err
		}
		if a.Can("", access.Read) {
			fmt.Printf("default: %s (repo is now public: web + anonymous HTTP clone)\n", a.Default)
		} else {
			fmt.Printf("default: %s (repo is private: 404 on the web and over HTTP)\n", a.Default)
		}
		return nil

	case "set-approvals":
		a.ApprovalsRequired = &approvals
		if err := save(); err != nil {
			return err
		}
		if approvals == 0 {
			fmt.Println("approvals: 0 (protected branches are admin-only)")
		} else {
			fmt.Printf("approvals: %d required on protected branches\n", approvals)
		}
		return nil

	case "checks":
		v := action == "enable"
		a.ChecksRequired = &v
		if err := save(); err != nil {
			return err
		}
		if a.RequiresChecks() {
			fmt.Println("checks: required on protected branches (a commit lands only after its CI jobs pass)")
		} else {
			fmt.Println("checks: not required; approvals alone allow a merge")
		}
		return nil

	case "require-issues":
		a.RequireLinkedIssue = action == "enable"
		if err := save(); err != nil {
			return err
		}
		if a.RequiresLinkedIssue() {
			fmt.Println("linked issues: required when a change request is opened")
		} else {
			fmt.Println("linked issues: no longer required for new change requests")
		}
		return nil

	case "protect":
		if action == "list" {
			printProtected(a, m.Name)
			return nil
		}
		// A pattern IsProtected cannot match protects nothing, so it is refused
		// before it is stored and echoed back by `acl show` as if it worked.
		if action == "add" || action == "set" {
			if err := access.ValidateProtectedPatterns(values); err != nil {
				return err
			}
		}
		switch action {
		case "clear":
			a.Protected = nil
		case "set":
			a.Protected = append([]string(nil), values...)
		case "add":
			for _, pattern := range values {
				found := false
				for _, existing := range a.Protected {
					if existing == pattern {
						found = true
						break
					}
				}
				if !found {
					a.Protected = append(a.Protected, pattern)
				}
			}
		case "remove":
			next := append([]string(nil), a.Protected...)
			for _, pattern := range values {
				kept := make([]string, 0, len(next))
				found := false
				for _, existing := range next {
					if existing == pattern {
						found = true
						continue
					}
					kept = append(kept, existing)
				}
				if !found {
					return fmt.Errorf("%q is not protected for %s", pattern, m.Name)
				}
				next = kept
			}
			a.Protected = next
		}
		if err := save(); err != nil {
			return err
		}
		printProtected(a, m.Name)
		return nil

	case "runners":
		if action == "list" {
			printRunners(st, a, m.Name)
			return nil
		}
		var next []string
		switch action {
		case "clear":
			// next stays empty
		case "set":
			next = make([]string, 0, len(values))
			for _, name := range values {
				id, err := runnerAccount(st, name)
				if err != nil {
					return err
				}
				next = append(next, id)
			}
		case "add":
			next = append(next, a.Runners...)
			for _, name := range values {
				id, err := runnerAccount(st, name)
				if err != nil {
					return err
				}
				next = append(next, id)
			}
		case "remove":
			next = append(next, a.Runners...)
			for _, name := range values {
				id, err := runnerAccount(st, name)
				if err != nil {
					return err
				}
				// Removing trust that was never granted is a mistake worth hearing
				// about, the way `git config --unset` refuses a key that is not set.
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
		}
		a.SetRunners(next)
		if err := save(); err != nil {
			return err
		}
		printRunners(st, a, m.Name)
		return nil
	}

	fmt.Fprint(os.Stderr, renderHelpText(aclGroup))
	return usagef("unknown acl subcommand %q", sub)
}

// runnerAccount resolves an account name, refusing an unknown one
// rather than writing a typo that silently permits nobody.
func runnerAccount(st *forge.Instance, name string) (string, error) {
	if name == "" {
		return "", usagef("a runner needs an account name")
	}
	account, err := st.Identity.Find(name)
	if err != nil {
		return "", err
	}
	return account.Name, nil
}

// printProtected renders the protected-ref list and makes an empty list explicit:
// an empty list is a policy, not missing output.
func printProtected(a *access.ACL, repo string) {
	if len(a.Protected) == 0 {
		fmt.Printf("protected: none for %s\n", repo)
		return
	}
	fmt.Printf("protected: %s\n", strings.Join(a.Protected, ", "))
}

// printRunners renders the allowlist as names with ids, and says what an empty list
// means, since "no runners" reads like "CI cannot count" rather than "admins still
// count".
func printRunners(st *forge.Instance, a *access.ACL, repo string) {
	for _, r := range a.Runners {
		fmt.Printf("runner %s\n", r)
	}
	if len(a.Runners) > 0 {
		fmt.Println("(admins may also report CI results)")
		return
	}
	fmt.Printf("runners: none named; only admins may report CI results for %s\n", repo)
	for _, p := range a.Principals() {
		if a.CanReport(p) {
			fmt.Printf("  admin        %s\n", p)
		}
	}
}

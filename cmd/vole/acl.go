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
	Summary: "repository access rules: roles, approvals, checks, protected refs, and path merge rules",
	Flags:   []flagSpec{configFlag()},
	Subs: []subcommand{
		{Name: "show", Synopsis: "admin acl show <repo>", Flags: []string{"config"}},
		{Name: "set-role", Synopsis: "admin acl set-role <repo> <account> <none|reader|contributor|runner|maintainer|admin>", Flags: []string{"config"}},
		{Name: "set-default-role", Synopsis: "admin acl set-default-role <repo> <none|reader|contributor|runner|maintainer|admin>", Flags: []string{"config"}},
		{Name: "set-approvals", Synopsis: "admin acl set-approvals <repo> <n>", Flags: []string{"config"}, Notes: []string{"How many approvals landing a change request needs."}},
		{Name: "checks enable", Synopsis: "admin acl checks enable <repo>", Flags: []string{"config"}},
		{Name: "checks disable", Synopsis: "admin acl checks disable <repo>", Flags: []string{"config"}},
		{Name: "require-issues enable", Synopsis: "admin acl require-issues enable <repo>", Flags: []string{"config"}, Notes: []string{"Makes a linked issue mandatory when a new change request is opened."}},
		{Name: "require-issues disable", Synopsis: "admin acl require-issues disable <repo>", Flags: []string{"config"}},
		{Name: "require-review-threads enable", Synopsis: "admin acl require-review-threads enable <repo>", Flags: []string{"config"}, Notes: []string{"Makes resolving every review thread mandatory before a change request can be merged."}},
		{Name: "require-review-threads disable", Synopsis: "admin acl require-review-threads disable <repo>", Flags: []string{"config"}},
		{Name: "protect list", Synopsis: "admin acl protect list <repo>", Flags: []string{"config"}},
		{Name: "protect add", Synopsis: "admin acl protect add <repo> <ref-pattern>...", Flags: []string{"config"}},
		{Name: "protect remove", Synopsis: "admin acl protect remove <repo> <ref-pattern>...", Flags: []string{"config"}},
		{Name: "protect set", Synopsis: "admin acl protect set <repo> <ref-pattern>...", Flags: []string{"config"}},
		{Name: "protect clear", Synopsis: "admin acl protect clear <repo>", Flags: []string{"config"}},
		{Name: "path list", Synopsis: "admin acl path list <repo>", Flags: []string{"config"}},
		{Name: "path add", Synopsis: "admin acl path add <repo> <rule>...", Flags: []string{"config"}},
		{Name: "path remove", Synopsis: "admin acl path remove <repo> <pattern>...", Flags: []string{"config"}},
		{Name: "path set", Synopsis: "admin acl path set <repo> <rule>...", Flags: []string{"config"}},
		{Name: "path clear", Synopsis: "admin acl path clear <repo>", Flags: []string{"config"}},
	},
	Notes: []string{
		"`set-role` and `set-default-role` accept `none` to remove access. `protect set`\n" +
			"replaces the whole list; the `add` and `remove` forms change one entry at a time.",
		"A protected ref pattern is either an exact ref (`refs/heads/main`) or a ref\n" +
			"prefix ending in one `*` (`refs/heads/release/*`), the two shapes the hook\n" +
			"understands. `protect add` and `protect set` refuse anything else, because a\n" +
			"pattern that can never match would leave the branch open while `acl show`\n" +
			"listed it as protected.",
		"A path merge rule is one quoted argument in the form\n" +
			"`<pattern> [approvals=<n> | approvers=<a,b>] [role=<maintainer|admin>] [human]`.\n" +
			"`*`, `?` and character classes match inside one path segment; a whole `**`\n" +
			"segment matches any number of segments. Rules add approvals to protected-branch\n" +
			"landings and every matching rule must be satisfied. `human` refuses bot\n" +
			"accounts as approvers for that rule.",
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
		"checks", "require-issues", "require-review-threads", "protect", "path":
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
			return usageErr{msg: "usage: vole admin acl set-role <repo> <account> <none|reader|contributor|runner|maintainer|admin>"}
		}
		repo, account = f.rest[0], f.rest[1]
		role, err = access.ParseRole(f.rest[2])
		if err != nil {
			return err
		}

	case "set-default-role":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin acl set-default-role <repo> <none|reader|contributor|runner|maintainer|admin>"}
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

	case "require-review-threads":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin acl require-review-threads enable|disable <repo>"}
		}
		action, repo = f.rest[0], f.rest[1]
		if action != "enable" && action != "disable" {
			return usagef("require-review-threads takes enable or disable, not %q", action)
		}

	case "protect":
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
				return usagef("acl protect %s needs at least one ref pattern", action)
			}
		default:
			return usagef("unknown acl %s command %q", sub, action)
		}

	case "path":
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
				return usagef("acl path %s needs at least one path rule or pattern", action)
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
		for _, r := range a.PathRules {
			fmt.Printf("path rule: %s\n", access.FormatPathRule(r))
		}
		if a.RequiresLinkedIssue() {
			fmt.Println("linked issues: required for new change requests")
		} else {
			fmt.Println("linked issues: optional for new change requests")
		}
		if a.RequiresResolvedFindings() {
			fmt.Println("requested changes: required to be resolved before merging")
		} else {
			fmt.Println("requested changes: open threads do not block merging")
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

	case "require-review-threads":
		v := action == "enable"
		a.RequireResolvedFindings = &v
		if err := save(); err != nil {
			return err
		}
		if a.RequiresResolvedFindings() {
			fmt.Println("requested changes: required to be resolved before merging")
		} else {
			fmt.Println("requested changes: open threads no longer block merging")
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

	case "path":
		if action == "list" {
			printPathRules(a, m.Name)
			return nil
		}
		next := append([]access.PathRule(nil), a.PathRules...)
		switch action {
		case "clear":
			next = nil
		case "set":
			next = next[:0]
			for _, line := range values {
				rule, err := access.ParsePathRuleLine(line)
				if err != nil {
					return err
				}
				next = append(next, rule)
			}
		case "add":
			for _, line := range values {
				rule, err := access.ParsePathRuleLine(line)
				if err != nil {
					return err
				}
				next = append(next, rule)
			}
		case "remove":
			for _, pattern := range values {
				kept := make([]access.PathRule, 0, len(next))
				found := false
				for _, rule := range next {
					if rule.Pattern == pattern {
						found = true
						continue
					}
					kept = append(kept, rule)
				}
				if !found {
					return fmt.Errorf("%q has no path rule for %s", m.Name, pattern)
				}
				next = kept
			}
		}
		normalized, err := access.NormalizePathRules(next)
		if err != nil {
			return err
		}
		a.PathRules = normalized
		if err := save(); err != nil {
			return err
		}
		printPathRules(a, m.Name)
		return nil
	}

	fmt.Fprint(os.Stderr, renderHelpText(aclGroup))
	return usagef("unknown acl subcommand %q", sub)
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

func printPathRules(a *access.ACL, repo string) {
	if len(a.PathRules) == 0 {
		fmt.Printf("path rules: none for %s\n", repo)
		return
	}
	for _, r := range a.PathRules {
		fmt.Printf("path rule: %s\n", access.FormatPathRule(r))
	}
}

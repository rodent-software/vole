package main

// `vole whoami` is the one command that answers "which account am I", and the
// answer comes from the instance rather than from git config. Before it existed,
// every metadata write stamped a name guessed from `user.name`, which on an
// ordinary developer machine is "Keenan Nemetz" and sanitises to `keenan-nemetz`
// — a name no account holds, shown on the web as the author of the issue and
// accepted by the assignee rule because that rule only checks the shape.

import (
	"fmt"
	"os"

	"rodent.software/vole/client"
)

var whoamiGroup = &group{
	Name:    "whoami",
	Summary: "ask the instance which account your key belongs to",
	Flags: []flagSpec{
		{long: "remote", arg: "<name>", desc: "the remote naming the instance (name or ssh:// URL); default origin"},
		{long: "role", boolean: true, desc: "print the effective role on this repository instead of the name"},
	},
	Subs: []subcommand{{
		Synopsis: "whoami [--remote <name>] [--role]",
		Flags:    []string{"remote", "role"},
		Notes: []string{
			"Asks the instance which account the SSH key you push with belongs to. That\n" +
				"mapping exists only on the instance; git config holds a name somebody typed.",
			"With --role, prints the effective role that account holds on the repository\n" +
				"named by the remote, instead of the account name.",
		},
	}},
	See: []seeAlso{{"Accounts and access", "accounts-and-access.md#remote-administration"}},
}

func cmdWhoami(args []string) error {
	f, err := parseFlags(args, whoamiGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(whoamiGroup))
		return nil
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
	dir, err := client.CurrentGitDir()
	if err != nil {
		return err
	}
	remote := f.one("remote")
	if remote == "" {
		remote = "origin"
	}
	if f.bools["role"] {
		r, err := client.AskRole(dir, remote)
		if err != nil {
			return err
		}
		fmt.Println(r)
		return nil
	}
	a, err := client.AskIdentity(dir, remote)
	if err != nil {
		return err
	}
	fmt.Println(a.Name)
	return nil
}

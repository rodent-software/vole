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

	"github.com/rodent-software/vole/client"
)

func whoamiUsage() string {
	return `usage: vole whoami [--id] [--remote <name>]

Asks the instance which account the SSH key you push with belongs to. That
mapping exists only on the instance; git config holds a name somebody typed.

  --id       print the stable account id instead of the name
  --remote   the remote naming the instance (name or ssh:// URL); default origin`
}

func cmdWhoami(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "id", boolean: true}, flagSpec{long: "remote"})
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stderr, whoamiUsage())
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
	a, err := client.AskIdentity(dir, remote)
	if err != nil {
		return err
	}
	if f.has("id") {
		fmt.Println(a.ID)
		return nil
	}
	fmt.Println(a.Name)
	return nil
}

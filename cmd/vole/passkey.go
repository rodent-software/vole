package main

import (
	"fmt"
	"os"
	"time"

	"rodent.software/vole/client"
)

var passkeyGroup = &group{
	Name:    "passkey",
	Summary: "create an enrollment link for a passkey on another device",
	Flags: []flagSpec{
		{long: "remote", arg: "<name>", desc: "the remote naming the instance (default origin)"},
	},
	Subs: []subcommand{{
		Name:     "enroll",
		Synopsis: "passkey enroll [--remote <name>]",
		Flags:    []string{"remote"},
		Notes: []string{
			"Prints a one-time link for adding a passkey to the account the SSH key belongs to.\n" +
				"Open the link on the new device and create a passkey there; existing passkeys stay\n" +
				"valid. The link works once and expires after 15 minutes. Bot accounts and per-run\n" +
				"workflow credentials cannot create enrollment links.",
		},
	}},
	See: []seeAlso{{"Accounts and access", "accounts-and-access.md#adding-a-passkey-on-another-device"}},
}

func cmdPasskey(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(passkeyGroup))
		return usageErr{msg: "no passkey subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(os.Stdout, renderHelpText(passkeyGroup))
		return nil
	}
	sub := args[0]
	if sub != "enroll" {
		fmt.Fprint(os.Stderr, renderHelpText(passkeyGroup))
		return usagef("unknown passkey subcommand %q", sub)
	}
	f, err := parseFlags(args[1:], passkeyGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(passkeyGroup))
		return nil
	}
	if err := f.checkAllowed("vole passkey " + sub); err != nil {
		return err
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
	e, err := client.EnrollPasskey(dir, remote)
	if err != nil {
		return err
	}
	fmt.Printf("enrollment: %s\nexpires:    %s\n", e.Link, e.Expires.Format(time.RFC3339))
	fmt.Fprintln(os.Stderr, "open this link on the new device; it works once and adds a passkey without removing existing ones")
	return nil
}

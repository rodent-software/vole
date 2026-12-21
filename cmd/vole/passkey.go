package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"rodent.software/vole/client"
	"rodent.software/vole/internal/qrcode"
)

var passkeyGroup = &group{
	Name:    "passkey",
	Summary: "create an enrollment link for a passkey on another device",
	Flags: []flagSpec{
		{long: "qr", boolean: true, desc: "print a scannable QR code for the enrollment link"},
		{long: "remote", arg: "<name>", desc: "the remote naming the instance (default origin)"},
	},
	Subs: []subcommand{{
		Name:     "enroll",
		Synopsis: "passkey enroll [--qr] [--remote <name>]",
		Flags:    []string{"qr", "remote"},
		Notes: []string{
			"Prints a one-time link for adding a passkey to the account the SSH key belongs to.\n" +
				"Open the link on the new device and create a passkey there, or pass --qr to scan\n" +
				"it with a phone camera; existing passkeys stay valid. The link works once and\n" +
				"expires after 15 minutes. Bot accounts and per-run workflow credentials cannot\n" +
				"create enrollment links.",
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
	out, err := passkeyEnrollmentOutput(e.Link, e.Expires, f.bools["qr"])
	fmt.Print(out)
	if err != nil {
		return err
	}
	if f.bools["qr"] {
		fmt.Fprintln(os.Stderr, "scan this QR code with the new device, or open the link above; it works once and adds a passkey without removing existing ones")
	} else {
		fmt.Fprintln(os.Stderr, "open this link on the new device; it works once and adds a passkey without removing existing ones")
	}
	return nil
}

func passkeyEnrollmentOutput(link string, expires time.Time, withQR bool) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "enrollment: %s\nexpires:    %s\n", link, expires.Format(time.RFC3339))
	if withQR {
		code, err := qrcode.Terminal(link)
		if err != nil {
			return b.String(), fmt.Errorf("cannot render enrollment QR code: %w", err)
		}
		b.WriteString(code)
	}
	return b.String(), nil
}

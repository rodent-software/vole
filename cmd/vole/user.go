package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/forge/identity"
)

// userUsage is the help for the user command group. The admin namespace prints
// the shortest useful summary in adminUsage; this is what `-h` expands.
const userUsage = `usage: vole admin user <command> [options] [args]

  create [--key <file|->] [--display <label>] <name>
  invite <name|id>
  credentials <name|id>
  rm-credential <name|id> <credential-id>
  sessions <name|id>
  revoke-sessions [--all | <name|id>]
  add-key --key <file|-> <name|id>
  rm-key <name|id> <fingerprint>
  display <name|id> <display-name>
  retire <name|id>
  grant-admin|revoke-admin <name|id>
  show <name|id>
  list
  backup <path>`

// usageCreate is shared by the paths that create an account so the display flag
// has one spelling.
const usageCreate = "usage: vole admin user create [--key <file|->] [--display <label>] <name>"

// readKeyInput reads one authorized_keys line from a file, or from stdin when
// src is empty or "-".
func readKeyInput(src string) (string, error) {
	if src == "" || src == "-" {
		line, err := io.ReadAll(os.Stdin)
		return string(line), err
	}
	line, err := os.ReadFile(src)
	return string(line), err
}

// stdinIsTerminal distinguishes "nobody supplied a key" from a key piped in
// without --key. `vole admin user create alice < alice.pub` keeps working; an
// interactive `vole admin user create alice` creates a passkey-only account.
func stdinIsTerminal() bool {
	st, err := os.Stdin.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func printInvite(baseURL string, inv *identity.Invite) {
	if baseURL != "" {
		fmt.Printf("enrollment: %s/invite/%s\n", baseURL, inv.Token)
	} else {
		fmt.Printf("enrollment token: %s (set public_url in vole.toml to print a link)\n", inv.Token)
	}
	fmt.Printf("expires:    %s\n", inv.Expires.Format(time.RFC3339))
}

func cmdUser(args []string) error {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, userUsage)
		return usageErr{msg: "no user subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(os.Stdout, userUsage)
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], configFlag(), flagSpec{long: "key", short: "k"}, flagSpec{long: "display"}, flagSpec{long: "all", boolean: true})
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, userUsage)
		return nil
	}
	userFlags := map[string][]string{
		"create":          {"config", "key", "display"},
		"invite":          {"config"},
		"credentials":     {"config"},
		"rm-credential":   {"config"},
		"sessions":        {"config"},
		"revoke-sessions": {"config", "all"},
		"add-key":         {"config", "key"},
		"rm-key":          {"config"},
		"display":         {"config"},
		// Accepted only to explain the change: names used to be renameable and
		// now they are not, so an old script gets an answer rather than a parse
		// error.
		"rename":       {"config"},
		"retire":       {"config"},
		"rm":           {"config"},
		"delete":       {"config"},
		"grant-admin":  {"config"},
		"revoke-admin": {"config"},
		"show":         {"config"},
		"list":         {"config"},
		"backup":       {"config"},
	}
	names, ok := userFlags[sub]
	if !ok {
		fmt.Fprintln(os.Stderr, userUsage)
		return usagef("unknown user subcommand %q", sub)
	}
	if err := f.checkAllowed("vole admin user "+sub, names...); err != nil {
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
			return usageErr{msg: usageCreate}
		}
		display := f.one("display")
		if !f.given("key") && !stdinIsTerminal() {
			key, err := readKeyInput("")
			if err != nil {
				return err
			}
			if strings.TrimSpace(key) != "" {
				a, err := st.Identity.Create(f.rest[0], display, key, actor)
				if err != nil {
					return err
				}
				fmt.Printf("%s\t%s\n", a.Name, a.ID)
				if len(a.Keys) > 0 {
					fmt.Fprintf(os.Stderr, "key %s\n", a.Keys[0].Fingerprint)
				}
				return nil
			}
		}
		if !f.given("key") {
			// No key means a browser-only account: create it with a one-time
			// enrollment link so the name is never claimed by an account that has
			// no way in.
			a, inv, err := st.Identity.CreateWithInvite(f.rest[0], display, actor, 0)
			if err != nil {
				return err
			}
			fmt.Printf("%s\t%s\n", a.Name, a.ID)
			printInvite(st.Cfg.BaseURL(), inv)
			return nil
		}
		key, err := readKeyInput(f.one("key"))
		if err != nil {
			return err
		}
		a, err := st.Identity.Create(f.rest[0], display, key, actor)
		if err != nil {
			return err
		}
		fmt.Printf("%s\t%s\n", a.Name, a.ID)
		if len(a.Keys) > 0 {
			fmt.Fprintf(os.Stderr, "key %s\n", a.Keys[0].Fingerprint)
		}
		return nil

	case "invite":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin user invite <name|id>"}
		}
		inv, err := st.Identity.Invite(f.rest[0], actor, 0)
		if err != nil {
			return err
		}
		printInvite(st.Cfg.BaseURL(), inv)
		return nil

	case "credentials":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin user credentials <name|id>"}
		}
		creds, err := st.Identity.Credentials(f.rest[0])
		if err != nil {
			return err
		}
		if len(creds) == 0 {
			fmt.Println("no passkeys")
			return nil
		}
		for _, c := range creds {
			label := c.Label
			if label == "" {
				label = "passkey"
			}
			last := "never"
			if !c.LastUsed.IsZero() {
				last = c.LastUsed.Format(time.RFC3339)
			}
			fmt.Printf("%s  %-16s created %s  last used %s\n",
				identity.CredentialIDString(c.ID), label, c.Created.Format(time.RFC3339), last)
		}
		return nil

	case "rm-credential":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin user rm-credential <name|id> <credential-id>"}
		}
		id, err := identity.ParseCredentialID(f.rest[1])
		if err != nil {
			return err
		}
		if err := st.Identity.RemoveCredential(f.rest[0], id, actor); err != nil {
			return err
		}
		fmt.Printf("revoked passkey %s\n", f.rest[1])
		return nil

	case "sessions":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin user sessions <name|id>"}
		}
		a, err := st.Identity.Find(f.rest[0])
		if err != nil {
			return err
		}
		list, err := st.Sessions.List(a.ID)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Printf("no sessions for %s\n", a.Name)
			return nil
		}
		for _, s := range list {
			fmt.Printf("created %s  last %s  expires %s  %s\n",
				s.Created.Format(time.RFC3339), s.LastSeen.Format(time.RFC3339),
				s.Expires.Format(time.RFC3339), s.UserAgent)
		}
		return nil

	case "revoke-sessions":
		if f.has("all") {
			if len(f.rest) != 0 {
				return usageErr{msg: "usage: vole admin user revoke-sessions [--all | <name|id>]"}
			}
			n, err := st.Sessions.RevokeAll()
			if err != nil {
				return err
			}
			fmt.Printf("revoked %d session(s)\n", n)
			return nil
		}
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin user revoke-sessions [--all | <name|id>]"}
		}
		a, err := st.Identity.Find(f.rest[0])
		if err != nil {
			return err
		}
		n, err := st.Sessions.RevokeAccount(a.ID)
		if err != nil {
			return err
		}
		fmt.Printf("revoked %d session(s) for %s\n", n, a.Name)
		return nil

	case "add-key":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin user add-key --key <file|-> <name|id>"}
		}
		key, err := readKeyInput(f.one("key"))
		if err != nil {
			return err
		}
		fp, err := st.Identity.AddKey(f.rest[0], key, actor)
		if err != nil {
			return err
		}
		a, _ := st.Identity.Find(f.rest[0])
		fmt.Printf("added key %s for %s\n", fp, a.Name)
		return nil

	case "rm-key":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin user rm-key <name|id> <fingerprint>"}
		}
		if err := st.Identity.RemoveKey(f.rest[0], f.rest[1], actor); err != nil {
			return err
		}
		fmt.Printf("revoked %s\n", f.rest[1])
		return nil

	case "rename":
		return usageErr{msg: "account names are permanent (branches live under refs/heads/contrib/<name>/); use `vole admin user display <name|id> <display-name>` to change the human-friendly label"}

	case "display":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin user display <name|id> <display-name>"}
		}
		a, err := st.Identity.SetDisplay(f.rest[0], f.rest[1], actor)
		if err != nil {
			return err
		}
		// Refs, ACL entries and approvals refer to the fixed name and the id, so
		// nothing else needs rewriting.
		if a.Display == "" {
			fmt.Printf("cleared the display name for %s; showing %s\n", a.Name, a.Name)
		} else {
			fmt.Printf("%s now shows as %s\n", a.Name, a.Display)
		}
		return nil

	case "retire", "rm", "delete":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin user retire <name|id>"}
		}
		a, err := st.Identity.Retire(f.rest[0], actor)
		if err != nil {
			return err
		}
		fmt.Printf("retired %s\t%s\n", a.Name, a.ID)
		fmt.Fprintln(os.Stderr, "keys stop working within 5s; the name is never reissued")
		return nil
	case "grant-admin", "revoke-admin":
		if len(f.rest) != 1 {
			return usagef("usage: vole admin user %s <name|id>", sub)
		}
		a, err := st.Identity.SetAdmin(f.rest[0], sub == "grant-admin", actor)
		if err != nil {
			return err
		}
		if sub == "grant-admin" {
			fmt.Printf("granted instance admin to %s\t%s\n", a.Name, a.ID)
		} else {
			fmt.Printf("revoked instance admin from %s\t%s\n", a.Name, a.ID)
		}
		return nil

	case "backup":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin user backup <path>"}
		}
		if err := st.Identity.Backup(f.rest[0]); err != nil {
			return err
		}
		// Safe against a running instance: VACUUM INTO takes a read transaction,
		// so the copy cannot lose the rows still sitting in the -wal file.
		fmt.Printf("wrote %s (accounts, keys and passkeys; session and invite tokens are hashed)\n", f.rest[0])
		return nil

	case "show":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin user show <name|id>"}
		}
		a, err := st.Identity.Find(f.rest[0])
		if err != nil {
			return err
		}
		display := a.Display
		if display == "" {
			display = "-"
		}
		fmt.Printf("name:    %s\ndisplay: %s\nid:      %s\nstatus:  %s\nadmin:   %t\ncreated: %s\n",
			a.Name, display, a.ID, a.Status, a.Admin, a.Created.Format(time.RFC3339))
		for _, k := range a.Keys {
			fmt.Printf("key:     %s %s %s\n", k.Fingerprint, k.Type, k.Comment)
		}
		if creds, err := st.Identity.Credentials(a.ID); err == nil {
			for _, c := range creds {
				fmt.Printf("passkey: %s %s\n", identity.CredentialIDString(c.ID), c.Label)
			}
		}
		return nil

	case "list":
		if len(f.rest) > 0 {
			return usagef("unexpected argument %q", f.rest[0])
		}
		all := st.Identity.All()
		if len(all) == 0 {
			fmt.Println("no users")
			return nil
		}
		for _, a := range all {
			status := a.Status
			role := ""
			if a.Admin {
				role = " admin"
			}
			passkeys := 0
			if creds, err := st.Identity.Credentials(a.ID); err == nil {
				passkeys = len(creds)
			}
			display := a.Display
			if display == "" {
				display = "-"
			}
			fmt.Printf("%-16s %s  %-24s %-8s%s keys=%d passkeys=%d\n", a.Name, a.ID, display, status, role, len(a.Keys), passkeys)
			for _, k := range a.Keys {
				fmt.Printf("  %s  %s %s\n", k.Fingerprint, k.Type, k.Comment)
			}
		}
		return nil
	}
	fmt.Fprintln(os.Stderr, userUsage)
	return usagef("unknown user subcommand %q", sub)
}

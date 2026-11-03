package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/identity"
)

// accountUsage is the help for the account command group. The admin namespace prints
// the shortest useful summary in adminUsage; this is what `-h` expands.
const accountUsage = `usage: vole admin account <command> [options] [args]

  create [--key <file|->] [--role <role>] [--bot] <name>
  invite <name>
  role <name> <none|read|contribute|maintain|admin>
  credentials <name>
  rm-credential <name> <credential-id>
  sessions <name>
  revoke-sessions [--all | <name>]
  add-key --key <file|-> <name>
  rm-key <name> <fingerprint>
  retire <name>
  grant-admin|revoke-admin <name>
  show <name>
  list
  backup <path>`

const accountUsageCreate = "usage: vole admin account create [--key <file|->] [--role <none|read|contribute|maintain|admin>] [--bot] <name>"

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
// without --key. `vole admin account create alice < alice.pub` keeps working; an
// interactive `vole admin account create alice` creates a passkey-only account.
func stdinIsTerminal() bool {
	st, err := os.Stdin.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func printInvite(baseURL string, inv *identity.Invite) {
	if baseURL != "" {
		fmt.Printf("enrollment: %s/invite#%s\n", baseURL, inv.Token)
	} else {
		fmt.Printf("enrollment token: %s (set public_url in vole.toml to print a link)\n", inv.Token)
	}
	fmt.Printf("expires:    %s\n", inv.Expires.Format(time.RFC3339))
}

func cmdAccount(args []string) error {
	cfgPath, args, err := peelConfig(args)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, accountUsage)
		return usageErr{msg: "no account subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(os.Stdout, accountUsage)
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], configFlag(),
		flagSpec{long: "key", short: "k"}, flagSpec{long: "all", boolean: true},
		flagSpec{long: "role"}, flagSpec{long: "bot", boolean: true})
	if err != nil {
		return err
	}
	if f.cfgPath == "" {
		// A --config that came before the subcommand was peeled; one after it is
		// the flag parser's, and being later it wins.
		f.cfgPath = cfgPath
	}
	if f.help {
		fmt.Fprintln(os.Stdout, accountUsage)
		return nil
	}
	accountFlags := map[string][]string{
		"create":          {"config", "key", "role", "bot"},
		"invite":          {"config"},
		"role":            {"config"},
		"credentials":     {"config"},
		"rm-credential":   {"config"},
		"sessions":        {"config"},
		"revoke-sessions": {"config", "all"},
		"add-key":         {"config", "key"},
		"rm-key":          {"config"},
		// Accepted only to explain the change: names used to be renameable and
		// now they are not, so an old script gets an answer rather than a parse
		// error.
		"rename":       {"config"},
		"display":      {"config"},
		"retire":       {"config"},
		"rm":           {"config"},
		"delete":       {"config"},
		"grant-admin":  {"config"},
		"revoke-admin": {"config"},
		"show":         {"config"},
		"list":         {"config"},
		"backup":       {"config"},
	}
	names, ok := accountFlags[sub]
	if !ok {
		fmt.Fprintln(os.Stderr, accountUsage)
		return usagef("unknown account subcommand %q", sub)
	}
	if err := f.checkAllowed("vole admin account "+sub, names...); err != nil {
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
			return usageErr{msg: accountUsageCreate}
		}
		role, err := access.ParseRole(f.one("role"))
		if err != nil {
			return err
		}
		// A bot and a person are created the same way except for one thing: a bot
		// has no browser sign-in, so it can never be given an enrollment link. The
		// create functions have the same shape, so the kind picks which one.
		create := st.Identity.CreateWithRole
		if f.has("bot") {
			create = st.Identity.CreateBot
		}
		if !f.given("key") && !stdinIsTerminal() {
			key, err := readKeyInput("")
			if err != nil {
				return err
			}
			if strings.TrimSpace(key) != "" {
				a, err := create(f.rest[0], role, key, actor)
				if err != nil {
					return err
				}
				fmt.Println(a.Name)
				if len(a.Keys) > 0 {
					fmt.Fprintf(os.Stderr, "key %s\n", a.Keys[0].Fingerprint)
				}
				return nil
			}
		}
		if !f.given("key") {
			if f.has("bot") {
				// An enrollment link is the only way a keyless account gets in, and
				// a bot cannot use one. Refuse rather than create an account nobody
				// can act as.
				return usageErr{msg: "a bot account has no browser sign-in, so it needs a key: pass --key <file|->"}
			}
			// No key means a browser-only account: create it with a one-time
			// enrollment link so the name is never claimed by an account that has
			// no way in.
			a, inv, err := st.Identity.CreateWithInviteRole(f.rest[0], role, actor, 0)
			if err != nil {
				return err
			}
			fmt.Println(a.Name)
			printInvite(st.Cfg.BaseURL(), inv)
			return nil
		}
		key, err := readKeyInput(f.one("key"))
		if err != nil {
			return err
		}
		a, err := create(f.rest[0], role, key, actor)
		if err != nil {
			return err
		}
		fmt.Println(a.Name)
		if len(a.Keys) > 0 {
			fmt.Fprintf(os.Stderr, "key %s\n", a.Keys[0].Fingerprint)
		}
		return nil

	case "role":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin account role <name> <none|read|contribute|maintain|admin>"}
		}
		role, err := access.ParseRole(f.rest[1])
		if err != nil {
			return err
		}
		a, err := st.Identity.SetInstanceRole(f.rest[0], role, actor)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %s\n", a.Name, a.Role)
		return nil

	case "invite":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin account invite <name>"}
		}
		inv, err := st.Identity.Invite(f.rest[0], actor, 0)
		if err != nil {
			return err
		}
		printInvite(st.Cfg.BaseURL(), inv)
		return nil

	case "credentials":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin account credentials <name>"}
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
			return usageErr{msg: "usage: vole admin account rm-credential <name> <credential-id>"}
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
			return usageErr{msg: "usage: vole admin account sessions <name>"}
		}
		a, err := st.Identity.Find(f.rest[0])
		if err != nil {
			return err
		}
		list, err := st.Sessions.List(a.Name)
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
				return usageErr{msg: "usage: vole admin account revoke-sessions [--all | <name>]"}
			}
			n, err := st.Sessions.RevokeAll()
			if err != nil {
				return err
			}
			fmt.Printf("revoked %d session(s)\n", n)
			return nil
		}
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin account revoke-sessions [--all | <name>]"}
		}
		a, err := st.Identity.Find(f.rest[0])
		if err != nil {
			return err
		}
		n, err := st.Sessions.RevokeAccount(a.Name)
		if err != nil {
			return err
		}
		fmt.Printf("revoked %d session(s) for %s\n", n, a.Name)
		return nil

	case "add-key":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin account add-key --key <file|-> <name>"}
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
			return usageErr{msg: "usage: vole admin account rm-key <name> <fingerprint>"}
		}
		if err := st.Identity.RemoveKey(f.rest[0], f.rest[1], actor); err != nil {
			return err
		}
		fmt.Printf("revoked %s\n", f.rest[1])
		return nil

	case "rename", "display":
		return usageErr{msg: "account names are permanent and are the only identifier an account has"}

	case "retire", "rm", "delete":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin account retire <name>"}
		}
		a, err := st.Identity.Retire(f.rest[0], actor)
		if err != nil {
			return err
		}
		fmt.Println("retired " + a.Name)
		fmt.Fprintln(os.Stderr, "keys stop working within 5s; the name is never reissued")
		return nil
	case "grant-admin", "revoke-admin":
		if len(f.rest) != 1 {
			return usagef("usage: vole admin account %s <name>", sub)
		}
		a, err := st.Identity.SetAdmin(f.rest[0], sub == "grant-admin", actor)
		if err != nil {
			return err
		}
		if sub == "grant-admin" {
			fmt.Println("granted instance admin to " + a.Name)
		} else {
			fmt.Println("revoked instance admin from " + a.Name)
		}
		return nil

	case "backup":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin account backup <path>"}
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
			return usageErr{msg: "usage: vole admin account show <name>"}
		}
		a, err := st.Identity.Find(f.rest[0])
		if err != nil {
			return err
		}
		fmt.Printf("name:    %s\nstatus:  %s\nrole:    %s\nadmin:   %t\ncreated: %s\n",
			a.Name, a.Status, a.Role, a.Admin, a.Created.Format(time.RFC3339))
		for _, k := range a.Keys {
			fmt.Printf("key:     %s %s %s\n", k.Fingerprint, k.Type, k.Comment)
		}
		if creds, err := st.Identity.Credentials(a.Name); err == nil {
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
			fmt.Println("no accounts")
			return nil
		}
		for _, a := range all {
			status := a.Status
			passkeys := 0
			if creds, err := st.Identity.Credentials(a.Name); err == nil {
				passkeys = len(creds)
			}
			fmt.Printf("%-32s %-8s %-12s keys=%d passkeys=%d\n", a.Name, status, a.Role, len(a.Keys), passkeys)
			for _, k := range a.Keys {
				fmt.Printf("  %s  %s %s\n", k.Fingerprint, k.Type, k.Comment)
			}
		}
		return nil
	}
	fmt.Fprintln(os.Stderr, accountUsage)
	return usagef("unknown account subcommand %q", sub)
}

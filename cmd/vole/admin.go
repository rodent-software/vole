package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/rodent-software/vole/client"
)

const adminUsage = `usage: vole admin [--remote <name|ssh-url>] [--config <path>] [--json] <command>...

Server management:
  init [--dir <path>]
  account create [--key <file|->] [--role <role>] [--bot] <name>
                                       create an account, with a key or a passkey invite
  account invite <name>             print a fresh one-time enrollment link
  account credentials|rm-credential <name> [credential-id]
  account sessions <name>
  account revoke-sessions [--all | <name>]
  account add-key|rm-key|retire|role|grant-admin|revoke-admin|show|list|backup
  repo create|rename|delete|list
  acl show|set-role|set-default-role|set-approvals|checks|protect|runners
  gc [--dry-run] [--grace <duration>]
  index rebuild

With --remote, the command runs on the instance over SSH and must be run by an
instance admin. --json prints the server's JSON response instead of text.
  --remote accepts a Git remote name or an instance URL such as
  ssh://git@forge.example.com:2222`

// cmdAdmin is the single namespace for server management. Without --remote the
// command runs against the local vole.toml; with it, the same command is sent to
// the instance's SSH admin API.
func cmdAdmin(args []string) error {
	remote, cfgPath, jsonOut, rest, err := splitAdminGlobals(args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		fmt.Fprintln(os.Stderr, adminUsage)
		return usageErr{msg: "no admin command given"}
	}
	if rest[0] == "-h" || rest[0] == "--help" || rest[0] == "help" {
		fmt.Fprintln(os.Stdout, adminUsage)
		return nil
	}

	resource, subargs := rest[0], rest[1:]
	switch resource {
	case "account", "user", "repo", "acl":
	case "init", "gc", "index":
		if remote != "" {
			return usagef("%s is not available over --remote", resource)
		}
	default:
		fmt.Fprintln(os.Stderr, adminUsage)
		return usagef("unknown admin command %q", resource)
	}

	if remote == "" {
		if jsonOut {
			return usagef("--json is only supported with --remote")
		}
		local := make([]string, 0, len(subargs)+2)
		if cfgPath != "" {
			local = append(local, "--config", cfgPath)
		}
		local = append(local, subargs...)
		switch resource {
		case "init":
			return cmdInit(local)
		case "account", "user":
			return cmdAccount(local)
		case "repo":
			return cmdRepo(local)
		case "acl":
			return cmdACL(local)
		case "gc":
			return cmdGC(local)
		case "index":
			return cmdIndex(local)
		}
	}

	if cfgPath != "" {
		return usagef("--config and --remote cannot be used together")
	}
	// The SSH admin protocol historically spells this resource "user". Keep
	// sending that name from the account command so a newer client can still
	// administer an older server; the server accepts both spellings.
	wireResource := resource
	if wireResource == "account" {
		wireResource = "user"
	}
	remoteArgs, stdin, err := prepareRemoteAdmin(wireResource, subargs)
	if err != nil {
		return err
	}
	remoteArgs = append([]string{wireResource}, remoteArgs...)
	gitDir, _ := client.CurrentGitDir()
	host, port, err := client.AdminTarget(gitDir, remote)
	if err != nil {
		return err
	}
	return client.RunAdmin(host, port, remoteArgs, jsonOut, stdin)
}

// splitAdminGlobals removes the flags that belong to the admin namespace, so
// the command's own flags can be handed to the old local parser or sent to the
// server unchanged.
func splitAdminGlobals(args []string) (remote, config string, jsonOut bool, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" || a == "--end-of-options" {
			// Before the resource, the terminator belongs to the admin
			// namespace and can be dropped. After it, it belongs to the
			// subcommand, which may have a positional that starts with "-".
			if len(rest) == 0 {
				rest = append(rest, args[i+1:]...)
			} else {
				rest = append(rest, args[i:]...)
			}
			return
		}
		switch {
		case strings.HasPrefix(a, "-r="):
			return "", "", false, nil, usagef("option -r takes its value attached (-rVALUE) or use --remote=VALUE")
		case strings.HasPrefix(a, "-c="):
			return "", "", false, nil, usagef("option -c takes its value attached (-cPATH) or use --config=PATH")
		case a == "--remote" || a == "-r":
			i++
			if i >= len(args) {
				return "", "", false, nil, usagef("%s needs a value", a)
			}
			remote = args[i]
		case strings.HasPrefix(a, "--remote="):
			remote = strings.TrimPrefix(a, "--remote=")
		case strings.HasPrefix(a, "-r") && len(a) > 2:
			remote = a[2:]
		case a == "--config" || a == "-c":
			i++
			if i >= len(args) {
				return "", "", false, nil, usagef("%s needs a value", a)
			}
			config = args[i]
		case strings.HasPrefix(a, "--config="):
			config = strings.TrimPrefix(a, "--config=")
		case strings.HasPrefix(a, "-c") && len(a) > 2:
			config = a[2:]
		case a == "--json":
			jsonOut = true
		default:
			rest = append(rest, a)
		}
	}
	return
}

// peelConfig removes the config global from the front of a resource command's
// arguments and reports it, so `vole admin --config P account list`,
// `vole account --config P list` and `vole admin account list --config P` all
// mean the same thing.
//
// It cannot be left to the flag parser: every resource command reads its
// subcommand from the first argument, so a prepended flag is read as the
// subcommand. That was the reported bug — the admin namespace peels --config,
// then hands it back ahead of the subcommand. Only leading options are peeled;
// once the subcommand appears, the rest is the flag parser's business, and a
// `--` stops the peel because everything after it is a positional.
func peelConfig(args []string) (cfgPath string, rest []string, err error) {
	rest = args
	for len(rest) > 0 {
		a := rest[0]
		switch {
		case a == "--" || a == "--end-of-options":
			return cfgPath, rest, nil
		case a == "--config" || a == "-c":
			if len(rest) < 2 {
				return "", nil, usagef("%s needs a value", a)
			}
			cfgPath, rest = rest[1], rest[2:]
		case strings.HasPrefix(a, "--config="):
			cfgPath, rest = strings.TrimPrefix(a, "--config="), rest[1:]
		case strings.HasPrefix(a, "-c="):
			return "", nil, usagef("option -c takes its value attached (-cPATH) or use --config=PATH")
		case strings.HasPrefix(a, "-c") && len(a) > 2:
			cfgPath, rest = a[2:], rest[1:]
		default:
			return cfgPath, rest, nil
		}
	}
	return cfgPath, rest, nil
}

// prepareRemoteAdmin handles the commands whose input is a file on the client:
// account create and account add-key read a public key here and send it on
// stdin, because the server has no access to the caller's filesystem.
func prepareRemoteAdmin(resource string, args []string) ([]string, io.Reader, error) {
	if (resource != "user" && resource != "account") || len(args) == 0 || (args[0] != "add-key" && args[0] != "create") {
		return args, nil, nil
	}
	out := []string{args[0]}
	keyPath := ""
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--key" || a == "-k":
			i++
			if i >= len(args) {
				return nil, nil, usagef("%s needs a value", a)
			}
			keyPath = args[i]
		case strings.HasPrefix(a, "--key="):
			keyPath = strings.TrimPrefix(a, "--key=")
		case strings.HasPrefix(a, "-k") && len(a) > 2:
			keyPath = a[2:]
		default:
			out = append(out, a)
		}
	}
	if keyPath == "" && args[0] == "create" {
		// Keep `... account create alice < alice.pub` working, but do not hand an
		// interactive terminal to the server: it would wait for a key that is
		// never coming. An empty pipe means the passkey-only path.
		if !stdinIsTerminal() {
			data, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
			if err != nil {
				return nil, nil, err
			}
			if strings.TrimSpace(string(data)) != "" {
				return out, bytes.NewReader(data), nil
			}
		}
		return append(out, "--no-key"), nil, nil
	}
	if keyPath == "" || keyPath == "-" {
		return out, os.Stdin, nil
	}
	data, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, err
	}
	return out, bytes.NewReader(data), nil
}

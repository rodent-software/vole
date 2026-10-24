// Command vole is a small software forge built on git.
//
// Writes go over SSH and are authenticated by the key presented at handshake.
// The HTTP surface is read-only, so there is no password to store and no login
// to build. Administration is the CLI: if you can run vole on the box, you are
// the operator.
package main

import (
	"fmt"
	"os"
)

const version = "0.2.0"

func main() {
	err := run(os.Args[1:])
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "vole: "+err.Error())
	if isUsageErr(err) {
		// git exits 129 for a command-line mistake, and scripts rely on it.
		os.Exit(129)
	}
	os.Exit(1)
}

func usage() {
	fmt.Fprint(os.Stderr, `vole - a small software forge built on git

Writes go over SSH, authenticated by your key. The web is read-only.

Usage:
  vole init [--dir path]
  vole serve [--config path]
  vole user create <name>
  vole user add-key --key file <name>
  vole user rm-key <name> <fingerprint>
  vole user rename <name|id> <new-name>
  vole user retire <name|id>
  vole user backup <path>
  vole user list
  vole repo create --owner user <name> [--description text]
  vole repo list
  vole repo rename <old> <new>
  vole repo delete <name>
  vole acl show <repo>
  vole acl set <repo> <user> <none|read|write|admin>
  vole acl default <repo> <none|read|write|admin>
  vole acl protect <repo> <ref-pattern>...
  vole acl approvals <repo> <n>
  vole acl checks <repo> <on|off>
  vole acl runners <repo> [<user>...] [--add <user> | --remove <user> | --clear]
  vole issue new --title "..." [-m text | -F file] [-l label]... [-a user]...
  vole issue comment <id> [-m text | -F file]
  vole issue edit-comment|rm-comment <id> <comment-id> [-m text | -F file]
  vole issue edit <id> [--title t] [-m text | -F file] [-l label]... [-a user]... [--unassign user]...
  vole issue assign|unassign <id> <user>...
  vole issue close|reopen <id>
  vole issue list [--state open|closed|all] [-l label]... [--assignee user]... [--format fmt]
  vole issue show <id>
  vole request new --title "..." --base <branch> [--head rev] [-m text | -F file]
  vole request list [--state open|closed]
  vole request show <id>
  vole request update <id> --head <rev>
  vole release create <tag> (-m <text> | -F <file|->)
  vole release attach <tag> <file>...
  vole pages deploy|status|unpublish [--branch <name>]
  vole gc [--dry-run] [--grace duration]
  vole whoami [--id] [--remote <name>]
  vole request approve <id> [--as <user>]
  vole request close|reopen <id>
  vole runner --remote ssh://git@host:port
  vole workflow check [--dir path]
  vole workflow list [--dir path]

Options follow git convention: --long value, --long=value, -o value, -ovalue.
Options may appear before or after arguments; -- ends option parsing.
  vole index rebuild
  vole hook pre-receive|post-receive
  vole version
`)
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return usageErr{msg: "no command given"}
	}
	switch args[0] {
	case "serve":
		return cmdServe(args[1:])
	case "init":
		return cmdInit(args[1:])
	case "user":
		return cmdUser(args[1:])
	case "repo":
		return cmdRepo(args[1:])
	case "acl":
		return cmdACL(args[1:])
	case "index":
		return cmdIndex(args[1:])
	case "issue":
		return cmdIssue(args[1:])
	case "request", "requests", "cr":
		return cmdRequest(args[1:])
	case "workflow":
		return cmdWorkflow(args[1:])
	case "runner":
		return cmdRunner(args[1:])
	case "hook":
		return cmdHook(args[1:])
	case "release":
		return cmdRelease(args[1:])
	case "pages":
		return cmdPages(args[1:])
	case "gc":
		return cmdGC(args[1:])
	case "whoami":
		return cmdWhoami(args[1:])
	case "version", "-v", "--version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		usage()
		return nil
	}
	usage()
	return usagef("unknown command %q", args[0])
}

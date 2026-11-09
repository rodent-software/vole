// Command vole is a small software forge built on git.
//
// Git writes go over SSH and are authenticated by the key presented at
// handshake. The web accepts passkey-authenticated issue, comment, and approval
// writes; there is no password store. Administration is the CLI: if you can run
// vole on the box, you are the operator.
package main

import (
	"fmt"
	"os"

	"rodent.software/vole/client"
)

// version is overridden at build time with -ldflags "-X main.version=..." so a
// package or release tag, not the source tree, decides what `vole version` says.
var version = "0.2.0"

func main() {
	// Every command that talks to an instance verifies its host key, including the
	// git children it starts. VOLE_KNOWN_HOSTS points at a known_hosts file;
	// VOLE_INSECURE_HOST_KEY is the explicit override for tests and throwaway
	// instances. A command with its own flag (vole runner) replaces this before it
	// connects.
	client.SetHostKeys(client.HostKeysFromEnv())
	os.Setenv("GIT_SSH_COMMAND", client.GitSSHCommand())

	err := run(os.Args[1:])
	if err == nil {
		return
	}
	// A remote command already printed its own error. Preserve its exit status
	// instead of replacing it with a generic local failure message.
	if ec, ok := err.(interface{ ExitCode() int }); ok {
		os.Exit(ec.ExitCode())
	}
	fmt.Fprintln(os.Stderr, "vole: "+err.Error())
	if isUsageErr(err) {
		// git exits 129 for a command-line mistake, and scripts rely on it.
		os.Exit(129)
	}
	os.Exit(1)
}

func usage() {
	fmt.Fprint(os.Stdout, `vole - a small software forge built on git

Git writes go over SSH, authenticated by your key. The web signs in with passkeys
and accepts issue, comment, and approval writes.

Usage:
  vole serve [--config path]
  vole admin [--remote <name|url>] [--json] <command>...
      init [--dir <path>]
      account create [--key <file|->] [--role <role>] [--bot] <name>
      account invite|credentials|rm-credential|sessions
      account revoke-sessions [--all | <name>]
      account add-key|rm-key|rename|retire|role|grant-admin|revoke-admin|show|list|backup
      repo create|show|rename|delete|list
      acl show|set-role|set-default-role|set-approvals|checks|require-issues|protect|runners
      gc [--dry-run] [--grace duration]
      index rebuild
  vole issue new --title "..." [-m text | -F file] [-l label]... [-a account]...
  vole issue comment <id> [-m text | -F file]
  vole issue edit-comment <id> <comment-id> [-m text | -F file]
  vole issue rm-comment <id> <comment-id>
  vole issue edit <id> [--title t] [-m text | -F file] [-l label]... [-a account]... [--unassign account]...
  vole issue assign|unassign <id> <account>...
  vole issue close|reopen <id>
  vole issue list [--state open|closed|all] [-l label]... [--assignee account]... [--format fmt]
  vole issue show <id>
  vole change new --title "..." --base <branch> [--head rev] [-m text | -F file]
  vole change list [--state open|closed|all] [--format fmt]
  vole change show <id>
  vole change update <id> [--base <branch>] [--head <rev>]
  vole change approve <id> [--as <account>]
  vole change close|reopen <id>
  vole release create <tag> (-m <text> | -F <file|->)
  vole release attach <tag> <file>...
  vole secret list <repository>
  vole secret get|set|rm <repository> <name>
  vole pages deploy|status|unpublish [--branch <name>]
  vole whoami [--remote <name>] [--role]
  vole runner --remote ssh://git@host:port
  vole run list [--state <state>] [--branch <branch>] [--commit <sha>] [--limit <n>] [--format <fmt>] [--remote <name|url>]
  vole run show <id> [--remote <name|url>]
  vole run logs <id> [--attempt <n>] [--step <n>] [--remote <name|url>]
  vole run cancel <id> [--remote <name|url>]
  vole run rerun <id> [--remote <name|url>]
  vole workflow check [--dir path]
  vole workflow list [--dir path]
  vole workflow run [--dir path] [workflow]... [--job id]...
  vole workflow dispatch --remote <name|url> --workflow <path> [--ref <branch>] [--input k=v]...

Options follow git convention: --long value, --long=value, -o value, -ovalue,
bundled short options (-am), repeated options. Options may appear before or
after arguments; -- ends option parsing.
  vole hook pre-receive|post-receive
  vole help [<command>]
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
		return usagef("init is a server command; run `vole admin init` on the host")
	case "admin":
		return cmdAdmin(args[1:])
	// Compatibility aliases for the pre-admin spellings. The documented
	// namespace is `vole admin`; these keep old scripts working. `account` is
	// the canonical resource spelling and `user` remains its legacy alias.
	case "account", "user":
		return cmdAccount(args[1:])
	case "repo":
		return cmdRepo(args[1:])
	case "acl":
		return cmdACL(args[1:])
	case "index":
		return cmdIndex(args[1:])
	case "issue":
		return cmdIssue(args[1:])
	case "change", "request", "requests", "cr":
		// request, requests and cr remain as compatibility aliases.
		return cmdChange(args[1:])
	case "workflow":
		return cmdWorkflow(args[1:])
	case "runner":
		return cmdRunner(args[1:])
	case "run":
		return cmdRun(args[1:])
	case "hook":
		return cmdHook(args[1:])
	case "release":
		return cmdRelease(args[1:])
	case "secret", "secrets":
		return cmdSecret(args[1:])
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
		if len(args) == 1 {
			usage()
			return nil
		}
		return helpTopic(args[1])
	}
	return fmt.Errorf("unknown command %q; run 'vole help' for a list of commands", args[0])
}

// helpTopic keeps `vole help <command>` on the same path as `vole <command>
// -h`: the command parses its own flags and prints its own usage, and nothing
// else runs.
func helpTopic(name string) error {
	switch name {
	case "serve", "admin", "account", "user", "repo", "acl", "index", "issue",
		"change", "request", "requests", "cr", "workflow", "runner", "run",
		"release", "secret", "secrets", "pages", "gc", "whoami":
		return run([]string{name, "-h"})
	}
	return usagef("no help for %q; run 'vole help' for a list of commands", name)
}

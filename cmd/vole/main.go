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
	"runtime/debug"

	"rodent.software/vole/client"
)

// sourceVersion is the last release this source tree contains.
const sourceVersion = "0.2.0"

// version is set by a package or release build with
// -ldflags "-X main.version=...". A build from the source tree leaves it empty
// so buildVersion can describe that build instead of claiming a release number.
var version string

// buildVersion is what `vole version` prints. A release build prints the version
// it was stamped with. A source build prints sourceVersion with a -devel suffix
// and the revision Go recorded at build time, so an installed binary can be
// identified without rebuilding it.
func buildVersion() string {
	if version != "" {
		return version
	}
	v := sourceVersion + "-devel"
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return v
	}
	revision, dirty := "", false
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			dirty = setting.Value == "true"
		}
	}
	if len(revision) > 12 {
		revision = revision[:12]
	}
	if revision != "" {
		v += "+" + revision
	}
	if dirty {
		v += ".dirty"
	}
	return v
}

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

// usage prints the summary of every command, built from the same tables the
// generated reference uses.
func usage() {
	fmt.Fprint(os.Stdout, renderUsage())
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
	case "service":
		return cmdService(args[1:])
	case "runner":
		return cmdRunner(args[1:])
	case "run":
		return cmdRun(args[1:])
	case "hook":
		return cmdHook(args[1:])
	// The front door: sshd runs both of these, never a person. They are grouped
	// with the hooks under Internal for the same reason.
	case "ssh-authorized-keys":
		return cmdSSHAuthorizedKeys(args[1:])
	case "ssh-exec":
		return cmdSSHExec(args[1:])
	case "ssh-shell":
		return cmdSSHShell(args[1:])
	case "ssh-config":
		return cmdSSHConfig(args[1:])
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
	case "guide":
		return cmdGuide(args[1:])
	case "version", "-v", "--version":
		fmt.Println(buildVersion())
		return nil
	case "help", "-h", "--help":
		if len(args) == 1 {
			usage()
			return nil
		}
		if args[1] == "--markdown" {
			fmt.Print(renderMarkdown())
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
		"change", "request", "requests", "cr", "workflow", "service", "runner", "run",
		"release", "secret", "secrets", "pages", "gc", "whoami", "guide",
		"ssh-authorized-keys", "ssh-exec", "ssh-shell", "ssh-config":
		return run([]string{name, "-h"})
	}
	return usagef("no help for %q; run 'vole help' for a list of commands", name)
}

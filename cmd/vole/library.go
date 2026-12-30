package main

import (
	"fmt"
	"os"
	"strings"

	"rodent.software/vole/client"
)

var libraryGroup = &group{
	Name:    "library",
	Summary: "list library consumers and propose pin updates in their repositories",
	Flags: []flagSpec{
		{long: "remote", arg: "<name|url>", desc: "the remote naming the instance (default origin)"},
		{long: "library", arg: "<repo>", desc: "the library repository; default the repository named by the remote"},
		{long: "consumer", arg: "<repo>", desc: "the consumer repository to propose a change in"},
		{long: "path", arg: "<file>", desc: "the declared consumer file whose pin should move"},
		{long: "to", arg: "<commit>", desc: "the library commit to pin to (full 40-character SHA)"},
		{long: "title", short: "t", arg: "<title>", desc: "the change request title"},
		{long: "message", short: "m", arg: "<text>", desc: "the change request description; an alternative to -F"},
		{long: "file", short: "F", arg: "<file|->", desc: "read the description from a file; - reads standard input"},
		{long: "closes", arg: "<issue>", desc: "a full issue id in the consumer repository the request closes; repeatable"},
	},
	Subs: []subcommand{
		{Name: "consumers", Synopsis: "library consumers [--library <repo>] [--remote <name|url>]", Flags: []string{"remote", "library"}, Notes: []string{"Lists consumer repository/path declarations that name this library and that your account can read. The declaration lives in .vole/dependencies.yaml on each consumer's default branch."}},
		{Name: "pin-update", Synopsis: "library pin-update --consumer <repo> --path <file> --to <commit> [--title <title>] [-m <text> | -F <file>] [--closes <issue>]... [--library <repo>] [--remote <name|url>]", Flags: []string{"remote", "library", "consumer", "path", "to", "title", "message", "file", "closes"}, Notes: []string{"Proposes a change request in the consumer repository from a contributor branch, updating shared job definition uses: pins of this library in the named declared path. The consumer must declare the library and path in .vole/dependencies.yaml on its base branch, and your account must hold contributor access there. A human still reviews, approves, and merges in the consumer."}},
	},
	Notes: []string{
		"Library dependency declarations are ordinary files in the consumer repository, so\n" +
			"granting or revoking a library's ability to propose updates is a reviewed change\n" +
			"on the consumer's base branch. Only declared repositories and exact paths are\n" +
			"eligible; the server never pushes a shared branch or bypasses approvals.",
		"A workflow or job uses the same commands with its per-run credential. That\n" +
			"credential can call the library verbs only for the repository it belongs to.",
	},
	See: []seeAlso{{"Workflows", "workflows.md#library-dependency-updates"}},
}

func cmdLibrary(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(libraryGroup))
		return usageErr{msg: "no library subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(os.Stdout, renderHelpText(libraryGroup))
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], libraryGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(libraryGroup))
		return nil
	}
	if !hasSubcommand("library", sub) {
		fmt.Fprint(os.Stderr, renderHelpText(libraryGroup))
		return usagef("unknown library subcommand %q", sub)
	}
	if err := f.checkAllowed("vole library " + sub); err != nil {
		return err
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
	remote := runRemote(f)
	_, _, path, err := client.SSHTarget("", remote)
	if err != nil {
		return err
	}
	library := strings.TrimSpace(f.one("library"))
	if library == "" {
		library = client.RepoNameFromPath(path)
	}
	if library == "" {
		return usagef("--library is required when the remote does not name a repository")
	}
	switch sub {
	case "consumers":
		list, err := client.LibraryConsumers("", remote, library)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Fprintln(os.Stderr, "no declared consumers")
			return nil
		}
		for _, c := range list {
			fmt.Printf("%s\t%s\n", c.Repo, c.Path)
		}
		return nil
	case "pin-update":
		consumer := strings.TrimSpace(f.one("consumer"))
		if consumer == "" {
			return usagef("--consumer is required")
		}
		path := strings.TrimSpace(f.one("path"))
		if path == "" {
			return usagef("--path is required")
		}
		to := strings.TrimSpace(f.one("to"))
		if to == "" {
			return usagef("--to is required")
		}
		title := strings.TrimSpace(f.one("title"))
		if title == "" {
			title = "Update " + library + " pin in " + path
			if len(title) > 200 {
				title = "Update " + library + " pin"
			}
		}
		body, err := readBody(f)
		if err != nil {
			return err
		}
		out, err := client.ProposeLibraryPinUpdate("", remote, library, consumer, path, to, title, body, closesFlag(f.all("closes")))
		if err != nil {
			return err
		}
		fmt.Println(out)
		return nil
	}
	return nil
}

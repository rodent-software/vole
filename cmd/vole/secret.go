package main

// Repository secrets: the values a repository's jobs and maintainers read.
//
// The store lives on the instance, so every command here asks the instance over
// the key the caller already pushes with. `set` reads the value from standard
// input or a file and never from the command line: an argument is visible to
// every process on the host and lands in the shell's history.

import (
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/rodent-software/vole/client"
)

func secretUsage() string {
	return `usage: vole secret list <repository> [--remote <name|url>]
   or: vole secret get <repository> <name> [--remote <name|url>]
   or: vole secret set <repository> <name> [--from-file <path>] [--remote <name|url>]
   or: vole secret rm <repository> <name> [--remote <name|url>]

A secret is a value this repository keeps out of its code: a deploy key, a
registry token, a staging password. It is stored encrypted on the instance, and
its name is upper-case letters, digits and ` + "`_`" + `, so it can be read as an
environment variable.

` + "`set`" + ` takes the value from stdin, or from --from-file; --from-file - reads
stdin. One trailing newline is removed from a piped value, so
` + "`echo token | vole secret set …`" + ` stores the token.

` + "`get`" + ` writes the value and nothing else, so it can be redirected to a file.
` + "`list`" + ` shows names, versions and read times; it never shows a value.

These commands run against the instance the remote points at (default: origin).
Reading and writing both need the maintainer role in that repository.`
}

func cmdSecret(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, secretUsage()+"\n")
		return usageErr{msg: "no secret subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(os.Stdout, secretUsage())
		return nil
	}
	sub := args[0]
	specs := []flagSpec{
		{long: "remote"},
		{long: "from-file", short: "F"},
	}
	f, err := parseFlags(args[1:], specs...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, secretUsage())
		return nil
	}
	switch sub {
	case "list":
		if err := f.checkAllowed("vole secret list", "remote"); err != nil {
			return err
		}
	case "get":
		if err := f.checkAllowed("vole secret get", "remote"); err != nil {
			return err
		}
	case "set":
		if err := f.checkAllowed("vole secret set", "remote", "from-file"); err != nil {
			return err
		}
	case "rm":
		if err := f.checkAllowed("vole secret rm", "remote"); err != nil {
			return err
		}
	default:
		fmt.Fprint(os.Stderr, secretUsage()+"\n")
		return usagef("unknown secret subcommand %q", sub)
	}

	remote := f.one("remote")
	rest := f.rest
	switch {
	case sub == "list" && len(rest) == 1:
		out, err := client.ListSecrets("", remote, rest[0])
		if err != nil {
			return err
		}
		fmt.Fprint(os.Stdout, out)
		return nil
	case sub != "list" && len(rest) == 2:
	default:
		fmt.Fprint(os.Stderr, secretUsage()+"\n")
		if sub == "list" {
			return usageErr{msg: "list takes a repository"}
		}
		return usageErr{msg: sub + " takes a repository and a name"}
	}

	repoName, secretName := rest[0], rest[1]
	switch sub {
	case "get":
		out, err := client.GetSecret("", remote, repoName, secretName)
		if err != nil {
			return err
		}
		// The value is written as it arrived, with no newline added: a redirect
		// must produce the bytes that were stored, not those bytes plus a line
		// ending the terminal wanted.
		fmt.Fprint(os.Stdout, out)
		return nil

	case "rm":
		out, err := client.RemoveSecret("", remote, repoName, secretName)
		if err != nil {
			return err
		}
		fmt.Fprint(os.Stdout, out)
		return nil

	case "set":
		value, err := readSecretValue(f.one("from-file"))
		if err != nil {
			return err
		}
		out, err := client.SetSecret("", remote, repoName, secretName, value)
		if err != nil {
			return err
		}
		fmt.Fprint(os.Stdout, out)
		return nil
	}
	return usagef("unknown secret subcommand %q", sub)
}

// readSecretValue reads a value from a file, a pipe, or a terminal. A terminal
// gets a prompt and no echo, which is what makes typing a password into this
// command reasonable; a pipe is taken as it is, minus the one newline `echo`
// adds, because a token ending in a line break is almost always an accident.
func readSecretValue(file string) ([]byte, error) {
	switch {
	case file == "-":
		return readPipedSecret()
	case file != "":
		return os.ReadFile(file)
	case term.IsTerminal(int(os.Stdin.Fd())):
		fmt.Fprint(os.Stderr, "Value: ")
		value, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return nil, err
		}
		return value, nil
	}
	return readPipedSecret()
}

func readPipedSecret() ([]byte, error) {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return nil, err
	}
	switch {
	case strings.HasSuffix(string(data), "\r\n"):
		return data[:len(data)-2], nil
	case strings.HasSuffix(string(data), "\n"):
		return data[:len(data)-1], nil
	}
	return data, nil
}

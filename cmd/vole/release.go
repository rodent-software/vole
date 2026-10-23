package main

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// releaseCLI creates the one thing a release is: an annotated tag.
//
// There is no release record to write and no upload to perform — the web derives
// the release page and the source tarball from the tag, so a clone that has the
// tag has the release. This command exists because `git tag -a` has three ways to
// get the annotation wrong (lightweight tag, empty message, wrong tagger), and
// saying so once is cheaper than teaching each user separately.

func releaseUsage() string {
	return `usage: vole release create <tag> (-m <text> | -F <file|->)
   or: vole release attach <tag> <file>... [--remote <name>]

A release is an annotated tag: its message is the release notes and its tree is
the source tarball, so both travel with any clone. This writes the tag in the
current repository. Push it with:

  git push --follow-tags`
}

func cmdRelease(args []string) error {
	if len(args) == 0 {
		return usageErr{msg: "usage: vole release create <tag> (-m <text> | -F <file|->)"}
	}
	switch args[0] {
	case "create":
		return cmdReleaseCreate(args[1:])
	case "attach":
		return cmdReleaseAttach(args[1:])
	case "-h", "--help", "help":
		fmt.Println(releaseUsage())
		return nil
	}
	return usagef("unknown release subcommand %q", args[0])
}

func cmdReleaseCreate(args []string) error {
	f, err := parseFlags(args,
		flagSpec{long: "message", short: "m"},
		flagSpec{long: "file", short: "F"},
		flagSpec{long: "help", short: "h", boolean: true},
	)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Println(releaseUsage())
		return nil
	}
	if len(f.rest) != 1 {
		return usagef("usage: vole release create <tag> (-m <text> | -F <file|->)")
	}
	name := f.rest[0]
	if strings.HasPrefix(name, "-") {
		return usagef("invalid tag name %q", name)
	}

	notes, err := readBody(f)
	if err != nil {
		return err
	}
	if strings.TrimSpace(notes) == "" {
		return usagef("a release needs notes: pass -m <text> or -F <file>.\n"+
			"An annotated tag with an empty message is a bare tag; use git tag %s if that is what you want", name)
	}

	out, err := exec.Command("git", "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		return errors.New("not inside a git repository")
	}
	dir := strings.TrimSpace(string(out))

	// git refuses the tag too, but its message ("already exists") does not say
	// that the existing tag is what the web is already serving.
	if exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet",
		"refs/tags/"+name).Run() == nil {
		return fmt.Errorf("tag %s already exists; a release is immutable once pushed. "+
			"Tag the new commit with a new name instead", name)
	}

	cmd := exec.Command("git", "-C", dir, "tag", "-a", name, "-F", "-")
	cmd.Stdin = bytes.NewReader([]byte(notes))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git tag: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	fmt.Printf("tagged %s (annotated)\n", name)
	fmt.Printf("push it: git push --follow-tags\n")
	return nil
}

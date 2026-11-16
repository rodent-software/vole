package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"rodent.software/vole/client"
)

// releaseCLI creates the one thing a release is: an annotated tag.
//
// There is no release record to write and no upload to perform — the web derives
// the release page and the source tarball from the tag, so a clone that has the
// tag has the release. This command exists because `git tag -a` has three ways to
// get the annotation wrong (lightweight tag, empty message, wrong tagger), and
// saying so once is cheaper than teaching each user separately.

var releaseGroup = &group{
	Name:    "release",
	Summary: "an annotated tag, with notes and attached files",
	Flags: []flagSpec{
		{long: "message", short: "m", arg: "<text>", desc: "the release notes or channel description"},
		{long: "file", short: "F", arg: "<file|->", desc: "read the release notes or channel description from a file; - reads standard input"},
		{long: "remote", arg: "<name>", desc: "the remote naming the instance (default origin)"},
	},
	Subs: []subcommand{
		{Name: "create", Synopsis: "release create <tag> (-m <text> | -F <file|->)", Flags: []string{"message", "file"}, Notes: []string{"Writes the annotated tag in the current repository; push it with `git push --follow-tags`. The notes and attached files stay editable afterwards unless a channel targets the release."}},
		{Name: "attach", Synopsis: "release attach <tag> <file-or-directory>... [--remote <name>]", Flags: []string{"remote"}, Notes: []string{"Uploads each file, or each regular file under a directory, over SSH and records it as a path under `releases/<tag>/` on the metadata branch. A directory keeps its relative paths, so a package layout survives. Nothing is published until the pointer is pushed, so attach after `git push --follow-tags`, not before."}},
		{Name: "move", Synopsis: "release move <tag> <path> <new-path> [--remote <name>]", Flags: []string{"remote"}, Notes: []string{"Renames or moves one attached file. Only the path under `releases/<tag>/` changes; the bytes stay in the shared object store. The destination must not already be attached, and a file cannot move under a path that is a file or over a path that is a directory."}},
		{Name: "remove", Synopsis: "release remove <tag> <path>... [--remote <name>]", Flags: []string{"remote"}, Notes: []string{"Removes attached files from a release by deleting their pointers on the metadata branch. The bytes become collectable after the garbage collector's grace period; the release notes and source are untouched."}},
		{Name: "channel set", Synopsis: "release channel set <name> <tag> (-m <text> | -F <file|->) [--remote <name>]", Flags: []string{"message", "file", "remote"}, Notes: []string{"Points a mutable channel at an annotated tag. The channel name stays; the release it names is frozen until the channel points at another one."}},
		{Name: "channel list", Synopsis: "release channel list [--remote <name>]", Flags: []string{"remote"}, Notes: []string{"Prints every channel and whether its target is still an annotated tag with the recorded object id."}},
		{Name: "channel clear", Synopsis: "release channel clear <name> [--remote <name>]", Flags: []string{"remote"}, Notes: []string{"Removes the pointer. The release and its files stay; only the stable name stops resolving."}},
	},
	Notes: []string{
		"A release is an annotated tag: its message is the release notes and its tree is\n" +
			"the source tarball, so both travel with any clone.",
	},
	See: []seeAlso{{"Releases", "releases.md"}},
}

func cmdRelease(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(releaseGroup))
		return usageErr{msg: "no release subcommand given"}
	}
	switch args[0] {
	case "create":
		return cmdReleaseCreate(args[1:])
	case "attach":
		return cmdReleaseAttach(args[1:])
	case "move", "mv", "rename":
		return cmdReleaseMove(args[1:])
	case "remove", "rm", "delete":
		return cmdReleaseRemove(args[1:])
	case "channel":
		return cmdReleaseChannel(args[1:])
	case "-h", "--help", "help":
		fmt.Print(renderHelpText(releaseGroup))
		return nil
	}
	fmt.Fprint(os.Stderr, renderHelpText(releaseGroup))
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
		fmt.Print(renderHelpText(releaseGroup))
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

	dir, err := client.CurrentGitDir()
	if err != nil {
		return err
	}

	// git refuses the tag too, but its message ("already exists") does not say
	// that the existing tag is what the web is already serving.
	if exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet",
		"refs/tags/"+name).Run() == nil {
		return fmt.Errorf("tag %s already exists; edit that release's notes in the browser, "+
			"attach to it with `vole release attach`, or tag the new commit with a new name", name)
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

package main

// `vole release channel` promotes a release to a stable name. The pointer is
// server-side state; this command asks the instance it pushes to, which checks
// the repository role and validates the annotated tag.

import (
	"fmt"
	"os"
	"time"

	"rodent.software/vole/client"
)

var releaseChannelGroup = &group{
	Name:    "release channel",
	Summary: "a stable name for the release it currently points at",
	Flags:   releaseGroup.Flags,
	Subs: []subcommand{
		{Name: "set", Synopsis: "release channel set <name> <tag> (-m <text> | -F <file|->) [--remote <name>]", Flags: []string{"message", "file", "remote"}, Notes: []string{"Points the channel at an annotated tag. The channel keeps its name; the release it names is frozen until the channel moves. `-m`/`-F` are an optional short description shown on the releases page."}},
		{Name: "list", Synopsis: "release channel list [--remote <name>]", Flags: []string{"remote"}, Notes: []string{"Prints every channel, its target tag, and whether the target is still an annotated tag with the recorded object id."}},
		{Name: "clear", Synopsis: "release channel clear <name> [--remote <name>]", Flags: []string{"remote"}, Notes: []string{"Removes the pointer. The release it named and its files stay; only the stable name stops resolving."}},
	},
	Notes: []string{
		"A channel serves the target release's attached file tree under\n" +
			"/<repo>/channels/<name>/<path>, so a package layout is just paths in the\n" +
			"release. The forge does not know about apt, yum, or any other client.",
	},
	See: []seeAlso{{"Releases", "releases.md"}},
}

func cmdReleaseChannel(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(releaseChannelGroup))
		return usageErr{msg: "no release channel subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(renderHelpText(releaseChannelGroup))
		return nil
	}
	switch args[0] {
	case "set":
		return cmdReleaseChannelSet(args[1:])
	case "list":
		return cmdReleaseChannelList(args[1:])
	case "clear":
		return cmdReleaseChannelClear(args[1:])
	}
	fmt.Fprint(os.Stderr, renderHelpText(releaseChannelGroup))
	return usagef("unknown release channel subcommand %q", args[0])
}

func cmdReleaseChannelSet(args []string) error {
	f, err := parseFlags(args, releaseGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(renderHelpText(releaseChannelGroup))
		return nil
	}
	if err := f.checkAllowed("vole release channel set"); err != nil {
		return err
	}
	if len(f.rest) != 2 {
		return usagef("usage: vole release channel set <name> <tag> (-m <text> | -F <file|->) [--remote <name>]")
	}
	name, tag := f.rest[0], f.rest[1]
	description, err := readBody(f)
	if err != nil {
		return err
	}
	dir, err := client.CurrentGitDir()
	if err != nil {
		return err
	}
	out, err := client.SetChannel(dir, f.one("remote"), name, tag, description)
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

func cmdReleaseChannelList(args []string) error {
	f, err := parseFlags(args, releaseGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(renderHelpText(releaseChannelGroup))
		return nil
	}
	if err := f.checkAllowed("vole release channel list"); err != nil {
		return err
	}
	if len(f.rest) != 0 {
		return usageErr{msg: "usage: vole release channel list [--remote <name>]"}
	}
	dir, err := client.CurrentGitDir()
	if err != nil {
		return err
	}
	list, err := client.ListChannels(dir, f.one("remote"))
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("no channels")
		return nil
	}
	for _, ch := range list {
		note := ""
		if ch.Dangling {
			note = "  (dangling)"
		}
		fmt.Printf("%s\t%s\t%s\t%s%s\n", ch.Name, ch.Release, ch.UpdatedBy,
			ch.UpdatedAt.Format(time.RFC3339), note)
	}
	return nil
}

func cmdReleaseChannelClear(args []string) error {
	f, err := parseFlags(args, releaseGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(renderHelpText(releaseChannelGroup))
		return nil
	}
	if err := f.checkAllowed("vole release channel clear"); err != nil {
		return err
	}
	if len(f.rest) != 1 {
		return usageErr{msg: "usage: vole release channel clear <name> [--remote <name>]"}
	}
	dir, err := client.CurrentGitDir()
	if err != nil {
		return err
	}
	out, err := client.ClearChannel(dir, f.one("remote"), f.rest[0])
	if err != nil {
		return err
	}
	fmt.Println(out)
	return nil
}

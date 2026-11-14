package main

// `vole release channel` promotes a release to a stable name. A channel is a
// mutable pointer on the metadata branch, never a second tag: moving it is one
// commit, and the release it names keeps its bytes.

import (
	"fmt"
	"os"
	"strings"
	"time"

	"rodent.software/vole/client"
	"rodent.software/vole/metadata"
)

var releaseChannelGroup = &group{
	Name:    "release channel",
	Summary: "a stable name for the release it currently points at",
	Flags:   releaseGroup.Flags,
	Subs: []subcommand{
		{Name: "set", Synopsis: "release channel set <name> <tag> (-m <text> | -F <file|->) [--remote <name>]", Flags: []string{"message", "file", "remote"}, Notes: []string{"Points the channel at an annotated tag. The channel keeps its name; the release it names is immutable. `-m`/`-F` are an optional short description shown on the channel page."}},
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
	if err := metadata.ValidChannelName(name); err != nil {
		return err
	}
	description, err := readBody(f)
	if err != nil {
		return err
	}

	c, err := client.NewBranch(f.one("remote"), metadata.Ref)
	if err != nil {
		return err
	}
	typ, err := c.Repo.Run(nil, "cat-file", "-t", "refs/tags/"+tag)
	if err != nil {
		return fmt.Errorf("no tag %s here; create and push the release first "+
			"(vole release create %s -F notes.md && git push --follow-tags)", tag, tag)
	}
	if strings.TrimSpace(string(typ)) != "tag" {
		return fmt.Errorf("%s is a lightweight tag; a channel names an annotated release with notes", tag)
	}
	object, err := c.Repo.RevParseRaw("refs/tags/" + tag)
	if err != nil {
		return fmt.Errorf("read tag %s: %w", tag, err)
	}
	ch := metadata.Channel{
		Name:          name,
		Release:       tag,
		ReleaseObject: object,
		UpdatedBy:     c.Author,
		UpdatedAt:     time.Now().UTC(),
		Description:   description,
	}
	message := fmt.Sprintf("channel: %s -> %s", name, tag)
	write := func() error { return metadata.WriteChannel(c.Repo, metadata.Ref, &ch, message, c.Author) }
	if err := write(); err != nil {
		return err
	}
	if err := c.CommitAndPush(false, write); err != nil {
		return err
	}
	fmt.Printf("channel %s -> %s\n", name, tag)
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
	c, err := client.NewBranch(f.one("remote"), metadata.Ref)
	if err != nil {
		return err
	}
	list, err := metadata.LoadChannelsAt(c.Repo, metadata.Ref)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("no channels")
		return nil
	}
	for _, ch := range list {
		note := ""
		if !channelTargetOK(c, ch) {
			note = "  (dangling)"
		}
		fmt.Printf("%s\t%s\t%s\t%s%s\n", ch.Name, ch.Release, ch.UpdatedBy,
			ch.UpdatedAt.Format(time.RFC3339), note)
	}
	return nil
}

// channelTargetOK is the CLI's version of the web check: an annotated tag whose
// object id is still the one the pointer recorded.
func channelTargetOK(c *client.Branch, ch metadata.Channel) bool {
	typ, err := c.Repo.Run(nil, "cat-file", "-t", "refs/tags/"+ch.Release)
	if err != nil || strings.TrimSpace(string(typ)) != "tag" {
		return false
	}
	object, err := c.Repo.RevParseRaw("refs/tags/" + ch.Release)
	if err != nil {
		return false
	}
	return strings.EqualFold(object, ch.ReleaseObject)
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
	name := f.rest[0]
	if err := metadata.ValidChannelName(name); err != nil {
		return err
	}
	c, err := client.NewBranch(f.one("remote"), metadata.Ref)
	if err != nil {
		return err
	}
	list, err := metadata.LoadChannelsAt(c.Repo, metadata.Ref)
	if err != nil {
		return err
	}
	found := false
	for _, ch := range list {
		if ch.Name == name {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("no channel %s", name)
	}
	message := fmt.Sprintf("channel: clear %s", name)
	write := func() error { return metadata.DeleteChannel(c.Repo, metadata.Ref, name, message, c.Author) }
	if err := write(); err != nil {
		return err
	}
	if err := c.CommitAndPush(false, write); err != nil {
		return err
	}
	fmt.Printf("cleared channel %s\n", name)
	return nil
}

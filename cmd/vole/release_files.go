package main

// Moving and removing files attached to a release. Attaching uploads bytes and
// writes a pointer; these commands only move or delete pointers that already
// exist, so they need no object-store transfer. The bytes stay in the shared
// store until nothing points at them and the garbage collector's grace period
// passes.

import (
	"fmt"
	"strings"

	"rodent.software/vole/client"
	"rodent.software/vole/metadata"
)

// requireAnnotatedRelease refuses a tag that is not a release. Every file
// operation names the annotated tag whose releases/<tag>/ directory it edits; a
// lightweight tag has no such directory and no notes to attach anything to.
func requireAnnotatedRelease(c *client.Branch, tag string) error {
	typ, err := c.Repo.Run(nil, "cat-file", "-t", "refs/tags/"+tag)
	if err != nil {
		return fmt.Errorf("no tag %s here; create and push the release first "+
			"(vole release create %s -F notes.md && git push --follow-tags)", tag, tag)
	}
	if strings.TrimSpace(string(typ)) != "tag" {
		return fmt.Errorf("%s is a lightweight tag; a release needs an annotated tag with notes "+
			"(git tag -a %s -F notes.md)", tag, tag)
	}
	return nil
}

func cmdReleaseMove(args []string) error {
	f, err := parseFlags(args, releaseGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(renderHelpText(releaseGroup))
		return nil
	}
	command := "vole release move"
	if err := f.checkAllowed(command); err != nil {
		return err
	}
	if len(f.rest) != 3 {
		return usageErr{msg: "usage: vole release move <tag> <path> <new-path> [--remote <name>]"}
	}
	tag, from, to := f.rest[0], f.rest[1], f.rest[2]
	if strings.Contains(tag, "/") {
		return fmt.Errorf("release tag %q must not contain '/'; an artifact path after it would be ambiguous", tag)
	}

	c, err := client.NewBranch(f.one("remote"), metadata.Ref)
	if err != nil {
		return err
	}
	if err := requireAnnotatedRelease(c, tag); err != nil {
		return err
	}

	message := fmt.Sprintf("release: %s move %s -> %s", tag, from, to)
	write := func() error {
		return metadata.MoveReleasePointer(c.Repo, metadata.Ref, tag, from, to, message, c.Author)
	}
	if err := write(); err != nil {
		return err
	}
	if err := c.CommitAndPush(false, write); err != nil {
		return err
	}
	fmt.Printf("moved %s to %s on %s\n", from, to, tag)
	return nil
}

func cmdReleaseRemove(args []string) error {
	f, err := parseFlags(args, releaseGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(renderHelpText(releaseGroup))
		return nil
	}
	command := "vole release remove"
	if err := f.checkAllowed(command); err != nil {
		return err
	}
	if len(f.rest) < 2 {
		return usageErr{msg: "usage: vole release remove <tag> <path>... [--remote <name>]"}
	}
	tag, paths := f.rest[0], f.rest[1:]
	if strings.Contains(tag, "/") {
		return fmt.Errorf("release tag %q must not contain '/'; an artifact path after it would be ambiguous", tag)
	}

	c, err := client.NewBranch(f.one("remote"), metadata.Ref)
	if err != nil {
		return err
	}
	if err := requireAnnotatedRelease(c, tag); err != nil {
		return err
	}

	message := fmt.Sprintf("release: %s remove %s", tag, strings.Join(paths, " "))
	write := func() error {
		return metadata.RemoveReleasePointers(c.Repo, metadata.Ref, tag, paths, message, c.Author)
	}
	if err := write(); err != nil {
		return err
	}
	if err := c.CommitAndPush(false, write); err != nil {
		return err
	}
	fmt.Printf("removed %d artifact(s) from %s on %s\n", len(paths), tag, metadata.Ref)
	return nil
}

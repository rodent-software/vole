package main

// `vole release attach` uploads the bytes over SSH, then commits a pointer for
// them on the metadata branch.
//
// That order is the guarantee: an artifact exists only once the ref names it, so a
// failed upload leaves nothing published, and the reverse order would publish a
// pointer to bytes that were never sent. The GC grace period covers the window
// between the two.
//
// The upload speaks the same pure-SSH protocol a git-lfs client speaks —
// `ssh host git-lfs-transfer <repo> upload` — so there is no token, no second
// endpoint, and no new write surface: the key that pushes is the key that uploads.

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/rodent-software/vole/client"
	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
)

func releaseAttachUsage() string {
	return `usage: vole release attach <tag> <file>... [--remote <name>]

Uploads each file over SSH into the instance's object store and records it on
the metadata branch as releases/<tag>/<name>. Nothing is published until the
pointer is pushed, and a pointer whose bytes are missing is refused by the
server, so attach after ` + "`git push --follow-tags`" + `, not before.`
}

func cmdReleaseAttach(args []string) error {
	f, err := parseFlags(args,
		flagSpec{long: "remote"},
		flagSpec{long: "help", short: "h", boolean: true},
	)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Println(releaseAttachUsage())
		return nil
	}
	if len(f.rest) < 2 {
		return usageErr{msg: "usage: vole release attach <tag> <file>... [--remote <name>]"}
	}
	tag, paths := f.rest[0], f.rest[1:]

	c, err := client.NewBranch(f.one("remote"), metadata.Ref)
	if err != nil {
		return err
	}

	// The tag has to be an annotated tag on the server before artifacts can hang
	// off it: a release whose notes nobody wrote is a release page with no
	// description, and the artifacts would be the only thing on it.
	typ, err := c.Repo.Run(nil, "cat-file", "-t", "refs/tags/"+tag)
	if err != nil {
		return fmt.Errorf("no tag %s here; create and push the release first "+
			"(vole release create %s -F notes.md && git push --follow-tags)", tag, tag)
	}
	if strings.TrimSpace(string(typ)) != "tag" {
		return fmt.Errorf("%s is a lightweight tag; a release needs an annotated tag with notes "+
			"(git tag -a %s -F notes.md)", tag, tag)
	}

	remoteURL, err := client.RemoteURL(c.Repo.Dir, c.Remote)
	if err != nil {
		return err
	}
	arts := make([]metadata.Artifact, 0, len(paths))
	seen := map[string]string{}
	for _, p := range paths {
		name := filepath.Base(p)
		if err := metadata.ValidReleaseName(name); err != nil {
			return err
		}
		if prev, dup := seen[name]; dup && prev != p {
			return fmt.Errorf("two files would be attached as %q (%s and %s); rename one", name, prev, p)
		}
		seen[name] = p
	}

	tx, err := client.DialTransfer(remoteURL, "upload")
	if err != nil {
		return err
	}
	defer tx.Close()

	for _, p := range paths {
		name := filepath.Base(p)
		pointer, err := tx.Upload(p)
		if err != nil {
			return fmt.Errorf("upload %s: %w", p, err)
		}
		fmt.Printf("uploaded %s  %s  %s\n", name, format.Bytes(pointer.Size), format.OID(pointer.OID))
		arts = append(arts, metadata.Artifact{Name: name, OID: pointer.OID, Size: pointer.Size})
	}

	message := fmt.Sprintf("release: %s artifacts", tag)
	write := func() error { return metadata.WriteReleasePointers(c.Repo, metadata.Ref, tag, arts, message, c.Author) }
	if err := write(); err != nil {
		return err
	}
	if err := c.CommitAndPush(false, write); err != nil {
		return err
	}
	fmt.Printf("attached %d artifact(s) to %s on %s\n", len(arts), tag, metadata.Ref)
	return nil
}

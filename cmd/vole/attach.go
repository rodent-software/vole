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
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"rodent.software/vole/client"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

func cmdReleaseAttach(args []string) error {
	f, err := parseFlags(args, releaseGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(renderHelpText(releaseGroup))
		return nil
	}
	if err := f.checkAllowed("vole release attach"); err != nil {
		return err
	}
	if len(f.rest) < 2 {
		return usageErr{msg: "usage: vole release attach <tag> <file-or-directory>... [--remote <name>]"}
	}
	tag, paths := f.rest[0], f.rest[1:]
	if strings.Contains(tag, "/") {
		return fmt.Errorf("release tag %q must not contain '/'; an artifact path after it would be ambiguous", tag)
	}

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

	// A file is attached under its base name, which is what every existing
	// release does. A directory is attached as a tree relative to the directory
	// named on the command line, so `attach v0.2.0 dist` keeps `apt/Packages` and
	// `attach v0.2.0 dist/apt` publishes `Packages` at the release root.
	files, err := collectAttachFiles(paths)
	if err != nil {
		return err
	}

	tx, err := client.DialTransfer(remoteURL, "upload")
	if err != nil {
		return err
	}
	defer tx.Close()

	arts := make([]metadata.Artifact, 0, len(files))
	for _, file := range files {
		pointer, err := tx.Upload(file.source)
		if err != nil {
			return fmt.Errorf("upload %s: %w", file.source, err)
		}
		fmt.Printf("uploaded %s  %s  %s\n", file.target, format.Bytes(pointer.Size), format.OID(pointer.OID))
		arts = append(arts, metadata.Artifact{Name: file.target, OID: pointer.OID, Size: pointer.Size})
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

// attachFile is one source file and the path it is published under.
type attachFile struct{ source, target string }

// collectAttachFiles turns the command line into the exact set of paths a
// release will hold. It reads the filesystem but uploads nothing, so a refusal
// costs no bytes.
func collectAttachFiles(paths []string) ([]attachFile, error) {
	var files []attachFile
	seen := map[string]string{}
	add := func(source, target string) error {
		if err := metadata.ValidArtifactPath(target); err != nil {
			return fmt.Errorf("%s: %w", source, err)
		}
		if prev, dup := seen[target]; dup {
			if prev == source {
				return nil
			}
			return fmt.Errorf("two files would be attached as %q (%s and %s); rename one", target, prev, source)
		}
		seen[target] = source
		files = append(files, attachFile{source: source, target: target})
		return nil
	}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", p, err)
		}
		if info.IsDir() {
			root := filepath.Clean(p)
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					if d.Name() == ".git" {
						return filepath.SkipDir
					}
					return nil
				}
				if !d.Type().IsRegular() {
					return fmt.Errorf("%s: only regular files can be attached", path)
				}
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				return add(path, filepath.ToSlash(rel))
			})
			if err != nil {
				return nil, err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: not a regular file or directory", p)
		}
		if err := add(p, filepath.Base(p)); err != nil {
			return nil, err
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("nothing to attach")
	}
	sort.Slice(files, func(i, j int) bool { return files[i].target < files[j].target })
	for i := 1; i < len(files); i++ {
		if strings.HasPrefix(files[i].target, files[i-1].target+"/") {
			return nil, fmt.Errorf("attached paths %q and %q conflict: a path cannot be a file and a directory",
				files[i-1].target, files[i].target)
		}
	}
	return files, nil
}

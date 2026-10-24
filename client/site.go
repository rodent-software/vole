package client

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/rodent-software/vole/core/git"
)

// SiteDiff counts what a deploy would change, so a dry run says something more
// useful than "it would push".
type SiteDiff struct {
	Added   int
	Changed int
	Removed int
}

// Empty reports whether the deploy would change nothing.
func (d SiteDiff) Empty() bool { return d.Added == 0 && d.Changed == 0 && d.Removed == 0 }

// String renders the counts for a status line.
func (d SiteDiff) String() string {
	var parts []string
	for _, p := range []struct {
		n    int
		verb string
	}{{d.Added, "added"}, {d.Changed, "changed"}, {d.Removed, "removed"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.verb))
		}
	}
	if len(parts) == 0 {
		return "no changes"
	}
	return strings.Join(parts, ", ")
}

// DeploySite publishes a build directory as a snapshot of the branch. A site
// published by a workflow and a site published by a person have to be the same
// commit shape, so both use this function.
//
// dryRun stops before committing; deployed reports whether anything was pushed.
func DeploySite(b *Branch, dir, message string, dryRun bool) (diff SiteDiff, files int, deployed bool, err error) {
	contents, err := ReadSiteDir(dir)
	if err != nil {
		return diff, 0, false, err
	}
	if len(contents) == 0 {
		return diff, 0, false, fmt.Errorf("%s has no files to publish; `vole pages unpublish` takes a site down", dir)
	}
	// Deploy compares against what the server has, not against the local branch:
	// after an unpublish the local ref still holds the site that was taken down,
	// and a stale comparison would report "already published" for a 404.
	tip, err := SyncSiteRef(b.Repo, b.Remote, b.Ref)
	if err != nil {
		return diff, len(contents), false, err
	}
	current := map[string][]byte{}
	if tip != "" {
		if current, err = b.Repo.FlatTree(tip); err != nil {
			return diff, len(contents), false, err
		}
	}
	diff = CompareSite(current, contents)
	if dryRun || diff.Empty() {
		return diff, len(contents), false, nil
	}
	if message == "" {
		message = fmt.Sprintf("site: publish %d file(s)", len(contents))
	}
	apply := func() error { return CommitSite(b.Repo, b.Ref, contents, message, b.Author) }
	if err := apply(); err != nil {
		return diff, len(contents), false, err
	}
	if err := b.CommitAndPush(false, apply); err != nil {
		return diff, len(contents), false, err
	}
	return diff, len(contents), true, nil
}

// ReadSiteDir reads a directory into a flat path -> content map, which is exactly
// what a git tree is. `.git` is skipped, symlinks are skipped rather than followed
// (a site is bytes, and a link out of the directory would publish something the
// author never chose), and dotfiles are kept because `.nojekyll` and
// `.well-known/` are part of sites.
func ReadSiteDir(root string) (map[string][]byte, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", root)
	}
	files := map[string][]byte{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			fmt.Fprintf(os.Stderr, "skipping symlink %s\n", rel)
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// SyncSiteRef makes the local branch agree with the server and returns the
// server's tip, or "" when the branch is not published.
//
// A local branch is a cache of a ref, and this one is special: unpublishing drops
// it on the server while the clone keeps it, so a deploy that trusted the clone
// would say "already published" and leave the site 404ing. When the server has no
// such branch the local one is pruned, which also means a re-publish starts a
// fresh branch rather than resurrecting the one that was taken down.
func SyncSiteRef(g *git.Repo, remote, ref string) (string, error) {
	tip, err := LSRemote(g.Dir, remote, ref)
	if err != nil {
		return "", err
	}
	local, _ := g.RevParse(ref)
	switch {
	case tip == "" && local != "":
		if err := g.DeleteRef(ref); err != nil {
			return "", fmt.Errorf("drop the stale local %s: %w", ref, err)
		}
	case tip != "" && local != tip:
		if err := g.UpdateRef(ref, tip); err != nil {
			return "", fmt.Errorf("move the local %s to the server's tip: %w", ref, err)
		}
	}
	return tip, nil
}

// CommitSite replaces the branch's tree with files. CommitFiles starts from the
// current tree on every attempt, so a lost push race re-applies the snapshot onto
// the new tip instead of merging two builds.
func CommitSite(g *git.Repo, ref string, files map[string][]byte, msg, author string) error {
	_, err := git.CommitFiles(g, ref, func(cur map[string][]byte) error {
		for k := range cur {
			delete(cur, k)
		}
		for k, v := range files {
			cur[k] = v
		}
		return nil
	}, msg, author)
	return err
}

// CompareSite reports what a deploy would change.
func CompareSite(old, next map[string][]byte) SiteDiff {
	var d SiteDiff
	for path, content := range next {
		prev, ok := old[path]
		switch {
		case !ok:
			d.Added++
		case string(prev) != string(content):
			d.Changed++
		}
	}
	for path := range old {
		if _, ok := next[path]; !ok {
			d.Removed++
		}
	}
	return d
}

package main

// Site hosting is a branch, so managing a site is managing a branch. That is
// cheap to explain and cheap to build on: `git push origin pages` is the whole
// protocol, and everything here is sugar over it.
//
// The one thing the sugar buys is that a site is usually a *build directory*, and
// a build directory is a snapshot: `vole pages deploy dist` makes the branch's
// tree exactly those files, so the page that was deleted from the build stops
// being served. The alternative — a plain `git push` from a branch — leaves stale
// pages up forever unless somebody remembers to delete them.

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
)

func pagesUsage() string {
	return `usage: vole pages deploy [<dir>] [--branch <name>] [-m <text>] [--dry-run] [--remote <name>]
   or: vole pages status [--branch <name>] [--remote <name>]
   or: vole pages unpublish [--branch <name>] [--remote <name>]

A site is a branch: deploy replaces its tree with <dir> (default the current
directory), status reports what is published, and unpublish deletes the branch so
the site answers 404.

The site is served at <repo>.<pages_domain>, which the instance configures; if the
operator changed pages_ref, pass the same branch name here.`
}

func cmdPages(args []string) error {
	if len(args) == 0 {
		return usageErr{msg: "usage: vole pages deploy|status|unpublish [options]"}
	}
	switch args[0] {
	case "deploy":
		return cmdPagesDeploy(args[1:])
	case "status", "show":
		return cmdPagesStatus(args[1:])
	case "unpublish", "rm", "remove":
		return cmdPagesUnpublish(args[1:])
	case "-h", "--help", "help":
		fmt.Println(pagesUsage())
		return nil
	}
	return usagef("unknown pages subcommand %q", args[0])
}

// siteFlags are the options all three subcommands share.
func siteFlags(args []string) (*flags, error) {
	return parseFlags(args,
		flagSpec{long: "branch"},
		flagSpec{long: "remote"},
		flagSpec{long: "help", short: "h", boolean: true},
	)
}

// checkBranch rejects a name git would refuse, before it becomes a ref update.
func checkBranch(branch string) error {
	if branch == "" {
		return usagef("a branch name is required")
	}
	if err := exec.Command("git", "check-ref-format", "--branch", branch).Run(); err != nil {
		return usagef("%q is not a valid branch name", branch)
	}
	return nil
}

// openBranchCLI builds the same client for a caller that already knows its git
// directory and its URL — a CI runner working in its own clone.
func openBranchCLI(gitDir, url, branch, author string) (*branchCLI, error) {
	if err := checkBranch(branch); err != nil {
		return nil, err
	}
	return &branchCLI{git: gitx.Open(gitDir), remote: url, author: author,
		ref: "refs/heads/" + branch}, nil
}

// siteCLI resolves the branch and the remote a pages command talks to.
func siteCLI(f *flags) (*branchCLI, string, error) {
	branch := f.one("branch")
	if branch == "" {
		branch = "pages"
	}
	if err := checkBranch(branch); err != nil {
		return nil, "", err
	}
	c, err := newBranchCLI(f.one("remote"), "refs/heads/"+branch)
	if err != nil {
		return nil, "", err
	}
	if !hasRemote(c.git.Dir, c.remote) {
		return nil, "", fmt.Errorf("no remote named %q; a site lives on the server, so a clone "+
			"with no remote has no site to manage", c.remote)
	}
	return c, branch, nil
}

func cmdPagesDeploy(args []string) error {
	f, err := parseFlags(args,
		flagSpec{long: "branch"},
		flagSpec{long: "remote"},
		flagSpec{long: "message", short: "m"},
		flagSpec{long: "dry-run", boolean: true},
		flagSpec{long: "help", short: "h", boolean: true},
	)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Println(pagesUsage())
		return nil
	}
	if len(f.rest) > 1 {
		return usageErr{msg: "usage: vole pages deploy [<dir>] [--branch <name>] [-m <text>] [--dry-run]"}
	}
	dir := "."
	if len(f.rest) == 1 {
		dir = f.rest[0]
	}
	c, branch, err := siteCLI(f)
	if err != nil {
		return err
	}
	diff, files, deployed, err := deploySite(c, branch, dir, f.one("message"), f.has("dry-run"))
	if err != nil {
		return err
	}
	if f.has("dry-run") {
		fmt.Printf("would publish %d file(s) to %s: %s\n", files, branch, diff)
		return nil
	}
	if !deployed {
		fmt.Printf("already published: %s matches %s\n", branch, dir)
		return nil
	}
	fmt.Printf("published %d file(s) to %s: %s\n", files, branch, diff)
	fmt.Printf("live within a second at <repo>.<pages_domain>; the instance decides the domain\n")
	return nil
}

// deploySite is the whole deploy, shared by the CLI and the CI runner: a site
// published by a workflow and a site published by a person have to be the same
// commit shape, or one of them will surprise the other.
//
// dryRun stops before committing; deployed reports whether anything was pushed.
func deploySite(c *branchCLI, branch, dir, message string, dryRun bool) (diff siteDiff, files int, deployed bool, err error) {
	contents, err := readSiteDir(dir)
	if err != nil {
		return diff, 0, false, err
	}
	if len(contents) == 0 {
		return diff, 0, false, fmt.Errorf("%s has no files to publish; `vole pages unpublish` takes a site down", dir)
	}
	// Deploy compares against what the server has, not against the local branch:
	// after an unpublish the local ref still holds the site that was taken down,
	// and a stale comparison would report "already published" for a 404.
	tip, err := syncSiteRef(c.git, c.remote, c.ref)
	if err != nil {
		return diff, len(contents), false, err
	}
	current := map[string][]byte{}
	if tip != "" {
		if current, err = c.git.FlatTree(tip); err != nil {
			return diff, len(contents), false, err
		}
	}
	diff = compareSite(current, contents)
	if dryRun || diff.empty() {
		return diff, len(contents), false, nil
	}
	if message == "" {
		message = fmt.Sprintf("site: publish %d file(s)", len(contents))
	}
	apply := func() error { return commitSite(c.git, c.ref, contents, message, c.author) }
	if err := apply(); err != nil {
		return diff, len(contents), false, err
	}
	if err := c.commitAndPush(false, apply); err != nil {
		return diff, len(contents), false, err
	}
	return diff, len(contents), true, nil
}

func cmdPagesStatus(args []string) error {
	f, err := siteFlags(args)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Println(pagesUsage())
		return nil
	}
	if len(f.rest) != 0 {
		return usageErr{msg: "usage: vole pages status [--branch <name>] [--remote <name>]"}
	}
	c, branch, err := siteCLI(f)
	if err != nil {
		return err
	}
	// Ask the server, not the clone: a local branch outlives an unpublish, and a
	// status line that says "published" for a site that 404s is worse than none.
	tip, err := lsRemote(c.git.Dir, c.remote, c.ref)
	if err != nil {
		return err
	}
	if tip == "" {
		fmt.Printf("no site published on %s\n", branch)
		fmt.Printf("publish one with: vole pages deploy <dir>\n")
		return nil
	}
	rev, err := c.git.RevParse(c.ref)
	if err != nil || rev == "" {
		rev = tip // fetched a moment ago, but read from the server's answer either way
	}
	entries, err := c.git.LsTreeR(rev)
	if err != nil {
		return fmt.Errorf("read the published tree: %w", err)
	}
	var bytes int64
	for _, e := range entries {
		if e.Type == "blob" {
			bytes += blobSize(c.git, e.SHA)
		}
	}
	log, _ := c.git.Log(rev, 1)
	subject, when := "", int64(0)
	if len(log) > 0 {
		subject, when = log[0].Subject, log[0].When
	}
	fmt.Printf("branch   %s at %.12s\n", branch, rev)
	fmt.Printf("commit   %s (%s)\n", subject, siteWhen(when))
	fmt.Printf("contents %d file(s), %s\n", len(entries), humanSize(bytes))
	// The domain is instance configuration, and a clone has no way to read it, so
	// the command says what it knows rather than guessing a URL that might 404.
	fmt.Printf("served   <repo>.<pages_domain>, as this instance configures it\n")
	return nil
}

func cmdPagesUnpublish(args []string) error {
	f, err := siteFlags(args)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Println(pagesUsage())
		return nil
	}
	if len(f.rest) != 0 {
		return usageErr{msg: "usage: vole pages unpublish [--branch <name>] [--remote <name>]"}
	}
	c, branch, err := siteCLI(f)
	if err != nil {
		return err
	}
	tip, err := lsRemote(c.git.Dir, c.remote, c.ref)
	if err != nil {
		return err
	}
	if tip == "" {
		fmt.Printf("nothing to unpublish: %s is not published\n", branch)
		return nil
	}
	if !hasRemote(c.git.Dir, c.remote) {
		return fmt.Errorf("no remote named %q; unpublishing means deleting the branch on the server", c.remote)
	}
	// Deleting a branch is a normal push of nothing, so the same ACL, the same
	// protection rules and the same hook decide it.
	cmd := exec.Command("git", "push", "--quiet", c.remote, ":"+c.ref)
	cmd.Dir = c.git.Dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("delete %s on %s: %w: %s", branch, c.remote, err, strings.TrimSpace(stderr.String()))
	}
	fmt.Printf("unpublished %s; the site answers 404 within a second\n", branch)
	if rev, err := c.git.RevParse(c.ref); err == nil && rev != "" {
		// The local branch is a cache and now disagrees with the server. Say so
		// rather than deleting a ref that may have been the user's own.
		fmt.Printf("your local %s still points at %s; git branch -D %s to drop it\n",
			branch, rev[:min(8, len(rev))], branch)
	}
	return nil
}

// lsRemote asks a URL or a remote name where a ref points, or "" when it is gone.
// A clone is a cache — after an unpublish the local branch survives — so every pages
// command reads the live state from the server instead of from the checkout.
// It works outside a repository too, which is what lets a runner check a ref in a
// checkout it does not own.
func lsRemote(gitDir, remote, ref string) (string, error) {
	cmd := exec.Command("git", "ls-remote", "--quiet", remote, ref)
	cmd.Dir = gitDir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("ask %s about %s: %w: %s", remote, ref, err, strings.TrimSpace(stderr.String()))
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[1] == ref {
			return f[0], nil
		}
	}
	return "", nil
}

// ---------- the tree work ----------

// readSiteDir reads a directory into a flat path -> content map, which is exactly
// what a git tree is. `.git` is skipped, symlinks are skipped rather than followed
// (a site is bytes, and a link out of the directory would publish something the
// author never chose), and dotfiles are kept because `.nojekyll` and
// `.well-known/` are part of sites.
func readSiteDir(root string) (map[string][]byte, error) {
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

// syncSiteRef makes the local branch agree with the server and returns the
// server's tip, or "" when the branch is not published.
//
// A local branch is a cache of a ref, and this one is special: unpublishing drops
// it on the server while the clone keeps it, so a deploy that trusted the clone
// would say "already published" and leave the site 404ing. When the server has no
// such branch the local one is pruned, which also means a re-publish starts a
// fresh branch rather than resurrecting the one that was taken down.
func syncSiteRef(g *gitx.Repo, remote, ref string) (string, error) {
	tip, err := lsRemote(g.Dir, remote, ref)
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

// commitSite replaces the branch's tree with files. CommitFiles starts from the
// current tree on every attempt, so a lost push race re-applies the snapshot onto
// the new tip instead of merging two builds.
func commitSite(g *gitx.Repo, ref string, files map[string][]byte, msg, author string) error {
	_, err := gitx.CommitFiles(g, ref, func(cur map[string][]byte) error {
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

// siteWhen formats a commit time for the status line. A date is enough here: a
// site is not a feed, and "2d ago" invites the reader to work out the date.
func siteWhen(epoch int64) string {
	if epoch == 0 {
		return "unknown"
	}
	return time.Unix(epoch, 0).UTC().Format("2006-01-02 15:04 UTC")
}

func blobSize(g *gitx.Repo, sha string) int64 {
	out, err := g.Run(nil, "cat-file", "-s", sha)
	if err != nil {
		return 0
	}
	var n int64
	fmt.Sscan(strings.TrimSpace(string(out)), &n)
	return n
}

// siteDiff counts what a deploy would change, so a dry run says something more
// useful than "it would push".
type siteDiff struct {
	Added   int
	Changed int
	Removed int
}

func compareSite(old, next map[string][]byte) siteDiff {
	var d siteDiff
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

func (d siteDiff) empty() bool { return d.Added == 0 && d.Changed == 0 && d.Removed == 0 }

func (d siteDiff) String() string {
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

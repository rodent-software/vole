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
	"os"
	"os/exec"
	"strings"
	"time"

	"rodent.software/vole/client"
	"rodent.software/vole/core/git"
	"rodent.software/vole/internal/format"
)

var pagesGroup = &group{
	Name:    "pages",
	Summary: "publish a branch as a static website",
	Flags: []flagSpec{
		{long: "branch", arg: "<name>", desc: "the branch that holds the site (default pages, or the instance's pages_ref)"},
		{long: "remote", arg: "<name>", desc: "the remote naming the instance (default origin)"},
		{long: "message", short: "m", arg: "<text>", desc: "commit message for the publish"},
		{long: "file", short: "F", arg: "<file>", desc: "read the commit message from a file"},
		{long: "dry-run", boolean: true, desc: "report what deploy would publish, and publish nothing"},
	},
	Subs: []subcommand{
		{Name: "deploy", Synopsis: "pages deploy [<dir>] [--branch <name>] [-m <text> | -F <file>] [--dry-run] [--remote <name>]", Flags: []string{"branch", "remote", "message", "file", "dry-run"}, Notes: []string{"Replaces the branch's tree with <dir> (default the current directory), so a page deleted from the build stops being served."}},
		{Name: "status|show", Synopsis: "pages status [--branch <name>] [--remote <name>]", Flags: []string{"branch", "remote"}, Notes: []string{"Reports what is published on the branch."}},
		{Name: "unpublish|rm|remove", Synopsis: "pages unpublish [--branch <name>] [--remote <name>]", Flags: []string{"branch", "remote"}, Notes: []string{"Deletes the branch, so the site answers 404. `rm` and `remove` are accepted for the same command."}},
	},
	Notes: []string{
		"The site is served at <repo>.<pages_domain>, which the instance configures;\n" +
			"if the operator changed `pages_ref`, pass the same branch name here.",
	},
	See: []seeAlso{{"Sites", "sites.md"}},
}

func cmdPages(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(pagesGroup))
		return usageErr{msg: "no pages subcommand given"}
	}
	switch args[0] {
	case "deploy":
		return cmdPagesDeploy(args[1:])
	case "status", "show":
		return cmdPagesStatus(args[1:])
	case "unpublish", "rm", "remove":
		return cmdPagesUnpublish(args[1:])
	case "-h", "--help", "help":
		fmt.Print(renderHelpText(pagesGroup))
		return nil
	}
	fmt.Fprint(os.Stderr, renderHelpText(pagesGroup))
	return usagef("unknown pages subcommand %q", args[0])
}

// siteFlags are the options all three subcommands share.
func siteFlags(args []string) (*flags, error) {
	return parseFlags(args, pagesGroup.Flags...)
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

// siteCLI resolves the branch and the remote a pages command talks to.
func siteCLI(f *flags) (*client.Branch, string, error) {
	branch := f.one("branch")
	if branch == "" {
		branch = "pages"
	}
	if err := checkBranch(branch); err != nil {
		return nil, "", err
	}
	c, err := client.NewBranch(f.one("remote"), "refs/heads/"+branch)
	if err != nil {
		return nil, "", err
	}
	if !client.HasRemote(c.Repo.Dir, c.Remote) {
		return nil, "", fmt.Errorf("no remote named %q; a site lives on the server, so a clone "+
			"with no remote has no site to manage", c.Remote)
	}
	return c, branch, nil
}

func cmdPagesDeploy(args []string) error {
	f, err := parseFlags(args,
		pagesGroup.Flags...,
	)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(renderHelpText(pagesGroup))
		return nil
	}
	if err := f.checkAllowed("vole pages deploy"); err != nil {
		return err
	}
	if len(f.rest) > 1 {
		return usageErr{msg: "usage: vole pages deploy [<dir>] [--branch <name>] [-m <text> | -F <file>] [--dry-run]"}
	}
	dir := "."
	if len(f.rest) == 1 {
		dir = f.rest[0]
	}
	message, err := readBody(f)
	if err != nil {
		return err
	}
	c, branch, err := siteCLI(f)
	if err != nil {
		return err
	}
	diff, files, deployed, err := client.DeploySite(c, dir, message, f.has("dry-run"))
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

func cmdPagesStatus(args []string) error {
	f, err := siteFlags(args)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Print(renderHelpText(pagesGroup))
		return nil
	}
	if err := f.checkAllowed("vole pages status"); err != nil {
		return err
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
	tip, err := client.LSRemote(c.Repo.Dir, c.Remote, c.Ref)
	if err != nil {
		return err
	}
	if tip == "" {
		fmt.Printf("no site published on %s\n", branch)
		fmt.Printf("publish one with: vole pages deploy <dir>\n")
		return nil
	}
	rev, err := c.Repo.RevParse(c.Ref)
	if err != nil || rev == "" {
		rev = tip // fetched a moment ago, but read from the server's answer either way
	}
	entries, err := c.Repo.LsTreeR(rev)
	if err != nil {
		return fmt.Errorf("read the published tree: %w", err)
	}
	var bytes int64
	for _, e := range entries {
		if e.Type == "blob" {
			bytes += blobSize(c.Repo, e.SHA)
		}
	}
	log, _ := c.Repo.Log(rev, 1)
	subject, when := "", int64(0)
	if len(log) > 0 {
		subject, when = log[0].Subject, log[0].When
	}
	fmt.Printf("branch   %s at %.12s\n", branch, rev)
	fmt.Printf("commit   %s (%s)\n", subject, siteWhen(when))
	fmt.Printf("contents %d file(s), %s\n", len(entries), format.Bytes(bytes))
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
		fmt.Print(renderHelpText(pagesGroup))
		return nil
	}
	if err := f.checkAllowed("vole pages unpublish"); err != nil {
		return err
	}
	if len(f.rest) != 0 {
		return usageErr{msg: "usage: vole pages unpublish [--branch <name>] [--remote <name>]"}
	}
	c, branch, err := siteCLI(f)
	if err != nil {
		return err
	}
	tip, err := client.LSRemote(c.Repo.Dir, c.Remote, c.Ref)
	if err != nil {
		return err
	}
	if tip == "" {
		fmt.Printf("nothing to unpublish: %s is not published\n", branch)
		return nil
	}
	if !client.HasRemote(c.Repo.Dir, c.Remote) {
		return fmt.Errorf("no remote named %q; unpublishing means deleting the branch on the server", c.Remote)
	}
	// Deleting a branch is a normal push of nothing, so the same ACL, the same
	// protection rules and the same hook decide it.
	cmd := exec.Command("git", "push", "--quiet", c.Remote, ":"+c.Ref)
	cmd.Dir = c.Repo.Dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("delete %s on %s: %w: %s", branch, c.Remote, err, strings.TrimSpace(stderr.String()))
	}
	fmt.Printf("unpublished %s; the site answers 404 within a second\n", branch)
	if rev, err := c.Repo.RevParse(c.Ref); err == nil && rev != "" {
		// The local branch is a cache and now disagrees with the server. Say so
		// rather than deleting a ref that may have been the user's own.
		fmt.Printf("your local %s still points at %s; git branch -D %s to drop it\n",
			branch, rev[:min(8, len(rev))], branch)
	}
	return nil
}

// siteWhen formats a commit time for the status line. A date is enough here: a
// site is not a feed, and "2d ago" invites the reader to work out the date.
func siteWhen(epoch int64) string {
	if epoch == 0 {
		return "unknown"
	}
	return time.Unix(epoch, 0).UTC().Format("2006-01-02 15:04 UTC")
}

func blobSize(g *git.Repo, sha string) int64 {
	out, err := g.Run(nil, "cat-file", "-s", sha)
	if err != nil {
		return 0
	}
	var n int64
	if _, err := fmt.Sscan(strings.TrimSpace(string(out)), &n); err != nil {
		return 0
	}
	return n
}

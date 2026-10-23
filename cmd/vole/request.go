package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/issues"
	"github.com/rodent-software/vole/internal/requests"
)

func requestUsage() string {
	return `usage: vole request <command> [options] [args]

  new      --title <text> --base <branch> [--head <rev>] [-m <text> | -F <file>]
  list     [--state open|closed]
  show     <id>
  comment  <id> [-m <text> | -F <file>] [--path <file> --line <n> [--side new|old]]
  edit-comment | rm-comment <id> <comment-id> [-m <text> | -F <file>]
  update   <id> [--head <rev>] [-m <text> | -F <file>]
  approve  <id> [--as <user>]
  close    <id>

--no-push commits locally without pushing; -- ends option parsing. A comment is
yours to edit or delete; an admin may repair somebody else's, audited.`
}

// cmdRequest implements the change-request commands. A request is a promise to
// land one specific commit; approving it approves that commit, not the branch.
func cmdRequest(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, requestUsage()+"\n")
		return usageErr{msg: "no request subcommand given"}
	}
	sub := args[0]
	specs := []flagSpec{
		{long: "title", short: "t"},
		{long: "base", short: "b"},
		{long: "head", short: "H"},
		{long: "message", short: "m"},
		{long: "file", short: "F"},
		{long: "as"},
		{long: "path"},
		{long: "line"},
		{long: "side"},
		{long: "state"},
		{long: "remote"},
		{long: "format"},
		{long: "no-push", boolean: true},
	}
	f, err := parseFlags(args[1:], specs...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stderr, requestUsage())
		return nil
	}

	c, err := newBranchCLI(f.one("remote"), issues.Ref)
	if err != nil {
		return err
	}
	// The author of a request is the account the key resolves to. Reading needs
	// no identity; writing does.
	var who *actor
	var whoErr error
	if sub != "list" && sub != "show" {
		who, whoErr = resolveActor(c)
	}
	author := ""
	if who != nil {
		author = who.Name
	}
	noPush := f.has("no-push")
	// Approvals are keyed by account id, so `approve --as` still needs the id for
	// a name. The roster is one SSH verb away, on the same key.
	ros, rosterErr := loadRoster(c.git.Dir, c.remote)

	switch sub {
	case "new":
		title := strings.TrimSpace(f.one("title"))
		if title == "" {
			return usagef("--title is required")
		}
		base := strings.TrimSpace(f.one("base"))
		if base == "" {
			base = "main"
		}
		head, err := resolveHead(c, f.one("head"))
		if err != nil {
			return err
		}
		body, err := readBody(f)
		if err != nil {
			return err
		}
		if whoErr != nil {
			return fmt.Errorf("cannot resolve your account for a change request: %w", whoErr)
		}
		r, err := requests.New(title, body, author, who.ID, base, head, time.Now())
		if err != nil {
			return err
		}
		reapply := func() error { return requests.Create(c.git, r, author) }
		if err := reapply(); err != nil {
			return err
		}
		if err := c.commitAndPush(noPush, reapply); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\t%s\t%s\n", r.ID, r.Base, shortID(r.Head), r.Title)
		if u := who.page("requests", r.ID, ""); u != "" {
			fmt.Fprintf(os.Stderr, "opened at %s\n", u)
		}
		return nil

	case "comment", "edit-comment", "rm-comment":
		if len(f.rest) == 0 {
			return usagef("usage: vole request %s <id> ...", sub)
		}
		r, err := getRequest(c, f.rest[0])
		if err != nil {
			return err
		}
		body := ""
		if sub != "rm-comment" {
			if body, err = readBody(f); err != nil {
				return err
			}
			if strings.TrimSpace(body) == "" {
				return usagef("a comment needs a body: use -m or -F")
			}
		}
		var commentID string
		if sub != "comment" {
			if len(f.rest) != 2 {
				return usagef("usage: vole request %s <id> <comment-id> [-m <text> | -F <file>]", sub)
			}
			if commentID, err = resolveRequestCommentID(c, r.ID, f.rest[1]); err != nil {
				return err
			}
		} else if len(f.rest) != 1 {
			return usagef("usage: vole request comment <id> [-m <text> | -F <file>]")
		}

		if sub == "comment" {
			// An anchor is all of path, line and side; a half anchor is a mistake.
			path := strings.TrimSpace(f.one("path"))
			anchor := (*issues.Anchor)(nil)
			if path != "" {
				line, convErr := strconv.Atoi(f.one("line"))
				if convErr != nil || line < 1 {
					return usagef("--path needs --line <n> (the line the comment is about)")
				}
				side := f.one("side")
				if side == "" {
					side = "new"
				}
				anchor, err = anchorFor(c, r, path, line, side)
				if err != nil {
					return err
				}
			} else if f.given("line") || f.given("side") {
				return usagef("--line and --side only mean something with --path")
			}
			cm, err := requests.NewComment(body, author, time.Now())
			if err != nil {
				return err
			}
			cm.Anchor = anchor
			reapply := func() error { return requests.AddComment(c.git, r.ID, cm, author) }
			if err := reapply(); err != nil {
				return err
			}
			if err := c.commitAndPush(noPush, reapply); err != nil {
				return err
			}
			note := "commented on " + r.ID
			if u := who.page("requests", r.ID, "c-"+cm.ID); u != "" {
				note += " at " + u
			}
			fmt.Fprintln(os.Stderr, note)
			fmt.Println(cm.ID)
			return nil
		}

		reapply := func() error {
			if sub == "edit-comment" {
				_, err := requests.EditComment(c.git, r.ID, commentID, body, author)
				return err
			}
			_, err := requests.DeleteComment(c.git, r.ID, commentID, author)
			return err
		}
		if err := reapply(); err != nil {
			return err
		}
		if err := c.commitAndPush(noPush, reapply); err != nil {
			return err
		}
		verb := "edited"
		if sub == "rm-comment" {
			verb = "deleted"
		}
		fmt.Fprintf(os.Stderr, "%s comment %s on %s\n", verb, shortID(commentID), r.ID)
		return nil

	case "list":
		list, err := requests.Load(c.git, requests.Ref)
		if err != nil {
			return err
		}
		want := f.one("state")
		format := f.one("format")
		n := 0
		for _, r := range list {
			if want != "" && r.State != want {
				continue
			}
			n++
			switch format {
			case "json":
				fmt.Printf(`{"id":%q,"title":%q,"state":%q,"base":%q,"head":%q,"author":%q,"approvals":%d}`+"\n",
					r.ID, r.Title, r.State, r.Base, r.Head, r.Author, len(r.Approvals))
			default:
				fmt.Printf("%s\t%s\t%s\t%d/%d\t%s\n", r.ID, r.State, r.Base, matchingApprovals(r), 1, r.Title)
			}
		}
		if n == 0 {
			fmt.Fprintln(os.Stderr, "no change requests")
		}
		return nil

	case "show":
		if len(f.rest) != 1 {
			return usagef("usage: vole request show <id>")
		}
		r, err := getRequest(c, f.rest[0])
		if err != nil {
			return err
		}
		fmt.Printf("id:      %s\n", r.ID)
		fmt.Printf("title:   %s\n", r.Title)
		fmt.Printf("state:   %s\n", r.State)
		fmt.Printf("author:  %s\n", r.Author)
		fmt.Printf("base:    %s\n", r.Base)
		fmt.Printf("head:    %s\n", r.Head)
		if line := mergeLine(c, r); line != "" {
			fmt.Printf("merge:   %s\n", line)
		}
		if len(r.Approvals) == 0 {
			fmt.Printf("approved: (none)\n")
		}
		for _, a := range r.Approvals {
			mark := "stale"
			if a.Head == r.Head && a.Base == r.Base {
				mark = "current"
			}
			who := a.Principal
			if ros != nil {
				who = ros.nameFor(a.Principal)
			}
			fmt.Printf("approved: %s (%s, head %s)\n", who, mark, shortID(a.Head))
		}
		if strings.TrimSpace(r.Description) != "" {
			fmt.Printf("\n%s\n", strings.TrimRight(r.Description, "\n"))
		}
		for _, cm := range r.Comments {
			fmt.Printf("\n--- %s %s (%s) ---\n%s", cm.ID, cm.Author,
				cm.Created.Format(time.RFC3339), strings.TrimRight(cm.Body, "\n")+"\n")
		}
		return nil

	case "update":
		if len(f.rest) != 1 {
			return usagef("usage: vole request update <id> [--head <rev>]")
		}
		r, err := getRequest(c, f.rest[0])
		if err != nil {
			return err
		}
		head := r.Head
		if v := f.one("head"); v != "" {
			head, err = resolveHead(c, v)
			if err != nil {
				return err
			}
		}
		if head == r.Head {
			return usagef("nothing to update: pass --head <rev>")
		}
		var out *requests.Request
		reapply := func() error {
			var uerr error
			out, uerr = requests.SetHead(c.git, r.ID, head, author)
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\t%s\n", out.ID, shortID(out.Head), out.Title)
		fmt.Fprintf(os.Stderr, "note: existing approvals named the old head and no longer apply\n")
		return c.commitAndPush(noPush, reapply)

	case "approve":
		if len(f.rest) != 1 {
			return usagef("usage: vole request approve <id> [--as <user>]")
		}
		principal := sanitizeAuthor(f.one("as"))
		if principal == "" {
			principal = author
		}
		if rosterErr != nil {
			return rosterErr
		}
		principalID, err := ros.idFor(principal)
		if err != nil {
			return err
		}
		r, err := getRequest(c, f.rest[0])
		if err != nil {
			return err
		}
		var out *requests.Request
		reapply := func() error {
			var uerr error
			out, uerr = requests.Approve(c.git, r.ID, principalID, time.Now(), principal)
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "approved %s at head %s as %s\n", out.ID, shortID(out.Head), principal)
		return c.commitAndPush(noPush, reapply)

	case "close", "reopen":
		if len(f.rest) != 1 {
			return usagef("usage: vole request %s <id>", sub)
		}
		state := "closed"
		if sub == "reopen" {
			state = "open"
		}
		r, err := getRequest(c, f.rest[0])
		if err != nil {
			return err
		}
		var out *requests.Request
		reapply := func() error {
			var uerr error
			out, uerr = requests.SetState(c.git, r.ID, state, author)
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\t%s\n", out.ID, out.State, out.Title)
		return c.commitAndPush(noPush, reapply)
	}
	return usagef("unknown request subcommand %q", sub)
}

// mergeLine answers the question the review page answers, from the clone: does
// this head still merge into its base? It says nothing it cannot check, and says
// so when the head has not been fetched — a reviewer who has not run `git fetch`
// should learn that rather than read an unchecked branch as clean.
func mergeLine(c *branchCLI, r *requests.Request) string {
	if !r.Open() || r.Head == "" {
		return ""
	}
	if head, _ := c.git.RevParse(r.Head); head == "" {
		return fmt.Sprintf("cannot check: %s is not in this clone (git fetch %s)", shortID(r.Head), c.remote)
	}
	base := ""
	for _, ref := range []string{"refs/remotes/" + c.remote + "/" + r.Base, "refs/heads/" + r.Base} {
		if sha, _ := c.git.RevParse(ref); sha != "" {
			base = sha
			break
		}
	}
	if base == "" {
		return ""
	}
	paths, err := c.git.MergeConflicts(base, r.Head)
	if err != nil {
		return ""
	}
	if len(paths) > 0 {
		return fmt.Sprintf("CONFLICT with %s in %s — rebase before landing", r.Base, strings.Join(paths, ", "))
	}
	return fmt.Sprintf("clean against %s", r.Base)
}

// resolveRequestCommentID resolves a typed comment id against one request's
// thread, the way issue and comment ids are resolved: a prefix is enough, and an
// ambiguous one names its matches instead of guessing.
func resolveRequestCommentID(c *branchCLI, requestID, given string) (string, error) {
	given = strings.ToUpper(strings.TrimSpace(given))
	if given == "" {
		return "", usagef("a comment id is required")
	}
	r, err := getRequest(c, requestID)
	if err != nil {
		return "", err
	}
	var matches []string
	for _, cm := range r.Comments {
		if cm.ID == given {
			return cm.ID, nil
		}
		if strings.HasPrefix(cm.ID, given) {
			matches = append(matches, cm.ID)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("no comment matching %q on %s", given, requestID)
	default:
		return "", fmt.Errorf("%q matches %d comments: %s", given, len(matches), strings.Join(matches, ", "))
	}
}

// anchorFor computes the anchor a review comment will carry: the blob of the file
// on the side being reviewed, and a check that the line exists in it. It requires
// the commits in the clone — the reviewer was looking at them — and says so rather
// than writing an anchor it cannot compute.
func anchorFor(c *branchCLI, r *requests.Request, path string, line int, side string) (*issues.Anchor, error) {
	if side != "new" && side != "old" {
		return nil, usagef("--side must be new (the head's file) or old (what it changed from)")
	}
	head, _ := c.git.RevParse(r.Head)
	if head == "" {
		return nil, fmt.Errorf("%s is not in this clone; git fetch %s before commenting on a line",
			shortID(r.Head), c.remote)
	}
	commit := head
	if side == "old" {
		base := ""
		for _, ref := range []string{"refs/remotes/" + c.remote + "/" + r.Base, "refs/heads/" + r.Base} {
			if sha, _ := c.git.RevParse(ref); sha != "" {
				base = sha
				break
			}
		}
		if base == "" {
			return nil, fmt.Errorf("cannot find %s in this clone; it is the old side of the review (git fetch %s)", r.Base, c.remote)
		}
		mb, err := c.git.MergeBase(base, head)
		if err != nil || mb == "" {
			return nil, fmt.Errorf("cannot find where %s diverged from %s", r.Base, shortID(head))
		}
		commit = mb
	}
	blob, err := c.git.RevParseAny(commit + ":" + path)
	if err != nil || blob == "" {
		return nil, fmt.Errorf("%s does not exist on the %s side (%s)", path, side, shortID(commit))
	}
	content, err := c.git.BlobBySHA(blob)
	if err != nil {
		return nil, err
	}
	lines := strings.Count(string(content), "\n")
	if !strings.HasSuffix(string(content), "\n") && len(content) > 0 {
		lines++
	}
	if line > lines {
		return nil, fmt.Errorf("%s has %d line(s) on the %s side; --line %d is past the end", path, lines, side, line)
	}
	return &issues.Anchor{Path: path, Side: side, Line: line, Blob: blob}, nil
}

// resolveHead turns a branch, tag or commit into the full id the approval will
// name. Ambiguous short ids are refused rather than guessed.
func resolveHead(c *branchCLI, rev string) (string, error) {
	if rev == "" {
		rev = "HEAD"
	}
	out, err := c.git.RevParseFull(rev)
	if err != nil || out == "" {
		return "", fmt.Errorf("%q does not name a commit", rev)
	}
	return out, nil
}

func getRequest(c *branchCLI, id string) (*requests.Request, error) {
	list, err := requests.Load(c.git, requests.Ref)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		if r.ID == id || (len(id) >= 4 && strings.HasPrefix(r.ID, strings.ToUpper(id))) {
			return r, nil
		}
	}
	return nil, fmt.Errorf("no change request matches %q", id)
}

func matchingApprovals(r *requests.Request) int {
	n := 0
	for _, a := range r.Approvals {
		if a.Head == r.Head && a.Base == r.Base {
			n++
		}
	}
	return n
}

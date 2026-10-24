package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/client"
	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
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

	c, err := client.NewBranch(f.one("remote"), metadata.Ref)
	if err != nil {
		return err
	}
	// The author of a request is the account the key resolves to. Reading needs
	// no identity; writing does.
	var who *client.Actor
	var whoErr error
	if sub != "list" && sub != "show" {
		who, whoErr = client.ResolveActor(c)
	}
	author := ""
	if who != nil {
		author = who.Name
	}
	noPush := f.has("no-push")
	// Approvals are keyed by account id, so `approve --as` still needs the id for
	// a name. The roster is one SSH verb away, on the same key.
	ros, rosterErr := client.LoadRoster(c.Repo.Dir, c.Remote)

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
		head, err := client.ResolveHead(c, f.one("head"))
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
		r, err := metadata.NewRequest(title, body, author, who.ID, base, head, time.Now())
		if err != nil {
			return err
		}
		reapply := func() error { return metadata.CreateRequest(c.Repo, r, author) }
		if err := reapply(); err != nil {
			return err
		}
		if err := c.CommitAndPush(noPush, reapply); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\t%s\t%s\n", r.ID, r.Base, format.ID(r.Head), r.Title)
		if u := who.Page("requests", r.ID, ""); u != "" {
			fmt.Fprintf(os.Stderr, "opened at %s\n", u)
		}
		return nil

	case "comment", "edit-comment", "rm-comment":
		if len(f.rest) == 0 {
			return usagef("usage: vole request %s <id> ...", sub)
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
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
			if commentID, err = client.ResolveRequestCommentID(c, r.ID, f.rest[1]); err != nil {
				return err
			}
		} else if len(f.rest) != 1 {
			return usagef("usage: vole request comment <id> [-m <text> | -F <file>]")
		}

		if sub == "comment" {
			// An anchor is all of path, line and side; a half anchor is a mistake.
			path := strings.TrimSpace(f.one("path"))
			anchor := (*metadata.Anchor)(nil)
			if path != "" {
				line, convErr := strconv.Atoi(f.one("line"))
				if convErr != nil || line < 1 {
					return usagef("--path needs --line <n> (the line the comment is about)")
				}
				side := f.one("side")
				if side == "" {
					side = "new"
				}
				if side != "new" && side != "old" {
					return usagef("--side must be new (the head's file) or old (what it changed from)")
				}
				anchor, err = client.AnchorFor(c, r, path, line, side)
				if err != nil {
					return err
				}
			} else if f.given("line") || f.given("side") {
				return usagef("--line and --side only mean something with --path")
			}
			cm, err := metadata.NewRequestComment(body, author, time.Now())
			if err != nil {
				return err
			}
			cm.Anchor = anchor
			reapply := func() error { return metadata.AddRequestComment(c.Repo, r.ID, cm, author) }
			if err := reapply(); err != nil {
				return err
			}
			if err := c.CommitAndPush(noPush, reapply); err != nil {
				return err
			}
			note := "commented on " + r.ID
			if u := who.Page("requests", r.ID, "c-"+cm.ID); u != "" {
				note += " at " + u
			}
			fmt.Fprintln(os.Stderr, note)
			fmt.Println(cm.ID)
			return nil
		}

		reapply := func() error {
			if sub == "edit-comment" {
				_, err := metadata.EditRequestComment(c.Repo, r.ID, commentID, body, author)
				return err
			}
			_, err := metadata.DeleteRequestComment(c.Repo, r.ID, commentID, author)
			return err
		}
		if err := reapply(); err != nil {
			return err
		}
		if err := c.CommitAndPush(noPush, reapply); err != nil {
			return err
		}
		verb := "edited"
		if sub == "rm-comment" {
			verb = "deleted"
		}
		fmt.Fprintf(os.Stderr, "%s comment %s on %s\n", verb, format.ID(commentID), r.ID)
		return nil

	case "list":
		list, err := metadata.LoadRequests(c.Repo, metadata.Ref)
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
				fmt.Printf("%s\t%s\t%s\t%d/%d\t%s\n", r.ID, r.State, r.Base, r.CurrentApprovals(), 1, r.Title)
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
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		fmt.Printf("id:      %s\n", r.ID)
		fmt.Printf("title:   %s\n", r.Title)
		fmt.Printf("state:   %s\n", r.State)
		fmt.Printf("author:  %s\n", r.Author)
		fmt.Printf("base:    %s\n", r.Base)
		fmt.Printf("head:    %s\n", r.Head)
		if line := client.MergeLine(c, r); line != "" {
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
				who = ros.NameFor(a.Principal)
			}
			fmt.Printf("approved: %s (%s, head %s)\n", who, mark, format.ID(a.Head))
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
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		head := r.Head
		if v := f.one("head"); v != "" {
			head, err = client.ResolveHead(c, v)
			if err != nil {
				return err
			}
		}
		if head == r.Head {
			return usagef("nothing to update: pass --head <rev>")
		}
		var out *metadata.Request
		reapply := func() error {
			var uerr error
			out, uerr = metadata.SetRequestHead(c.Repo, r.ID, head, author)
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\t%s\n", out.ID, format.ID(out.Head), out.Title)
		fmt.Fprintf(os.Stderr, "note: existing approvals named the old head and no longer apply\n")
		return c.CommitAndPush(noPush, reapply)

	case "approve":
		if len(f.rest) != 1 {
			return usagef("usage: vole request approve <id> [--as <user>]")
		}
		principal := client.SanitizeAuthor(f.one("as"))
		if principal == "" {
			principal = author
		}
		if rosterErr != nil {
			return rosterErr
		}
		principalID, err := ros.IDFor(principal)
		if err != nil {
			return err
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		var out *metadata.Request
		reapply := func() error {
			var uerr error
			out, uerr = metadata.ApproveRequest(c.Repo, r.ID, principalID, time.Now(), principal)
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "approved %s at head %s as %s\n", out.ID, format.ID(out.Head), principal)
		return c.CommitAndPush(noPush, reapply)

	case "close", "reopen":
		if len(f.rest) != 1 {
			return usagef("usage: vole request %s <id>", sub)
		}
		state := "closed"
		if sub == "reopen" {
			state = "open"
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		var out *metadata.Request
		reapply := func() error {
			var uerr error
			out, uerr = metadata.SetRequestState(c.Repo, r.ID, state, author)
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\t%s\n", out.ID, out.State, out.Title)
		return c.CommitAndPush(noPush, reapply)
	}
	return usagef("unknown request subcommand %q", sub)
}

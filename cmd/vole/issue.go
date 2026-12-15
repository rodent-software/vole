package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/client"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

var issueGroup = &group{
	Name:    "issue",
	Summary: "file, comment on, edit, and close issues",
	Flags: []flagSpec{
		{long: "title", short: "t", arg: "<title>", desc: "the issue title"},
		{long: "message", short: "m", arg: "<text>", desc: "the body text; an alternative to -F"},
		{long: "file", short: "F", arg: "<file|->", desc: "read the body from a file; - reads standard input"},
		{long: "reply-to", arg: "<comment-id>", desc: "the comment this one replies to"},
		{long: "label", short: "l", arg: "<label>", desc: "a label to add; repeatable"},
		{long: "attach", arg: "<file>", desc: "a file to attach; repeatable"},
		{long: "assign", short: "a", arg: "<account>", desc: "an account to assign; repeatable"},
		{long: "unassign", arg: "<account>", desc: "an account to remove from the assignees; repeatable"},
		{long: "assignee", arg: "<account>", desc: "only issues assigned to this account; repeatable"},
		{long: "state", arg: "<state>", desc: "open, closed, or all (default open)"},
		{long: "remote", arg: "<name>", desc: "the remote naming the instance (default origin)"},
		{long: "format", arg: "<fmt>", desc: "a template such as '%(number) %(title)'"},
		{long: "no-push", boolean: true, desc: "commit locally without pushing"},
	},
	Subs: []subcommand{
		{Name: "new", Synopsis: "issue new --title <title> [-m <text> | -F <file>] [-l <label>]... [-a <account>]... [--attach <file>]...", Flags: []string{"title", "message", "file", "label", "assign", "attach", "remote", "no-push"}},
		{Name: "comment", Synopsis: "issue comment <id> [-m <text> | -F <file>] [--reply-to <comment-id>] [--attach <file>]...", Flags: []string{"message", "file", "reply-to", "attach", "remote", "no-push"}},
		{Name: "edit-comment", Synopsis: "issue edit-comment <id> <comment-id> [-m <text> | -F <file>] [--attach <file>]...", Flags: []string{"message", "file", "attach", "remote", "no-push"}},
		{Name: "rm-comment", Synopsis: "issue rm-comment <id> <comment-id>", Flags: []string{"remote", "no-push"}},
		{Name: "edit", Synopsis: "issue edit <id> [--title <title>] [-m <text> | -F <file>] [-l <label>]... [-a <account>]... [--unassign <account>]... [--attach <file>]...", Flags: []string{"title", "message", "file", "label", "assign", "unassign", "attach", "remote", "no-push"}},
		{Name: "attach", Synopsis: "issue attach <id> <file-or-directory>...", Flags: []string{"remote"}},
		{Name: "assign", Synopsis: "issue assign <id> <account>...", Flags: []string{"remote", "no-push"}},
		{Name: "unassign", Synopsis: "issue unassign <id> <account>...", Flags: []string{"remote", "no-push"}},
		{Name: "close", Synopsis: "issue close <id>", Flags: []string{"remote", "no-push"}},
		{Name: "reopen", Synopsis: "issue reopen <id>", Flags: []string{"remote", "no-push"}},
		{Name: "list", Synopsis: "issue list [--state <state>] [-l <label>]... [--assignee <account>]... [--format <fmt>]", Flags: []string{"state", "label", "assignee", "format", "remote"}, Notes: []string{"`--format` understands `%(number)`, `%(id)`, `%(shortid)`, `%(state)`, `%(author)`, `%(title)`, `%(labels)`, `%(assignees)` and `%(created)`."}},
		{Name: "show", Synopsis: "issue show <id>", Flags: []string{"remote"}},
	},
	Notes: []string{
		"Multiple `-l`, `-a` and `--assignee` options are allowed. A comment id takes a\n" +
			"prefix. An issue id takes a prefix or the #42 number: numbers are one sequence\n" +
			"shared with change requests, oldest first.",
		"Deleting a comment leaves the text in git; only its author (or an admin, audited)\n" +
			"can edit or delete it.",
	},
	See: []seeAlso{{"Issues", "issues.md"}},
}

func cmdIssue(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(issueGroup))
		return usageErr{msg: "no issue subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(os.Stdout, renderHelpText(issueGroup))
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], issueGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(issueGroup))
		return nil
	}
	if !hasSubcommand("issue", sub) {
		fmt.Fprint(os.Stderr, renderHelpText(issueGroup))
		return usagef("unknown issue subcommand %q", sub)
	}
	if err := f.checkAllowed("vole issue " + sub); err != nil {
		return err
	}
	c, err := client.NewBranch(f.one("remote"), metadata.Ref)
	if err != nil {
		return err
	}
	// Reading needs no identity: `issue list` and `issue show` work in a clone
	// with no network. Writing does, because the author is the account the key
	// resolves to — not a name guessed from git config.
	var who *client.Actor
	if sub != "list" && sub != "show" {
		who, _ = client.ResolveActor(c)
	}
	author := ""
	if who != nil {
		author = who.Name
	}
	noPush := f.has("no-push")

	switch sub {
	case "new":
		if len(f.rest) > 0 {
			return usagef("unexpected argument %q", f.rest[0])
		}
		title := strings.TrimSpace(f.one("title"))
		if title == "" {
			return usagef("--title is required")
		}
		body, err := readBody(f)
		if err != nil {
			return err
		}
		labels := metadata.NormalizeLabels(f.all("label"))
		if len(labels) == 0 {
			labels = nil
		}
		assignees := metadata.NormalizeAssignees(f.all("assign"))
		iss, err := metadata.NewIssue(title, body, author, labels, assignees, time.Now())
		if err != nil {
			return err
		}
		if f.given("attach") {
			arts, err := uploadAttachments(c, f.all("attach"))
			if err != nil {
				return err
			}
			iss.Attachments = arts
		}
		reapply := func() error { return metadata.CreateIssue(c.Repo, iss, author) }
		if err := reapply(); err != nil {
			return err
		}
		// The id and the link are printed once the write has landed: announcing a
		// page for a push that failed is worse than a slower confirmation.
		if err := c.CommitAndPush(noPush, reapply); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\n", iss.ID, iss.Title)
		label := ""
		if nums, nerr := c.Numbers(); nerr == nil {
			label = " as " + numberLabel(nums, iss.ID)
		}
		if u := who.Page("issues", iss.ID, ""); u != "" {
			fmt.Fprintf(os.Stderr, "filed%s at %s\n", label, u)
		} else {
			fmt.Fprintf(os.Stderr, "filed%s\n", label)
		}
		return nil

	case "comment":
		if len(f.rest) != 1 {
			return usagef("usage: vole issue comment <id> [-m <text> | -F <file>]")
		}
		id, err := c.ResolveIssueID(f.rest[0])
		if err != nil {
			return err
		}
		body, err := readBody(f)
		if err != nil {
			return err
		}
		if strings.TrimSpace(body) == "" {
			return usagef("a comment needs a body: use -m or -F")
		}
		replyTo := strings.TrimSpace(f.one("reply-to"))
		if replyTo != "" {
			if replyTo, err = c.ResolveCommentID(id, replyTo); err != nil {
				return err
			}
		}
		cm, err := metadata.NewIssueComment(body, author, time.Now())
		if err != nil {
			return err
		}
		if f.given("attach") {
			arts, err := uploadAttachments(c, f.all("attach"))
			if err != nil {
				return err
			}
			cm.Attachments = arts
		}
		cm.ReplyTo = replyTo
		reapply := func() error { return metadata.AddIssueComment(c.Repo, id, cm, author) }
		if err := reapply(); err != nil {
			return err
		}
		if err := c.CommitAndPush(noPush, reapply); err != nil {
			return err
		}
		note := "commented on " + id
		if u := who.Page("issues", id, "c-"+cm.ID); u != "" {
			note += " at " + u
		}
		fmt.Fprintln(os.Stderr, note)
		// The id goes to stdout because `edit-comment` and `rm-comment` take one,
		// and an id nobody can see is an id nobody can use.
		fmt.Println(cm.ID)
		return nil

	case "attach":
		if len(f.rest) < 2 {
			return usagef("usage: vole issue attach <id> <file-or-directory>...")
		}
		id, err := c.ResolveIssueID(f.rest[0])
		if err != nil {
			return err
		}
		arts, err := uploadAttachments(c, f.rest[1:])
		if err != nil {
			return err
		}
		reapply := func() error {
			return metadata.WriteIssueAttachments(c.Repo, id, "", arts,
				fmt.Sprintf("issue: attach %d file(s)", len(arts)), author)
		}
		if err := reapply(); err != nil {
			return err
		}
		if err := c.CommitAndPush(noPush, reapply); err != nil {
			return err
		}
		fmt.Printf("attached %d file(s) to %s\n", len(arts), id)
		return nil

	case "assign", "unassign":
		if len(f.rest) < 2 {
			return usagef("usage: vole issue %s <id> <account>...", sub)
		}
		id, err := c.ResolveIssueID(f.rest[0])
		if err != nil {
			return err
		}
		names := metadata.NormalizeAssignees(f.rest[1:])
		if len(names) == 0 {
			return usagef("usage: vole issue %s <id> <account>...", sub)
		}
		add := sub == "assign"
		updated, err := c.ApplyIssue(id, func(i *metadata.Issue) error {
			set := map[string]bool{}
			for _, n := range i.Assignees {
				set[n] = true
			}
			for _, n := range names {
				if add {
					set[n] = true
				} else {
					delete(set, n)
				}
			}
			if metadata.SameNames(i.Assignees, set) {
				return metadata.ErrNoChange
			}
			i.Assignees = metadata.SortedNames(set)
			return nil
		}, author, noPush)
		if err != nil {
			return err
		}
		if updated == nil {
			fmt.Fprintf(os.Stderr, "%s is already so\n", id)
			return nil
		}
		fmt.Printf("%s	%s	%s\n", updated.ID, strings.Join(updated.Assignees, ","), updated.Title)
		return nil

	case "edit":
		if len(f.rest) != 1 {
			return usagef("usage: vole issue edit <id> [--title <title>] [-m <text> | -F <file>] " +
				"[-l <label>]... [-a <account>]... [--unassign <account>]... [--attach <file>]...")
		}
		id, err := c.ResolveIssueID(f.rest[0])
		if err != nil {
			return err
		}
		// Only the fields that were given are touched: an edit that does not
		// mention the title leaves it alone rather than blanking it.
		var title, body string
		if f.given("title") {
			title = strings.TrimSpace(f.one("title"))
			if title == "" {
				return usagef("--title needs a value (a title cannot be emptied)")
			}
		}
		if f.given("message") || f.given("file") {
			if body, err = readBody(f); err != nil {
				return err
			}
		}
		var labels []string
		if f.given("label") {
			labels = metadata.NormalizeLabels(f.all("label"))
			if len(labels) == 0 {
				return usagef("-l needs at least one label")
			}
		}
		assign := metadata.NormalizeAssignees(f.all("assign"))
		unassign := metadata.NormalizeAssignees(f.all("unassign"))
		if title == "" && !f.given("message") && !f.given("file") && !f.given("label") &&
			len(assign) == 0 && len(unassign) == 0 && !f.given("attach") {
			return usagef("nothing to edit: give --title, -m/-F, -l, -a, --unassign or --attach")
		}
		var addArts []metadata.Attachment
		if f.given("attach") {
			var err error
			if addArts, err = uploadAttachments(c, f.all("attach")); err != nil {
				return err
			}
		}
		updated, err := c.ApplyIssue(id, func(i *metadata.Issue) error {
			next := *i
			if title != "" {
				next.Title = title
			}
			if f.given("message") || f.given("file") {
				next.Description = body
			}
			if f.given("label") {
				next.Labels = labels
			}
			if len(assign) > 0 || len(unassign) > 0 {
				set := map[string]bool{}
				for _, n := range i.Assignees {
					set[n] = true
				}
				for _, n := range assign {
					set[n] = true
				}
				for _, n := range unassign {
					delete(set, n)
				}
				next.Assignees = metadata.SortedNames(set)
			}
			if len(addArts) > 0 {
				next.Attachments = mergeAttachments(i.Attachments, addArts)
			}
			if metadata.Same(*i, next) {
				return metadata.ErrNoChange
			}
			*i = next
			return nil
		}, author, noPush)
		if err != nil {
			return err
		}
		if updated == nil {
			fmt.Fprintf(os.Stderr, "%s is already so\n", id)
			return nil
		}
		fmt.Printf("%s	%s	%s\n", updated.ID, updated.State, updated.Title)
		return nil

	case "edit-comment", "rm-comment":
		if len(f.rest) != 2 {
			return usagef("usage: vole issue %s <id> <comment-id> [-m <text> | -F <file>] [--attach <file>]...", sub)
		}
		id, err := c.ResolveIssueID(f.rest[0])
		if err != nil {
			return err
		}
		cid, err := c.ResolveCommentID(id, f.rest[1])
		if err != nil {
			return err
		}
		body := ""
		if sub == "edit-comment" {
			if body, err = readBody(f); err != nil {
				return err
			}
			if strings.TrimSpace(body) == "" {
				return usagef("a comment needs a body: use -m or -F")
			}
		}
		var addArts []metadata.Attachment
		if sub == "edit-comment" && f.given("attach") {
			if addArts, err = uploadAttachments(c, f.all("attach")); err != nil {
				return err
			}
		}
		reapply := func() error {
			if sub == "edit-comment" {
				if _, err := metadata.EditIssueComment(c.Repo, id, cid, body, author); err != nil {
					return err
				}
				if len(addArts) > 0 {
					return metadata.WriteIssueAttachments(c.Repo, id, cid, addArts,
						fmt.Sprintf("issue: attach %d file(s) to comment %s", len(addArts), cid), author)
				}
				return nil
			}
			_, err := metadata.DeleteIssueComment(c.Repo, id, cid, author)
			return err
		}
		if err := reapply(); err != nil {
			return err
		}
		if sub == "edit-comment" {
			fmt.Fprintf(os.Stderr, "edited comment %s on %s\n", format.ID(cid), id)
		} else {
			fmt.Fprintf(os.Stderr, "deleted comment %s on %s\n", format.ID(cid), id)
		}
		return c.CommitAndPush(noPush, reapply)

	case "close", "reopen":
		if len(f.rest) != 1 {
			return usagef("usage: vole issue %s <id>", sub)
		}
		id, err := c.ResolveIssueID(f.rest[0])
		if err != nil {
			return err
		}
		state := "closed"
		if sub == "reopen" {
			state = "open"
		}
		updated, err := c.SetIssueState(id, state, author, noPush)
		if err != nil {
			return err
		}
		if updated == nil {
			fmt.Fprintf(os.Stderr, "%s is already %s\n", id, state)
			return nil
		}
		fmt.Printf("%s	%s	%s\n", updated.ID, updated.State, updated.Title)
		return nil

	case "list":
		if len(f.rest) > 0 {
			return usagef("unexpected argument %q", f.rest[0])
		}
		list, err := c.Issues()
		if err != nil {
			return err
		}
		state := f.one("state")
		if state != "" && state != "open" && state != "closed" && state != "all" {
			return usagef("--state must be open, closed or all")
		}
		labels := metadata.NormalizeLabels(f.all("label"))
		assignees := metadata.NormalizeAssignees(f.all("assignee"))
		formatStr := f.one("format")
		nums, err := c.Numbers()
		if err != nil {
			return err
		}
		shown := 0
		for _, iss := range list {
			if state != "" && state != "all" && iss.State != state {
				continue
			}
			if !metadata.IncludesAll(iss.Labels, labels) {
				continue
			}
			if !metadata.IncludesAll(iss.Assignees, assignees) {
				continue
			}
			if formatStr != "" {
				fmt.Println(formatIssue(formatStr, iss, nums))
			} else {
				fmt.Printf("%-8s %-6s %-14s %s\n", numberLabel(nums, iss.ID), iss.State, iss.Author, iss.Title)
			}
			shown++
		}
		if shown == 0 && formatStr == "" {
			fmt.Fprintln(os.Stderr, "no matching issues")
		}
		return nil

	case "show":
		if len(f.rest) != 1 {
			return usagef("usage: vole issue show <id>")
		}
		id, err := c.ResolveIssueID(f.rest[0])
		if err != nil {
			return err
		}
		list, err := c.Issues()
		if err != nil {
			return err
		}
		nums, err := c.Numbers()
		if err != nil {
			return err
		}
		for _, iss := range list {
			if iss.ID != id {
				continue
			}
			fmt.Printf("%s  %s  %s\n", numberLabel(nums, iss.ID), iss.ID, iss.Title)
			fmt.Printf("state: %s   author: %s   created: %s\n",
				iss.State, iss.Author, iss.Created.Format(time.RFC3339))
			if len(iss.Labels) > 0 {
				fmt.Printf("labels: %s\n", strings.Join(iss.Labels, ", "))
			}
			if len(iss.Assignees) > 0 {
				fmt.Printf("assignees: %s\n", strings.Join(iss.Assignees, ", "))
			}
			fmt.Printf("\n%s\n", strings.TrimRight(iss.Description, "\n"))
			printAttachments(iss.Attachments)
			for _, cm := range iss.Comments {
				body := strings.TrimRight(cm.Body, "\n")
				if cm.Deleted {
					body = "(comment deleted)"
				}
				fmt.Printf("\n--- %s %s (%s) ---\n%s", cm.ID, cm.Author,
					cm.Created.Format(time.RFC3339), body+"\n")
				printAttachments(cm.Attachments)
			}
			return nil
		}
		return fmt.Errorf("no issue matching %q", id)
	}
	fmt.Fprint(os.Stderr, renderHelpText(issueGroup))
	return usagef("unknown issue subcommand %q", sub)
}

func formatIssue(layout string, iss *metadata.Issue, nums *metadata.Numbers) string {
	return strings.NewReplacer(
		"%(number)", numberLabel(nums, iss.ID),
		"%(id)", iss.ID,
		"%(shortid)", format.ID(iss.ID),
		"%(state)", iss.State,
		"%(author)", iss.Author,
		"%(title)", iss.Title,
		"%(labels)", strings.Join(iss.Labels, ","),
		"%(assignees)", strings.Join(iss.Assignees, ","),
		"%(created)", iss.Created.Format(time.RFC3339),
	).Replace(layout)
}

// numberLabel is the `#42` alias shown beside an id, or `#?` when the branch does
// not number the entity: a branch that has never been indexed and a run against a
// repo with no history both land here, and printing `#0` would be a lie.
func numberLabel(nums *metadata.Numbers, id string) string {
	if num, ok := nums.Of(id); ok {
		return "#" + strconv.Itoa(num)
	}
	return "#?"
}

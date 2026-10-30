package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/client"
	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
)

func changeUsage() string {
	return `usage: vole change <command> [options] [args]

  new          --title <text> --base <branch> [--head <rev>] [--closes <issue>]... [-m <text> | -F <file>]
  list         [--state open|closed|all] [--format <fmt>]
  show         <id>
  comment      <id> [-m <text> | -F <file>] [--path <file> --line <n> [--side new|old]] [--reply-to <comment-id>]
  edit-comment <id> <comment-id> [-m <text> | -F <file>]
  rm-comment   <id> <comment-id>
  update       <id> [--base <branch>] [--head <rev>] [--closes <issue>]... [--no-closes]
  approve      <id> [--as <account>]
  merge        <id>
  close|reopen <id>

--no-push commits locally without pushing; -- ends option parsing. An id takes a
prefix or the #42 number: numbers are one sequence shared with issues, oldest
first. --closes takes an issue id or its number. A comment is yours to edit or
delete; an admin may repair somebody else's, audited.`
}

// cmdChange implements the change-request commands. A request is a promise to
// land one specific commit; approving it approves that commit, not the branch. A
// request opened from a branch follows it, so a push moves the head and the
// approval has to name the tip it actually reviewed.
func cmdChange(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, changeUsage()+"\n")
		return usageErr{msg: "no change subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(os.Stdout, changeUsage())
		return nil
	}
	sub := args[0]
	specs := []flagSpec{
		{long: "title", short: "t"},
		{long: "base", short: "b"},
		{long: "head", short: "H"},
		{long: "closes"},
		{long: "message", short: "m"},
		{long: "file", short: "F"},
		{long: "as"},
		{long: "path"},
		{long: "line"},
		{long: "side"},
		{long: "reply-to"},
		{long: "state"},
		{long: "remote"},
		{long: "format"},
		{long: "no-push", boolean: true},
		{long: "no-closes", boolean: true},
	}
	f, err := parseFlags(args[1:], specs...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, changeUsage())
		return nil
	}
	changeFlags := map[string][]string{
		"new":          {"title", "base", "head", "closes", "message", "file", "remote", "no-push"},
		"comment":      {"message", "file", "path", "line", "side", "reply-to", "remote", "no-push"},
		"edit-comment": {"message", "file", "remote", "no-push"},
		"rm-comment":   {"remote", "no-push"},
		"list":         {"state", "format", "remote"},
		"show":         {"remote"},
		"update":       {"base", "head", "closes", "no-closes", "remote", "no-push"},
		"approve":      {"as", "remote", "no-push"},
		"merge":        {"remote"},
		"close":        {"remote", "no-push"},
		"reopen":       {"remote", "no-push"},
	}
	if names, ok := changeFlags[sub]; ok {
		if err := f.checkAllowed("vole change "+sub, names...); err != nil {
			return err
		}
	} else {
		fmt.Fprint(os.Stderr, changeUsage()+"\n")
		return usagef("unknown change subcommand %q", sub)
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
	// `approve --as` names another account, so it must be on the roster. The
	// roster is one SSH verb away, on the same key.
	ros, rosterErr := client.LoadRoster(c.Repo.Dir, c.Remote)

	switch sub {
	case "new":
		if len(f.rest) > 0 {
			return usagef("unexpected argument %q", f.rest[0])
		}
		title := strings.TrimSpace(f.one("title"))
		if title == "" {
			return usagef("--title is required")
		}
		base := strings.TrimSpace(f.one("base"))
		if base == "" {
			base = "main"
		}
		head, err := client.ResolveHead(c, f.one("head"), noPush)
		if err != nil {
			return err
		}
		noteHead(head, c.Remote)
		if client.NothingToReview(c, base, head.SHA) {
			return fmt.Errorf("nothing to review: %s is already in %s", format.ID(head.SHA), base)
		}
		body, err := readBody(f)
		if err != nil {
			return err
		}
		if whoErr != nil {
			return fmt.Errorf("cannot resolve your account for a change request: %w", whoErr)
		}
		r, err := metadata.NewRequest(title, body, author, base, head.SHA, time.Now())
		if err != nil {
			return err
		}
		r.HeadRef = head.Branch
		// A linked issue is a promise that landing this request closes it, so the ids
		// are checked when the request is written rather than at the merge: a typo
		// should fail while the author is still looking at the command.
		if r.Closes, err = resolveCloses(c, f.all("closes")); err != nil {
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
		for _, id := range r.Closes {
			fmt.Fprintf(os.Stderr, "closes %s when merged\n", id)
		}
		label := ""
		if nums, nerr := c.Numbers(); nerr == nil {
			label = " as " + numberLabel(nums, r.ID)
		}
		if u := who.Page("requests", r.ID, ""); u != "" {
			fmt.Fprintf(os.Stderr, "opened%s at %s\n", label, u)
		} else {
			fmt.Fprintf(os.Stderr, "opened%s\n", label)
		}
		return nil

	case "comment", "edit-comment", "rm-comment":
		if len(f.rest) == 0 {
			return usagef("usage: vole change %s <id> ...", sub)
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
				return usagef("usage: vole change %s <id> <comment-id> [-m <text> | -F <file>]", sub)
			}
			if commentID, err = client.ResolveRequestCommentID(c, r.ID, f.rest[1]); err != nil {
				return err
			}
		} else if len(f.rest) != 1 {
			return usagef("usage: vole change comment <id> [-m <text> | -F <file>]")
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
			replyTo := strings.TrimSpace(f.one("reply-to"))
			if replyTo != "" && path != "" {
				return usagef("--reply-to cannot be combined with --path: a reply belongs to its parent thread")
			}
			if replyTo != "" {
				if replyTo, err = client.ResolveRequestCommentID(c, r.ID, replyTo); err != nil {
					return err
				}
			}
			cm, err := metadata.NewRequestComment(body, author, time.Now())
			if err != nil {
				return err
			}
			cm.Anchor = anchor
			cm.ReplyTo = replyTo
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
		if len(f.rest) > 0 {
			return usagef("unexpected argument %q", f.rest[0])
		}
		list, err := metadata.LoadRequests(c.Repo, metadata.Ref)
		if err != nil {
			return err
		}
		want := f.one("state")
		if want != "" && want != "open" && want != "closed" && want != "all" {
			return usagef("--state must be open, closed or all")
		}
		format := f.one("format")
		nums, err := c.Numbers()
		if err != nil {
			return err
		}
		n := 0
		for _, r := range list {
			if want != "" && want != "all" && r.State != want {
				continue
			}
			n++
			switch format {
			case "json":
				fmt.Printf(`{"id":%q,"number":%d,"title":%q,"state":%q,"base":%q,"head":%q,"author":%q,"approvals":%d}`+"\n",
					r.ID, numberOf(nums, r.ID), r.Title, r.State, r.Base, r.Head, r.Author, len(r.Approvals))
			default:
				fmt.Printf("%s\t%s\t%s\t%s\t%d/%d\t%s\n", numberLabel(nums, r.ID), r.ID, r.State, r.Base, r.CurrentApprovals(), 1, r.Title)
			}
		}
		if n == 0 {
			fmt.Fprintln(os.Stderr, "no change requests")
		}
		return nil

	case "show":
		if len(f.rest) != 1 {
			return usagef("usage: vole change show <id>")
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		nums, err := c.Numbers()
		if err != nil {
			return err
		}
		fmt.Printf("number:  %s\n", numberLabel(nums, r.ID))
		fmt.Printf("id:      %s\n", r.ID)
		fmt.Printf("title:   %s\n", r.Title)
		fmt.Printf("state:   %s\n", r.State)
		fmt.Printf("author:  %s\n", r.Author)
		fmt.Printf("base:    %s\n", r.Base)
		fmt.Printf("head:    %s\n", r.Head)
		if r.HeadRef != "" {
			fmt.Printf("branch:  %s\n", r.HeadRef)
		}
		if line := client.MergeLine(c, r); line != "" {
			fmt.Printf("merge:   %s\n", line)
		}
		if status, err := client.ChangeStatus(c.Repo.Dir, c.Remote, r.ID); err == nil {
			for _, line := range strings.Split(status, "\n") {
				if line = strings.TrimSpace(line); line != "" {
					fmt.Println(line)
				}
			}
		}
		if len(r.Approvals) == 0 {
			fmt.Printf("approved: (none)\n")
		}
		for _, a := range r.Approvals {
			mark := "stale"
			if a.Head == r.Head && a.Base == r.Base {
				mark = "current"
			}
			fmt.Printf("approved: %s (%s, head %s)\n", a.Principal, mark, format.ID(a.Head))
		}
		if strings.TrimSpace(r.Description) != "" {
			fmt.Printf("\n%s\n", strings.TrimRight(r.Description, "\n"))
		}
		for _, cm := range r.Comments {
			body := strings.TrimRight(cm.Body, "\n")
			if cm.Deleted {
				body = "(comment deleted)"
			}
			fmt.Printf("\n--- %s %s (%s) ---\n%s", cm.ID, cm.Author,
				cm.Created.Format(time.RFC3339), body+"\n")
		}
		return nil

	case "update":
		if len(f.rest) != 1 {
			return usagef("usage: vole change update <id> [--base <branch>] [--head <rev>] [--closes <issue>]... [--no-closes]")
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		base, baseChanged := r.Base, false
		if f.given("base") {
			base = strings.TrimPrefix(strings.TrimSpace(f.one("base")), "refs/heads/")
			if base == "" {
				return usagef("--base needs a branch name")
			}
			baseChanged = base != r.Base
		}
		head, headRef := r.Head, r.HeadRef
		headMoved := false
		if v := f.one("head"); v != "" {
			h, err := client.ResolveHead(c, v, noPush)
			if err != nil {
				return err
			}
			noteHead(h, c.Remote)
			if client.NothingToReview(c, base, h.SHA) {
				return fmt.Errorf("nothing to review: %s is already in %s", format.ID(h.SHA), base)
			}
			// A branch makes the request follow it; a bare commit pins it.
			head, headRef = h.SHA, h.Branch
			headMoved = head != r.Head || headRef != r.HeadRef
		}
		// A link can be added or corrected long after a request was opened, which is
		// the case that made prose references useless: the issue is discovered later.
		linksChanged := false
		closes := r.Closes
		switch {
		case f.has("no-closes") && f.given("closes"):
			return usagef("--closes and --no-closes say different things")
		case f.has("no-closes"):
			closes, linksChanged = nil, len(r.Closes) > 0
		case f.given("closes"):
			if closes, err = resolveCloses(c, f.all("closes")); err != nil {
				return err
			}
			linksChanged = !equalIDs(closes, r.Closes)
		}
		if !baseChanged && !headMoved && !linksChanged {
			return usagef("nothing to update: pass --base <branch>, --head <rev> or --closes <issue>")
		}
		var out *metadata.Request
		reapply := func() error {
			var uerr error
			out = r
			if baseChanged {
				if out, uerr = metadata.SetRequestBase(c.Repo, r.ID, base, author); uerr != nil {
					return uerr
				}
			}
			if linksChanged {
				if out, uerr = metadata.SetRequestCloses(c.Repo, r.ID, closes, author); uerr != nil {
					return uerr
				}
			}
			if headMoved {
				out, uerr = metadata.SetRequestHead(c.Repo, r.ID, head, headRef, author)
			}
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\t%s\n", out.ID, format.ID(out.Head), out.Title)
		for _, id := range out.Closes {
			fmt.Fprintf(os.Stderr, "closes %s when merged\n", id)
		}
		if baseChanged {
			fmt.Fprintf(os.Stderr, "note: existing approvals named the old base and no longer apply\n")
		}
		if headMoved && out.Head != r.Head {
			fmt.Fprintf(os.Stderr, "note: existing approvals named the old head and no longer apply\n")
		}
		return c.CommitAndPush(noPush, reapply)

	case "merge":
		if len(f.rest) != 1 {
			return usagef("usage: vole change merge <id>")
		}
		// The landing happens on the server: the ACL, the approvals and the run
		// results are all there, and none of them are in this clone. The answer is
		// printed as the server wrote it, because it names the commit that landed.
		out, err := client.MergeChange(c.Repo.Dir, c.Remote, f.rest[0])
		if err != nil {
			return err
		}
		fmt.Println(out)
		return nil

	case "approve":
		if len(f.rest) != 1 {
			return usagef("usage: vole change approve <id> [--as <account>]")
		}
		principal := client.SanitizeAuthor(f.one("as"))
		if principal == "" {
			principal = author
		}
		if rosterErr != nil {
			return rosterErr
		}
		if !ros.Has(principal) {
			return fmt.Errorf("no active account %q in the instance roster (see `vole admin account list` on the server)", principal)
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		var out *metadata.Request
		reapply := func() error {
			var uerr error
			// r.Base and r.Head are the target this command read and displayed.
			// If a push moved the followed branch or the request was retargeted,
			// the writer refuses instead of approving a target nobody looked at.
			out, uerr = metadata.ApproveRequest(c.Repo, r.ID, principal, r.Base, r.Head, time.Now(), principal)
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "approved %s at head %s as %s\n", out.ID, format.ID(out.Head), principal)
		return c.CommitAndPush(noPush, reapply)

	case "close", "reopen":
		if len(f.rest) != 1 {
			return usagef("usage: vole change %s <id>", sub)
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
	fmt.Fprintln(os.Stderr, changeUsage())
	return usagef("unknown change subcommand %q", sub)
}

// noteHead explains a resolved head that is not what the local clone holds, so
// the commit a request records is not a surprise.
func noteHead(h client.Head, remote string) {
	if h.Stale {
		fmt.Fprintf(os.Stderr, "note: the local %s differs from %s; using the remote tip %s\n",
			h.Branch, remote, format.ID(h.SHA))
	}
	if h.LocalOnly {
		fmt.Fprintf(os.Stderr, "note: %s is not on %s; the request points at its local commit %s\n",
			h.Branch, remote, format.ID(h.SHA))
	}
}

// closesFlag normalises --closes, which is repeatable and may also carry a
// comma-separated list: both habits are common and neither is worth a second flag.
func closesFlag(values []string) []string {
	var out []string
	for _, v := range values {
		for _, id := range strings.Split(v, ",") {
			if id = strings.TrimSpace(id); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

// resolveCloses turns `#42` and `42` into the issue's ULID before the link is
// written. A number that names a change request is refused here rather than at the
// merge: a request cannot close a request, and the author is still looking.
func resolveCloses(c *client.Branch, values []string) ([]string, error) {
	ids := closesFlag(values)
	var nums *metadata.Numbers
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		num, ok := metadata.ParseNumber(id)
		if !ok {
			out = append(out, metadata.TrimReference(id))
			continue
		}
		if nums == nil {
			var err error
			if nums, err = c.Numbers(); err != nil {
				return nil, err
			}
		}
		found, kind, ok := nums.At(num)
		if !ok {
			return nil, fmt.Errorf("no issue or change request is #%d", num)
		}
		if kind != metadata.KindIssue {
			return nil, fmt.Errorf("#%d is a change request, not an issue: %s", num, found)
		}
		out = append(out, found)
	}
	return out, nil
}

// numberOf is the alias as a number, for the JSON form: 0 says the branch has not
// numbered this entity, which is what a consumer can test without parsing `#?`.
func numberOf(nums *metadata.Numbers, id string) int {
	num, _ := nums.Of(id)
	return num
}

// equalIDs compares two id lists as sets after normalisation, which is what deciding
// "did the links change" needs: order and duplicates are not edits.
func equalIDs(a, b []string) bool {
	norm := func(in []string) string {
		seen := map[string]bool{}
		out := make([]string, 0, len(in))
		for _, v := range in {
			if v = strings.TrimSpace(v); v != "" && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	return norm(a) == norm(b)
}

package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"rodent.software/vole/client"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

var changeGroup = &group{
	Name:    "change",
	Summary: "open, review, approve, and land change requests",
	Flags: []flagSpec{
		{long: "title", short: "t", arg: "<title>", desc: "the request title"},
		{long: "base", short: "b", arg: "<branch>", desc: "the branch the change lands on"},
		{long: "head", short: "H", arg: "<rev>", desc: "the branch that follows the request, or a commit or tag to pin it to"},
		{long: "closes", arg: "<issue>", desc: "an issue the request closes; repeatable, and comma lists are accepted"},
		{long: "message", short: "m", arg: "<text>", desc: "the text; an alternative to -F"},
		{long: "file", short: "F", arg: "<file|->", desc: "read the text from a file; - reads standard input"},
		{long: "as", arg: "<account>", desc: "the account an approval is made for"},
		{long: "path", arg: "<file>", desc: "the file a review comment is on"},
		{long: "line", arg: "<n>", desc: "the line the comment is on; needs --path"},
		{long: "side", arg: "<side>", desc: "new or old side of the diff (default new)"},
		{long: "reply-to", arg: "<comment-id>", desc: "the comment this one replies to"},
		{long: "kind", arg: "<kind>", desc: "comment or finding (request changes; default comment)"},
		{long: "state", arg: "<state>", desc: "open, closed, or all (default open)"},
		{long: "remote", arg: "<name>", desc: "the remote naming the instance (default origin)"},
		{long: "format", arg: "<fmt>", desc: "a template, or json"},
		{long: "no-push", boolean: true, desc: "commit locally without pushing"},
		{long: "batch", boolean: true, desc: "treat the body as a JSON/YAML review batch"},
		{long: "no-closes", boolean: true, desc: "clear the issues the request closes"},
		{long: "attach", arg: "<file>", desc: "a file to attach; repeatable"},
	},
	Subs: []subcommand{
		{Name: "new", Synopsis: "change new --title <title> --base <branch> [--head <rev>] [--closes <issue>]... [-m <text> | -F <file>] [--attach <file>]...", Flags: []string{"title", "base", "head", "closes", "message", "file", "attach", "remote", "no-push"}},
		{Name: "list", Synopsis: "change list [--state <state>] [--format <fmt>]", Flags: []string{"state", "format", "remote"}, Notes: []string{"`--format json` prints one JSON object per request; any other value is used as a template."}},
		{Name: "show", Synopsis: "change show <id>", Flags: []string{"remote"}, Notes: []string{"Prints the combined result and whether the landing is ready."}},
		{Name: "comment", Synopsis: "change comment <id> [-m <text> | -F <file>] [--kind comment|finding] [--path <file> --line <n> [--side new|old]] [--reply-to <comment-id>] [--attach <file>]... [--batch] [--format json|text]", Flags: []string{"message", "file", "path", "line", "side", "reply-to", "kind", "attach", "batch", "format", "remote", "no-push"}, Notes: []string{"With `--batch`, the body is a JSON or YAML review payload applied in one metadata commit: `summary`, `comments` (with `body`, `kind`, `path`, `line`, `side`), `replies` (with `reply_to`, optional `resolve`), and `resolves`. See `change review`."}},
		{Name: "review", Synopsis: "change review <id> (-m <json> | -F <file|->) [--format json|text]", Flags: []string{"message", "file", "format", "remote", "no-push"}, Notes: []string{"Writes a whole review in one metadata commit and one push: an optional `summary` comment, top-level `comments`/`findings` with `body`, `kind`, `path`, `line` and `side`, `replies` with `reply_to` and an optional `resolve` flag, and top-level `resolves` thread ids. The input is JSON (YAML is accepted too); `-F -` reads standard input. `--format json` (the default) reports every created comment id and the resolved threads; `--format text` prints one created id per line. A rejected item rejects the whole batch before anything is pushed."}},
		{Name: "resolve", Synopsis: "change resolve <id> <comment-id>", Flags: []string{"remote", "no-push"}, Notes: []string{"Resolves a requested change at the current head; comments have no resolution state."}},
		{Name: "unresolve", Synopsis: "change unresolve <id> <comment-id>", Flags: []string{"remote", "no-push"}, Notes: []string{"Reopens a resolved request for changes."}},
		{Name: "threads", Synopsis: "change threads <id> [--format <fmt>]", Flags: []string{"format", "remote"}, Notes: []string{"`--format json` prints the review threads with anchors, heads, replies, and resolution state; comments are listed alongside requests for changes."}},
		{Name: "edit-comment", Synopsis: "change edit-comment <id> <comment-id> [-m <text> | -F <file>] [--attach <file>]...", Flags: []string{"message", "file", "attach", "remote", "no-push"}},
		{Name: "rm-comment", Synopsis: "change rm-comment <id> <comment-id>", Flags: []string{"remote", "no-push"}},
		{Name: "update", Synopsis: "change update <id> [--title <title>] [-m <text> | -F <file>] [--base <branch>] [--head <rev>] [--closes <issue>]... [--no-closes] [--attach <file>]...", Flags: []string{"title", "message", "file", "base", "head", "closes", "no-closes", "attach", "remote", "no-push"}, Notes: []string{"`--base` retargets an open request, which is how a stacked request moves onto `main` after the branch below it lands; approvals named the old base and stop counting. `--closes` replaces the list, and `--no-closes` clears it. `--title` and `-m`/`-F` correct the prose: an approval names the base and head, so the edit leaves both and any approval alone, including on a closed or merged request."}},
		{Name: "approve", Synopsis: "change approve <id> [--as <account>]", Flags: []string{"as", "remote", "no-push"}, Notes: []string{"An approval is only accepted from the account it names, and never by the author's own account."}},
		{Name: "merge", Synopsis: "change merge <id>", Flags: []string{"remote"}, Notes: []string{"Lands the request. When the combined result is still building it says the request will merge when the result passes, which is the same merge-when-ready a click on the page arms."}},
		{Name: "close", Synopsis: "change close <id>", Flags: []string{"remote", "no-push"}},
		{Name: "reopen", Synopsis: "change reopen <id>", Flags: []string{"remote", "no-push"}},
		{Name: "attach", Synopsis: "change attach <id> <file-or-directory>...", Flags: []string{"remote"}},
	},
	Notes: []string{
		"`change` also accepts `request`, `requests` and `cr` as compatibility aliases.\n" +
			"An id takes a prefix or the #42 number: numbers are one sequence shared with\n" +
			"issues, oldest first.",
		"A request opened with `--head <branch>` follows that branch: a later push moves\n" +
			"its head and invalidates the old approvals and checks. `--head <commit>` (or a\n" +
			"tag) pins the request to that commit instead.",
		"`--no-push` commits locally without pushing. A comment is yours to edit or\n" +
			"delete; an admin may repair somebody else's, audited.",
	},
	See: []seeAlso{{"Change requests", "change-requests.md"}},
}

// cmdChange implements the change-request commands. A request is a promise to
// land one specific commit; approving it approves that commit, not the branch. A
// request opened from a branch follows it, so a push moves the head and the
// approval has to name the tip it actually reviewed.
func cmdChange(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(changeGroup))
		return usageErr{msg: "no change subcommand given"}
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(os.Stdout, renderHelpText(changeGroup))
		return nil
	}
	sub := args[0]
	f, err := parseFlags(args[1:], changeGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(changeGroup))
		return nil
	}
	if !hasSubcommand("change", sub) {
		fmt.Fprint(os.Stderr, renderHelpText(changeGroup))
		return usagef("unknown change subcommand %q", sub)
	}
	if err := f.checkAllowed("vole change " + sub); err != nil {
		return err
	}
	c, err := client.NewBranch(f.one("remote"), metadata.Ref)
	if err != nil {
		return err
	}
	// The author of a request is the account the key resolves to. Reading needs
	// no identity; writing does.
	var who *client.Actor
	var whoErr error
	if sub != "list" && sub != "show" && sub != "threads" {
		who, whoErr = client.ResolveActor(c)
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
		if f.given("attach") {
			arts, err := uploadAttachments(c, f.all("attach"))
			if err != nil {
				return err
			}
			r.Attachments = arts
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
		if u := who.Page("changes", r.ID, ""); u != "" {
			fmt.Fprintf(os.Stderr, "opened%s at %s\n", label, u)
		} else {
			fmt.Fprintf(os.Stderr, "opened%s\n", label)
		}
		return nil

	case "resolve", "unresolve":
		if len(f.rest) != 2 {
			return usagef("usage: vole change %s <id> <comment-id>", sub)
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		if whoErr != nil {
			return fmt.Errorf("cannot resolve your account: %w", whoErr)
		}
		commentID, err := client.ResolveRequestCommentID(c, r.ID, f.rest[1])
		if err != nil {
			return err
		}
		state := metadata.ThreadResolved
		if sub == "unresolve" {
			state = metadata.ThreadOpen
		}
		var changed bool
		reapply := func() error {
			updated, err := metadata.SetRequestThreadState(c.Repo, r.ID, commentID, state, author, time.Now())
			if err != nil {
				return err
			}
			changed = updated != nil
			return nil
		}
		if err := reapply(); err != nil {
			return err
		}
		if changed {
			if err := c.CommitAndPush(noPush, reapply); err != nil {
				return err
			}
		}
		verb := "resolved"
		if sub == "unresolve" {
			verb = "reopened"
		}
		fmt.Fprintf(os.Stderr, "%s review thread %s on %s\n", verb, format.ID(commentID), r.ID)
		return nil

	case "threads":
		if len(f.rest) != 1 {
			return usagef("usage: vole change threads <id> [--format <fmt>]")
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		return printRequestThreads(c, r, f.one("format"))

	case "review":
		if len(f.rest) != 1 {
			return usagef("usage: vole change review <id> (-m <json> | -F <file|->)")
		}
		data, err := readBody(f)
		if err != nil {
			return err
		}
		if strings.TrimSpace(data) == "" {
			return usagef("change review needs a payload: use -m or -F")
		}
		return runChangeReview(c, who, author, f.rest[0], []byte(data), noPush, f.one("format"))

	case "comment", "edit-comment", "rm-comment":
		if len(f.rest) == 0 {
			return usagef("usage: vole change %s <id> ...", sub)
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		if sub == "comment" && f.has("batch") {
			if len(f.rest) != 1 {
				return usagef("usage: vole change comment <id> --batch (-m <json> | -F <file|->)")
			}
			for _, name := range []string{"path", "line", "side", "reply-to", "kind", "attach"} {
				if f.given(name) {
					return usagef("--%s cannot be combined with --batch; put anchors, replies, kinds, and attachments in the payload", name)
				}
			}
			data, err := readBody(f)
			if err != nil {
				return err
			}
			if strings.TrimSpace(data) == "" {
				return usagef("change comment --batch needs a payload: use -m or -F")
			}
			return runChangeReview(c, who, author, r.ID, []byte(data), noPush, f.one("format"))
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
			kind := strings.TrimSpace(f.one("kind"))
			if kind == "" {
				kind = metadata.CommentKindComment
			}
			if kind != metadata.CommentKindComment && kind != metadata.CommentKindFinding {
				return usagef("--kind must be comment or finding")
			}
			if replyTo != "" {
				if replyTo, err = client.ResolveRequestCommentID(c, r.ID, replyTo); err != nil {
					return err
				}
				if f.given("kind") {
					return usagef("--kind only belongs on a new top-level comment; replies belong to their parent thread")
				}
				kind = metadata.CommentKindComment
			}
			cm, err := metadata.NewRequestComment(body, author, time.Now())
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
			cm.Anchor = anchor
			cm.ReplyTo = replyTo
			cm.Kind = kind
			cm.Head = r.Head
			reapply := func() error { return metadata.AddRequestComment(c.Repo, r.ID, cm, author) }
			if err := reapply(); err != nil {
				return err
			}
			if err := c.CommitAndPush(noPush, reapply); err != nil {
				return err
			}
			note := "commented on " + r.ID
			if u := who.Page("changes", r.ID, "c-"+cm.ID); u != "" {
				note += " at " + u
			}
			fmt.Fprintln(os.Stderr, note)
			fmt.Println(cm.ID)
			return nil
		}

		var commentArts []metadata.Attachment
		if sub == "edit-comment" && f.given("attach") {
			var err error
			if commentArts, err = uploadAttachments(c, f.all("attach")); err != nil {
				return err
			}
		}
		reapply := func() error {
			if sub == "edit-comment" {
				if _, err := metadata.EditRequestComment(c.Repo, r.ID, commentID, body, author); err != nil {
					return err
				}
				if len(commentArts) > 0 {
					return metadata.WriteRequestAttachments(c.Repo, r.ID, commentID, commentArts,
						fmt.Sprintf("request: attach %d file(s) to comment %s", len(commentArts), commentID), author)
				}
				return nil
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

	case "attach":
		if len(f.rest) < 2 {
			return usagef("usage: vole change attach <id> <file-or-directory>...")
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		arts, err := uploadAttachments(c, f.rest[1:])
		if err != nil {
			return err
		}
		reapply := func() error {
			return metadata.WriteRequestAttachments(c.Repo, r.ID, "", arts,
				fmt.Sprintf("request: attach %d file(s)", len(arts)), author)
		}
		if err := reapply(); err != nil {
			return err
		}
		if err := c.CommitAndPush(noPush, reapply); err != nil {
			return err
		}
		fmt.Printf("attached %d file(s) to %s\n", len(arts), r.ID)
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
		printAttachments(r.Attachments)
		for _, cm := range r.Comments {
			body := strings.TrimRight(cm.Body, "\n")
			if cm.Deleted {
				body = "(comment deleted)"
			}
			fmt.Printf("\n--- %s %s (%s) ---\n%s", cm.ID, cm.Author,
				cm.Created.Format(time.RFC3339), body+"\n")
			printAttachments(cm.Attachments)
		}
		return nil

	case "update":
		if len(f.rest) != 1 {
			return usagef("usage: vole change update <id> [--title <title>] [-m <text> | -F <file>] [--base <branch>] [--head <rev>] [--closes <issue>]... [--no-closes] [--attach <file>]...")
		}
		r, err := metadata.FindRequest(c.Repo, f.rest[0])
		if err != nil {
			return err
		}
		// The prose is an edit, not a new proposal: only the fields that were
		// given are touched, and an approval names the base and head, so
		// correcting a title or description leaves them and any approval alone.
		title, titleChanged := r.Title, false
		if f.given("title") {
			title = strings.TrimSpace(f.one("title"))
			if title == "" {
				return usagef("--title needs a value (a title cannot be emptied)")
			}
			titleChanged = title != r.Title
		}
		description, descriptionChanged := r.Description, false
		if f.given("message") || f.given("file") {
			if description, err = readBody(f); err != nil {
				return err
			}
			descriptionChanged = description != r.Description
		}
		proseChanged := titleChanged || descriptionChanged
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
		var updateArts []metadata.Attachment
		attachmentsChanged := f.given("attach")
		if attachmentsChanged {
			var err error
			if updateArts, err = uploadAttachments(c, f.all("attach")); err != nil {
				return err
			}
		}
		if !baseChanged && !headMoved && !linksChanged && !proseChanged && !attachmentsChanged {
			return usagef("nothing to update: pass --title <title>, -m/-F, --base <branch>, --head <rev>, --closes <issue> or --attach <file>")
		}
		var out *metadata.Request
		reapply := func() error {
			var uerr error
			out = r
			if proseChanged {
				if out, uerr = metadata.SetRequestDetails(c.Repo, r.ID, title, description, author); uerr != nil {
					return uerr
				}
			}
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
			if uerr != nil {
				return uerr
			}
			if len(updateArts) > 0 {
				return metadata.WriteRequestAttachments(c.Repo, r.ID, "", updateArts,
					fmt.Sprintf("request: attach %d file(s)", len(updateArts)), author)
			}
			return nil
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
		// `approve --as` names another account, so it must be on the roster. The
		// roster is one SSH verb away, on the same key; only approve pays for it.
		ros, rosterErr := client.LoadRoster(c.Repo.Dir, c.Remote)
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
	fmt.Fprint(os.Stderr, renderHelpText(changeGroup))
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

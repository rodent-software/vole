package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/issues"
)

// branchCLI operates on the clone in the current directory: one branch, one
// remote, one author. Issue commands use it for the metadata branch; pages
// commands use the same plumbing for the site branch, because a write over SSH is
// a write over SSH whichever ref it moves.
type branchCLI struct {
	git    *gitx.Repo
	remote string
	author string
	ref    string
}

func issueUsage() string {
	return `usage: vole issue new --title <title> [-m <text> | -F <file>] [-l <label>]... [-a <user>]...
   or: vole issue comment <id> [-m <text> | -F <file>]
   or: vole issue edit-comment <id> <comment-id> [-m <text> | -F <file>]
   or: vole issue rm-comment <id> <comment-id>
   or: vole issue edit <id> [--title <title>] [-m <text> | -F <file>] [-l <label>]...
                         [-a <user>]... [--unassign <user>]...
   or: vole issue assign <id> <user>...
   or: vole issue unassign <id> <user>...
   or: vole issue close <id>
   or: vole issue reopen <id>
   or: vole issue list [--state <state>] [-l <label>]... [--assignee <user>]... [--format <fmt>]
   or: vole issue show <id>

Multiple -l, -a and --assignee options are allowed. --format understands
%(id), %(shortid), %(state), %(author), %(title), %(labels), %(assignees)
and %(created). A comment id takes a prefix. Deleting a comment leaves the text
in git; only its author (or an admin, audited) can edit or delete it.`
}

func newBranchCLI(remote, ref string) (*branchCLI, error) {
	out, err := exec.Command("git", "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		return nil, fmt.Errorf("not inside a git repository")
	}
	dir := strings.TrimSpace(string(out))
	if remote == "" {
		remote = "origin"
	}
	c := &branchCLI{git: gitx.Open(dir), remote: remote, author: defaultAuthor(dir), ref: ref}
	branch := strings.TrimPrefix(ref, "refs/heads/")
	if cur, err := c.git.CurrentBranch(); err == nil && cur == branch {
		return nil, fmt.Errorf("the %s branch is checked out here; git will not fetch into it. "+
			"Switch to another branch (git switch main) and run the command again", branch)
	}
	_ = c.fetch() // may legitimately fail on the first run: no branch yet
	return c, nil
}

// fetch resets the local branch to the remote's. It is called before a write and
// again after a lost push race, where discarding our local commit and re-applying
// the change on the new tip is cheaper than merging: every entity is its own
// file, so re-applying cannot conflict.
//
// A URL is a remote in its own right. Skipping the fetch for one is what made
// `--remote ssh://…` write on a branch that had never been brought up to date:
// the push was then rejected as a lost race that had not happened, and the retry
// re-applied onto the same stale tip and failed saying "already exists".
func (c *branchCLI) fetch() error {
	target := c.remote
	if !isRemoteURL(target) && !hasRemote(c.git.Dir, target) {
		return nil // nothing named to fetch from; the commit stays local
	}
	cmd := exec.Command("git", "fetch", "--quiet", target,
		"+"+c.ref+":"+c.ref)
	cmd.Dir = c.git.Dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("fetch %s: %w: %s", c.remote, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// defaultAuthor prefers an explicit vole.author, then git's user.name, then $USER.
// Vole usernames are lowercase ASCII, so the result is normalised to that.
func defaultAuthor(gitDir string) string {
	for _, key := range []string{"vole.author", "user.name"} {
		cmd := exec.Command("git", "config", "--get", key)
		cmd.Dir = gitDir
		if out, err := cmd.Output(); err == nil {
			if s := sanitizeAuthor(string(out)); s != "" {
				return s
			}
		}
	}
	return sanitizeAuthor(os.Getenv("USER"))
}

func sanitizeAuthor(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

// isRemoteURL reports whether a remote argument is a location rather than a name.
func isRemoteURL(s string) bool {
	return strings.Contains(s, "://") || strings.HasPrefix(s, "git@")
}

func hasRemote(gitDir, name string) bool {
	cmd := exec.Command("git", "config", "--get", "remote."+name+".url")
	cmd.Dir = gitDir
	return cmd.Run() == nil
}

// commitAndPush pushes, and on a lost race re-applies the change on the new tip
// and tries again. Two authors editing different entities is normal and must not
// surface as an error the user has to resolve by hand; re-applying cannot
// conflict because every entity is its own file.
func (c *branchCLI) commitAndPush(noPush bool, reapply func() error) error {
	if noPush {
		fmt.Fprintf(os.Stderr, "committed locally; push with: git push %s %s\n", c.remote, c.ref)
		return nil
	}
	// A URL is a remote in its own right: a CI runner pushes to one without the clone
	// having configured it as a named remote.
	if !isRemoteURL(c.remote) && !hasRemote(c.git.Dir, c.remote) {
		fmt.Fprintf(os.Stderr, "no remote named %q; committed locally. Push with: git push <remote> %s\n",
			c.remote, c.ref)
		return nil
	}

	const attempts = 8
	announced := false
	for attempt := 1; ; attempt++ {
		err := c.pushOnce()
		if err == nil {
			return nil
		}
		if !isLostRace(err) {
			return err
		}
		if attempt == attempts {
			return fmt.Errorf("metadata kept moving; gave up after %d attempts: %w", attempts, err)
		}
		if !announced {
			fmt.Fprintln(os.Stderr, "metadata moved underneath us; re-applying on the new tip")
			announced = true
		}
		// Jitter matters: without it, concurrent writers back off in lockstep and
		// collide again on every round.
		time.Sleep(time.Duration(attempt*10+rand.IntN(30)) * time.Millisecond)
		if ferr := c.fetch(); ferr != nil {
			return ferr
		}
		if rerr := reapply(); rerr != nil {
			return fmt.Errorf("re-applying after a concurrent push failed: %w", rerr)
		}
	}
}

func (c *branchCLI) pushOnce() error {
	cmd := exec.Command("git", "push", "--quiet", c.remote, c.ref+":"+c.ref)
	cmd.Dir = c.git.Dir
	var stderr bytes.Buffer
	cmd.Stdout = os.Stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, &stderr)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// isLostRace distinguishes a lost race, which is retryable, from a policy
// rejection, which is not. A lost race has two shapes: our commit is no longer a
// fast-forward, or our push command arrives after someone else moved the ref and
// carries a stale old-oid ("incorrect old value provided"), or the branch is
// created by two writers at once ("reference already exists").
func isLostRace(err error) bool {
	msg := err.Error()
	for _, marker := range []string{
		"non-fast-forward",
		"fetch first",
		"incorrect old value provided",
		"reference already exists",
		"stale info",
		"Updates were rejected",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func (c *branchCLI) load() ([]*issues.Issue, error) {
	if sha, err := c.git.RevParse(issues.Ref); err == nil && sha == "" {
		return nil, nil
	}
	return issues.Load(c.git, issues.Ref)
}

// resolveID turns what a human typed into a full id. `list` prints short ids, so
// every id-taking command has to accept a prefix or the output is not usable.
func (c *branchCLI) resolveID(given string) (string, error) {
	given = strings.ToUpper(strings.TrimSpace(given))
	if given == "" {
		return "", usagef("an issue id is required")
	}
	list, err := c.load()
	if err != nil {
		return "", err
	}
	for _, iss := range list {
		if iss.ID == given {
			return iss.ID, nil
		}
	}
	var matches []string
	for _, iss := range list {
		if strings.HasPrefix(iss.ID, given) {
			matches = append(matches, iss.ID)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("no issue matching %q", given)
	default:
		return "", fmt.Errorf("%q matches %d issues: %s", given, len(matches), strings.Join(matches, ", "))
	}
}

// applyIssue runs mutate against one issue and pushes the result. "The branch
// already says this" is success, not an error: a rerun of a command must stay
// idempotent without growing a linear log, so Update reports ErrNoChange and the
// branch does not move. The returned issue is nil when nothing was committed.
func (c *branchCLI) applyIssue(id string, mutate func(*issues.Issue) error, actor string, noPush bool) (*issues.Issue, error) {
	var updated *issues.Issue
	reapply := func() error {
		var uerr error
		updated, uerr = issues.Update(c.git, id, mutate, actor)
		if errors.Is(uerr, issues.ErrNoChange) {
			// On a retry the change may already be on the branch, which is the
			// outcome the caller wanted rather than a failure.
			return nil
		}
		return uerr
	}
	if err := reapply(); err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, nil
	}
	if err := c.commitAndPush(noPush, reapply); err != nil {
		return nil, err
	}
	return updated, nil
}

// resolveCommentID turns a typed comment id into a full one, the way resolveID
// does for issues: `issue comment` prints nothing, but the web and `issue show`
// do, and a prefix has to work or those ids are unusable.
func (c *branchCLI) resolveCommentID(issueID, given string) (string, error) {
	given = strings.ToUpper(strings.TrimSpace(given))
	if given == "" {
		return "", usagef("a comment id is required")
	}
	list, err := c.load()
	if err != nil {
		return "", err
	}
	for _, iss := range list {
		if iss.ID != issueID {
			continue
		}
		var matches []string
		for _, cm := range iss.Comments {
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
			return "", fmt.Errorf("no comment matching %q on %s", given, issueID)
		default:
			return "", fmt.Errorf("%q matches %d comments: %s", given, len(matches), strings.Join(matches, ", "))
		}
	}
	return "", fmt.Errorf("no issue matching %q", issueID)
}

func cmdIssue(args []string) error {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, issueUsage()+"\n")
		return usageErr{msg: "no issue subcommand given"}
	}
	sub := args[0]
	specs := []flagSpec{
		{long: "title", short: "t"},
		{long: "message", short: "m"},
		{long: "file", short: "F"},
		{long: "label", short: "l"},
		{long: "assign", short: "a"},
		{long: "unassign"},
		{long: "assignee"},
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
		fmt.Fprintln(os.Stderr, issueUsage())
		return nil
	}

	c, err := newBranchCLI(f.one("remote"), issues.Ref)
	if err != nil {
		return err
	}
	// Reading needs no identity: `issue list` and `issue show` work in a clone
	// with no network. Writing does, because the author is the account the key
	// resolves to — not a name guessed from git config.
	var who *actor
	if sub != "list" && sub != "show" {
		who, _ = resolveActor(c)
	}
	author := ""
	if who != nil {
		author = who.Name
	}
	noPush := f.has("no-push")

	switch sub {
	case "new":
		title := strings.TrimSpace(f.one("title"))
		if title == "" {
			return usagef("--title is required")
		}
		body, err := readBody(f)
		if err != nil {
			return err
		}
		labels := normalizeLabels(f.all("label"))
		if len(labels) == 0 {
			labels = nil
		}
		assignees := normalizeAssignees(f.all("assign"))
		iss, err := issues.New(title, body, author, labels, assignees, time.Now())
		if err != nil {
			return err
		}
		reapply := func() error { return issues.Create(c.git, iss, author) }
		if err := reapply(); err != nil {
			return err
		}
		// The id and the link are printed once the write has landed: announcing a
		// page for a push that failed is worse than a slower confirmation.
		if err := c.commitAndPush(noPush, reapply); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\n", iss.ID, iss.Title)
		if u := who.page("issues", iss.ID, ""); u != "" {
			fmt.Fprintf(os.Stderr, "filed at %s\n", u)
		}
		return nil

	case "comment":
		if len(f.rest) != 1 {
			return usagef("usage: vole issue comment <id> [-m <text> | -F <file>]")
		}
		id, err := c.resolveID(f.rest[0])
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
		cm, err := issues.NewComment(body, author, time.Now())
		if err != nil {
			return err
		}
		reapply := func() error { return issues.AddComment(c.git, id, cm, author) }
		if err := reapply(); err != nil {
			return err
		}
		if err := c.commitAndPush(noPush, reapply); err != nil {
			return err
		}
		note := "commented on " + id
		if u := who.page("issues", id, "c-"+cm.ID); u != "" {
			note += " at " + u
		}
		fmt.Fprintln(os.Stderr, note)
		// The id goes to stdout because `edit-comment` and `rm-comment` take one,
		// and an id nobody can see is an id nobody can use.
		fmt.Println(cm.ID)
		return nil

	case "assign", "unassign":
		if len(f.rest) < 2 {
			return usagef("usage: vole issue %s <id> <user>...", sub)
		}
		id, err := c.resolveID(f.rest[0])
		if err != nil {
			return err
		}
		names := normalizeAssignees(f.rest[1:])
		if len(names) == 0 {
			return usagef("usage: vole issue %s <id> <user>...", sub)
		}
		add := sub == "assign"
		updated, err := c.applyIssue(id, func(i *issues.Issue) error {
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
			if sameNames(i.Assignees, set) {
				return issues.ErrNoChange
			}
			i.Assignees = sortedNames(set)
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
				"[-l <label>]... [-a <user>]... [--unassign <user>]...")
		}
		id, err := c.resolveID(f.rest[0])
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
			labels = normalizeLabels(f.all("label"))
			if len(labels) == 0 {
				return usagef("-l needs at least one label")
			}
		}
		assign := normalizeAssignees(f.all("assign"))
		unassign := normalizeAssignees(f.all("unassign"))
		if title == "" && !f.given("message") && !f.given("file") && !f.given("label") &&
			len(assign) == 0 && len(unassign) == 0 {
			return usagef("nothing to edit: give --title, -m/-F, -l, -a or --unassign")
		}
		updated, err := c.applyIssue(id, func(i *issues.Issue) error {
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
				next.Assignees = sortedNames(set)
			}
			if sameIssue(*i, next) {
				return issues.ErrNoChange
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
			return usagef("usage: vole issue %s <id> <comment-id> [-m <text> | -F <file>]", sub)
		}
		id, err := c.resolveID(f.rest[0])
		if err != nil {
			return err
		}
		cid, err := c.resolveCommentID(id, f.rest[1])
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
		reapply := func() error {
			if sub == "edit-comment" {
				_, err := issues.EditComment(c.git, id, cid, body, author)
				return err
			}
			_, err := issues.DeleteComment(c.git, id, cid, author)
			return err
		}
		if err := reapply(); err != nil {
			return err
		}
		if sub == "edit-comment" {
			fmt.Fprintf(os.Stderr, "edited comment %s on %s\n", shortID(cid), id)
		} else {
			fmt.Fprintf(os.Stderr, "deleted comment %s on %s\n", shortID(cid), id)
		}
		return c.commitAndPush(noPush, reapply)

	case "close", "reopen":
		if len(f.rest) != 1 {
			return usagef("usage: vole issue %s <id>", sub)
		}
		id, err := c.resolveID(f.rest[0])
		if err != nil {
			return err
		}
		state := "closed"
		if sub == "reopen" {
			state = "open"
		}
		updated, err := c.applyIssue(id, func(i *issues.Issue) error {
			if i.State == state {
				return issues.ErrNoChange
			}
			i.State = state
			return nil
		}, author, noPush)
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
		list, err := c.load()
		if err != nil {
			return err
		}
		state := f.one("state")
		if state != "" && state != "open" && state != "closed" && state != "all" {
			return usagef("--state must be open, closed or all")
		}
		labels := normalizeLabels(f.all("label"))
		assignees := normalizeAssignees(f.all("assignee"))
		format := f.one("format")
		shown := 0
		for _, iss := range list {
			if state != "" && state != "all" && iss.State != state {
				continue
			}
			if !hasAllLabels(iss, labels) {
				continue
			}
			if !hasAllAssignees(iss, assignees) {
				continue
			}
			if format != "" {
				fmt.Println(formatIssue(format, iss))
			} else {
				fmt.Printf("%-8s %-6s %-14s %s\n", shortID(iss.ID), iss.State, iss.Author, iss.Title)
			}
			shown++
		}
		if shown == 0 && format == "" {
			fmt.Fprintln(os.Stderr, "no matching issues")
		}
		return nil

	case "show":
		if len(f.rest) != 1 {
			return usagef("usage: vole issue show <id>")
		}
		id, err := c.resolveID(f.rest[0])
		if err != nil {
			return err
		}
		list, err := c.load()
		if err != nil {
			return err
		}
		for _, iss := range list {
			if iss.ID != id {
				continue
			}
			fmt.Printf("%s  %s\n", iss.ID, iss.Title)
			fmt.Printf("state: %s   author: %s   created: %s\n",
				iss.State, iss.Author, iss.Created.Format(time.RFC3339))
			if len(iss.Labels) > 0 {
				fmt.Printf("labels: %s\n", strings.Join(iss.Labels, ", "))
			}
			if len(iss.Assignees) > 0 {
				fmt.Printf("assignees: %s\n", strings.Join(iss.Assignees, ", "))
			}
			fmt.Printf("\n%s\n", strings.TrimRight(iss.Description, "\n"))
			for _, cm := range iss.Comments {
				fmt.Printf("\n--- %s %s (%s) ---\n%s", cm.ID, cm.Author,
					cm.Created.Format(time.RFC3339), strings.TrimRight(cm.Body, "\n")+"\n")
			}
			return nil
		}
		return fmt.Errorf("no issue matching %q", id)
	}
	fmt.Fprint(os.Stderr, issueUsage()+"\n")
	return usagef("unknown issue subcommand %q", sub)
}

// readBody implements git's -m / -F pair: mutually exclusive, and -F - reads
// standard input.
func readBody(f *flags) (string, error) {
	msg, file := f.one("message"), f.one("file")
	if msg != "" && file != "" {
		return "", usagef("options '-m' and '-F' cannot be used together")
	}
	switch {
	case file == "-":
		b, err := io.ReadAll(os.Stdin)
		return string(b), err
	case file != "":
		b, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("cannot read %s: %w", file, err)
		}
		return string(b), nil
	case msg != "":
		if !strings.HasSuffix(msg, "\n") {
			msg += "\n"
		}
		return msg, nil
	}
	return "", nil
}

func normalizeLabels(in []string) []string {
	var out []string
	for _, v := range in {
		for _, part := range strings.Split(v, ",") {
			if l := strings.TrimSpace(part); l != "" {
				out = append(out, l)
			}
		}
	}
	sort.Strings(out)
	return out
}

func hasAllLabels(iss *issues.Issue, want []string) bool { return includesAll(iss.Labels, want) }

func hasAllAssignees(iss *issues.Issue, want []string) bool { return includesAll(iss.Assignees, want) }

func includesAll(have, want []string) bool {
	if len(want) == 0 {
		return true
	}
	present := map[string]bool{}
	for _, v := range have {
		present[v] = true
	}
	for _, v := range want {
		if !present[v] {
			return false
		}
	}
	return true
}

// normalizeAssignees accepts what people type: an optional leading @, a comma
// separated list, or the option repeated. Names are returned sorted and unique so
// the written file is the same regardless of argument order.
func normalizeAssignees(in []string) []string {
	seen := map[string]bool{}
	for _, v := range in {
		for _, part := range strings.Split(v, ",") {
			n := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(part), "@"))
			if n != "" {
				seen[n] = true
			}
		}
	}
	return sortedNames(seen)
}

func sortedNames(set map[string]bool) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// sameNames reports whether the issue's assignees are already exactly set, so a
// command that changes nothing commits nothing.
func sameNames(have []string, set map[string]bool) bool {
	if len(have) != len(set) {
		return false
	}
	for _, n := range have {
		if !set[n] {
			return false
		}
	}
	return true
}

// sameIssue reports whether two issues would render to the same file. Slices are
// compared position by position because the writer sorts them: a different order
// is not a different file.
func sameIssue(a, b issues.Issue) bool {
	if a.Title != b.Title || a.State != b.State || a.Description != b.Description {
		return false
	}
	return sameList(a.Labels, b.Labels) && sameList(a.Assignees, b.Assignees)
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// formatIssue expands the placeholders documented in the usage text.
func formatIssue(format string, iss *issues.Issue) string {
	return strings.NewReplacer(
		"%(id)", iss.ID,
		"%(shortid)", shortID(iss.ID),
		"%(state)", iss.State,
		"%(author)", iss.Author,
		"%(title)", iss.Title,
		"%(labels)", strings.Join(iss.Labels, ","),
		"%(assignees)", strings.Join(iss.Assignees, ","),
		"%(created)", iss.Created.Format(time.RFC3339),
	).Replace(format)
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

var _ = errors.Is

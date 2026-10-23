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
   or: vole issue assign <id> <user>...
   or: vole issue unassign <id> <user>...
   or: vole issue close <id>
   or: vole issue reopen <id>
   or: vole issue list [--state <state>] [-l <label>]... [--assignee <user>]... [--format <fmt>]
   or: vole issue show <id>

Multiple -l, -a and --assignee options are allowed. --format understands
%(id), %(shortid), %(state), %(author), %(title), %(labels), %(assignees)
and %(created).`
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

// fetch resets the local branch to the remote's. It is called before a
// write and again after a lost push race, where discarding our local commit and
// re-applying the change on the new tip is cheaper than merging: every entity is
// its own file, so re-applying cannot conflict.
func (c *branchCLI) fetch() error {
	if !hasRemote(c.git.Dir, c.remote) {
		return nil
	}
	cmd := exec.Command("git", "fetch", "--quiet", c.remote,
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
		fmt.Fprintf(os.Stderr, "no remote named %q; committed locally\n", c.remote)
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
		{long: "assignee"},
		{long: "author"},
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
	author := sanitizeAuthor(f.one("author"))
	if author == "" {
		author = c.author
		// An explicit --author may legitimately be an unnormalisable string.
		if f.one("author") != "" {
			author = strings.TrimSpace(f.one("author"))
		}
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
		fmt.Printf("%s\t%s\n", iss.ID, iss.Title)
		return c.commitAndPush(noPush, reapply)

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
		fmt.Fprintf(os.Stderr, "commented on %s\n", id)
		return c.commitAndPush(noPush, reapply)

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
		var updated *issues.Issue
		reapply := func() error {
			var uerr error
			updated, uerr = issues.Update(c.git, id, func(i *issues.Issue) error {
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
					// An assignment that changes nothing is not a commit: the
					// branch stays where it is rather than gaining an empty entry.
					return issues.ErrNoChange
				}
				i.Assignees = sortedNames(set)
				return nil
			}, author)
			// On a retry the change may already be on the branch; that is the
			// outcome the caller wanted, not a failure.
			if errors.Is(uerr, issues.ErrNoChange) {
				return nil
			}
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		if updated == nil {
			fmt.Fprintf(os.Stderr, "%s is already so\n", id)
			return nil
		}
		fmt.Printf("%s	%s	%s\n", updated.ID, strings.Join(updated.Assignees, ","), updated.Title)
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
		mutate := func(i *issues.Issue) error {
			i.State = state
			return nil
		}
		var updated *issues.Issue
		reapply := func() error {
			var uerr error
			updated, uerr = issues.Update(c.git, id, mutate, author)
			return uerr
		}
		if err := reapply(); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\t%s\n", updated.ID, updated.State, updated.Title)
		return c.commitAndPush(noPush, reapply)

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
				fmt.Printf("\n--- %s (%s) ---\n%s", cm.Author,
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

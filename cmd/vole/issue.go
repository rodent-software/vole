package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/issues"
)

// issueCLI operates on the clone in the current directory. It is sugar over the
// same format anyone can produce with an editor: allocate a ULID, write the
// files, commit, push. Nothing here is required to file an issue.
type issueCLI struct {
	git    *gitx.Repo
	remote string
	author string
}

func newIssueCLI(remote string) (*issueCLI, error) {
	out, err := exec.Command("git", "rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		return nil, fmt.Errorf("not inside a git repository")
	}
	dir := strings.TrimSpace(string(out))
	if remote == "" {
		remote = "origin"
	}
	c := &issueCLI{git: gitx.Open(dir), remote: remote, author: defaultAuthor(dir)}
	// The local branch may not exist yet, or may be behind. Fetching first keeps
	// our commit a fast-forward, which is what the server will accept.
	if hasRemote(dir, remote) {
		cmd := exec.Command("git", "fetch", "--quiet", remote,
			"+refs/heads/issues:refs/heads/issues")
		if err := cmd.Run(); err != nil {
			// No issues branch on the server yet is the normal first-run case.
			_ = err
		}
	}
	return c, nil
}

func defaultAuthor(gitDir string) string {
	if out, err := exec.Command("git", "config", "user.name").Output(); err == nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return sanitizeAuthor(s)
		}
	}
	return sanitizeAuthor(os.Getenv("USER"))
}

func sanitizeAuthor(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' || r == '.' {
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func hasRemote(gitDir, name string) bool {
	cmd := exec.Command("git", "config", "--get", "remote."+name+".url")
	cmd.Dir = gitDir
	return cmd.Run() == nil
}

func (c *issueCLI) push(noPush bool) error {
	if noPush {
		fmt.Println("committed locally; push with: git push " + c.remote + " issues:refs/heads/issues")
		return nil
	}
	if !hasRemote(c.git.Dir, c.remote) {
		fmt.Println("no remote named " + c.remote + "; committed locally")
		return nil
	}
	cmd := exec.Command("git", "push", "--quiet", c.remote, "refs/heads/issues:refs/heads/issues")
	cmd.Dir = c.git.Dir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("push rejected: %w", err)
	}
	return nil
}

func (c *issueCLI) load() ([]*issues.Issue, error) {
	if sha, err := c.git.RevParse(issues.Ref); err == nil && sha == "" {
		return nil, nil
	}
	return issues.Load(c.git, issues.Ref)
}

// resolveID turns what a human typed into a full id. `list` prints short ids, so
// every id-taking command has to accept a prefix or the output is not usable.
func (c *issueCLI) resolveID(given string) (string, error) {
	given = strings.ToUpper(strings.TrimSpace(given))
	if given == "" {
		return "", errors.New("an issue id is required")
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
		return errors.New("usage: vole issue new|comment|close|reopen|list|show")
	}
	sub := args[0]
	f, err := parseFlags(args[1:], "title", "body", "body-file", "label", "author", "state", "remote", "no-push")
	if err != nil {
		return err
	}
	c, err := newIssueCLI(f.vals["remote"])
	if err != nil {
		return err
	}
	author := f.vals["author"]
	if author == "" {
		author = c.author
	}
	author = sanitizeAuthor(author)
	noPush := f.vals["no-push"] != "" || hasFlag(args[1:], "no-push")

	switch sub {
	case "new":
		title := strings.TrimSpace(f.vals["title"])
		if title == "" {
			return errors.New(`usage: vole issue new -title "..." [-body text] [-label a,b]`)
		}
		body, err := readBody(f.vals["body"], f.vals["body-file"])
		if err != nil {
			return err
		}
		iss, err := issues.New(title, body, author, splitLabels(f.vals["label"]), time.Now())
		if err != nil {
			return err
		}
		if err := issues.Create(c.git, iss, author); err != nil {
			return err
		}
		fmt.Printf("%s\t%s\n", iss.ID, iss.Title)
		return c.push(noPush)

	case "comment":
		if len(f.rest) != 1 {
			return errors.New("usage: vole issue comment <id> -body text")
		}
		body, err := readBody(f.vals["body"], f.vals["body-file"])
		if err != nil {
			return err
		}
		if strings.TrimSpace(body) == "" {
			return errors.New("a comment needs a body")
		}
		id, err := c.resolveID(f.rest[0])
		if err != nil {
			return err
		}
		cm, err := issues.NewComment(body, author, time.Now())
		if err != nil {
			return err
		}
		if err := issues.AddComment(c.git, id, cm, author); err != nil {
			return err
		}
		fmt.Println("commented on", id)
		return c.push(noPush)

	case "close", "reopen":
		if len(f.rest) != 1 {
			return fmt.Errorf("usage: vole issue %s <id>", sub)
		}
		id, err := c.resolveID(f.rest[0])
		if err != nil {
			return err
		}
		state := "closed"
		if sub == "reopen" {
			state = "open"
		}
		iss, err := issues.Update(c.git, id, func(i *issues.Issue) error {
			i.State = state
			return nil
		}, author)
		if err != nil {
			return err
		}
		fmt.Printf("%s\t%s\t%s\n", iss.ID, iss.State, iss.Title)
		return c.push(noPush)

	case "list":
		list, err := c.load()
		if err != nil {
			return err
		}
		state := f.vals["state"]
		label := f.vals["label"]
		shown := 0
		for _, iss := range list {
			if state != "" && state != "all" && iss.State != state {
				continue
			}
			if label != "" && !hasLabel(iss, label) {
				continue
			}
			fmt.Printf("%-8s %-28s %-6s %s\n", shortID(iss.ID), iss.State, iss.Author, iss.Title)
			shown++
		}
		if shown == 0 {
			fmt.Fprintln(os.Stderr, "no matching issues")
		}
		return nil

	case "show":
		if len(f.rest) != 1 {
			return errors.New("usage: vole issue show <id>")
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
			fmt.Printf("\n%s\n", strings.TrimRight(iss.Description, "\n"))
			for _, cm := range iss.Comments {
				fmt.Printf("\n--- %s (%s) ---\n%s", cm.Author, cm.Created.Format(time.RFC3339),
					strings.TrimRight(cm.Body, "\n")+"\n")
			}
			return nil
		}
		return fmt.Errorf("no issue matching %q", id)
	}
	return fmt.Errorf("unknown issue subcommand %q", sub)
}

func readBody(inline, file string) (string, error) {
	switch {
	case file == "-":
		b, err := io.ReadAll(os.Stdin)
		return string(b), err
	case file != "":
		b, err := os.ReadFile(file)
		return string(b), err
	case inline != "":
		return inline + "\n", nil
	}
	return "", nil
}

func splitLabels(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if l := strings.TrimSpace(part); l != "" {
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}

func hasLabel(iss *issues.Issue, label string) bool {
	for _, l := range iss.Labels {
		if l == label {
			return true
		}
	}
	return false
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func hasFlag(args []string, name string) bool {
	for _, a := range args {
		if a == "-"+name || a == "--"+name {
			return true
		}
	}
	return false
}

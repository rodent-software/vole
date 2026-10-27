package client

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/metadata"
)

// Branch operates on the clone in the current directory: one branch, one remote,
// one author. Issue commands use it for the metadata branch; site and release
// commands use the same plumbing for their ref, because a write over SSH is a
// write over SSH whichever ref it moves.
type Branch struct {
	Repo   *git.Repo
	Remote string
	Author string
	Ref    string
}

// NewBranch opens the metadata branch in the clone the process is running in.
func NewBranch(remote, ref string) (*Branch, error) {
	dir, err := CurrentGitDir()
	if err != nil {
		return nil, err
	}
	b, err := OpenBranch(dir, remote, ref, "")
	if err != nil {
		return nil, err
	}
	branch := strings.TrimPrefix(b.Ref, "refs/heads/")
	if cur, err := b.Repo.CurrentBranch(); err == nil && cur == branch {
		return nil, fmt.Errorf("the %s branch is checked out here; git will not fetch into it. "+
			"Switch to another branch (git switch main) and run the command again", branch)
	}
	return b, nil
}

// OpenBranch opens a branch in an explicit git directory. That form is what a CI
// runner uses: it has a checkout it did not inherit from the process's cwd, and
// the branch is never the checked-out one.
func OpenBranch(gitDir, remote, ref, author string) (*Branch, error) {
	if remote == "" {
		remote = "origin"
	}
	if !strings.HasPrefix(ref, "refs/") {
		ref = "refs/heads/" + ref
	}
	if author == "" {
		author = DefaultAuthor(gitDir)
	}
	b := &Branch{Repo: git.Open(gitDir), Remote: remote, Author: author, Ref: ref}
	_ = b.Fetch() // may legitimately fail on the first run: no branch yet
	return b, nil
}

// Fetch resets the local branch to the remote's. It is called before a write and
// again after a lost push race, where discarding our local commit and re-applying
// the change on the new tip is cheaper than merging: every entity is its own
// file, so re-applying cannot conflict.
func (b *Branch) Fetch() error {
	if !IsRemoteURL(b.Remote) && !HasRemote(b.Repo.Dir, b.Remote) {
		return nil // nothing named to fetch from; the commit stays local
	}
	cmd := exec.Command("git", "fetch", "--quiet", b.Remote, "+"+b.Ref+":"+b.Ref)
	cmd.Dir = b.Repo.Dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("fetch %s: %w: %s", b.Remote, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// CommitAndPush pushes, and on a lost race re-applies the change on the new tip
// and tries again. Two authors editing different entities is normal and must not
// surface as an error the user has to resolve by hand; re-applying cannot conflict
// because every entity is its own file.
func (b *Branch) CommitAndPush(noPush bool, reapply func() error) error {
	if noPush {
		fmt.Fprintf(os.Stderr, "committed locally; push with: git push %s %s\n", b.Remote, b.Ref)
		return nil
	}
	// A URL is a remote in its own right: a CI runner pushes to one without the clone
	// having configured it as a named remote.
	if !IsRemoteURL(b.Remote) && !HasRemote(b.Repo.Dir, b.Remote) {
		fmt.Fprintf(os.Stderr, "no remote named %q; committed locally. Push with: git push <remote> %s\n",
			b.Remote, b.Ref)
		return nil
	}

	const attempts = 12
	announced := false
	for attempt := 1; ; attempt++ {
		err := b.pushOnce()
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
		// Back off exponentially and spread the jitter across the whole interval.
		// Concurrent writers that sleep the same amount collide again on the next
		// round, and a linear delay gives the last of a crowd too little room to win
		// before the budget runs out.
		wait := 25 * time.Millisecond << min(attempt-1, 4)
		if wait > 400*time.Millisecond {
			wait = 400 * time.Millisecond
		}
		time.Sleep(wait/2 + time.Duration(rand.IntN(int(wait/2)+1)))
		if ferr := b.Fetch(); ferr != nil {
			return ferr
		}
		if rerr := reapply(); rerr != nil {
			return fmt.Errorf("re-applying after a concurrent push failed: %w", rerr)
		}
	}
}

func (b *Branch) pushOnce() error {
	cmd := exec.Command("git", "push", "--quiet", b.Remote, b.Ref+":"+b.Ref)
	cmd.Dir = b.Repo.Dir
	var stderr bytes.Buffer
	cmd.Stdout = os.Stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, &stderr)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// isLostRace distinguishes a lost race, which is retryable, from a policy
// rejection, which is not. A lost race has several shapes: our commit is no
// longer a fast-forward, our push arrives after someone else moved the ref and
// carries a stale old-oid ("incorrect old value provided"), the branch is created
// by two writers at once ("reference already exists"), or the server is holding
// the ref lock for another push while its value changes ("cannot lock ref"). The
// last one is why this has to look at more than the obvious rejections: it is a
// lock, not a policy, and it clears on its own.
func isLostRace(err error) bool {
	msg := err.Error()
	for _, marker := range []string{
		"non-fast-forward",
		"fetch first",
		"incorrect old value provided",
		"reference already exists",
		"cannot lock ref",
		"stale info",
		"Updates were rejected",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// Issues loads the issues on this branch.
func (b *Branch) Issues() ([]*metadata.Issue, error) {
	if sha, err := b.Repo.RevParse(metadata.Ref); err == nil && sha == "" {
		return nil, nil
	}
	return metadata.LoadIssues(b.Repo, metadata.Ref)
}

// Numbers returns the `#42` aliases of this branch. The numbering is derived from
// history, so a clone that has the branch can answer without the server.
func (b *Branch) Numbers() (*metadata.Numbers, error) {
	return metadata.LoadNumbers(b.Repo, metadata.Ref)
}

// ResolveIssueID turns what a human typed into a full id. `list` prints numbers and
// short ids, so every id-taking command has to accept a number or a prefix or the
// output is not usable.
func (b *Branch) ResolveIssueID(given string) (string, error) {
	given = strings.ToUpper(metadata.TrimReference(given))
	if given == "" {
		return "", fmt.Errorf("an issue id is required")
	}
	if num, ok := metadata.ParseNumber(given); ok {
		nums, err := b.Numbers()
		if err != nil {
			return "", err
		}
		found, kind, ok := nums.At(num)
		if !ok {
			return "", fmt.Errorf("no issue or change request is #%d", num)
		}
		if kind != metadata.KindIssue {
			return "", fmt.Errorf("#%d is a change request, not an issue: %s", num, found)
		}
		return found, nil
	}
	list, err := b.Issues()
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

// ApplyIssue runs mutate against one issue and pushes the result. "The branch
// already says this" is success, not an error: a rerun of a command must stay
// idempotent without growing a linear log, so Update reports ErrNoChange and the
// branch does not move. The returned issue is nil when nothing was committed.
func (b *Branch) ApplyIssue(id string, mutate func(*metadata.Issue) error, actor string, noPush bool) (*metadata.Issue, error) {
	var updated *metadata.Issue
	reapply := func() error {
		var uerr error
		updated, uerr = metadata.UpdateIssue(b.Repo, id, mutate, actor)
		if errors.Is(uerr, metadata.ErrNoChange) {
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
	if err := b.CommitAndPush(noPush, reapply); err != nil {
		return nil, err
	}
	return updated, nil
}

// SetIssueState closes or reopens one issue. It is a dedicated path rather than
// ApplyIssue so the metadata commit names the state, which is what the activity
// feed reads.
func (b *Branch) SetIssueState(id, state, actor string, noPush bool) (*metadata.Issue, error) {
	var updated *metadata.Issue
	reapply := func() error {
		var uerr error
		updated, uerr = metadata.SetIssueState(b.Repo, id, state, actor)
		if errors.Is(uerr, metadata.ErrNoChange) {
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
	if err := b.CommitAndPush(noPush, reapply); err != nil {
		return nil, err
	}
	return updated, nil
}

// ResolveCommentID turns a typed comment id into a full one, the way
// ResolveIssueID does for issues: a prefix has to work or printed ids are unusable.
func (b *Branch) ResolveCommentID(issueID, given string) (string, error) {
	given = strings.ToUpper(strings.TrimSpace(given))
	if given == "" {
		return "", fmt.Errorf("a comment id is required")
	}
	list, err := b.Issues()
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

// RepoName is the repository this clone's remote names, for building page URLs.
func (b *Branch) RepoName() string {
	if _, _, path, err := SSHTarget(b.Repo.Dir, b.Remote); err == nil {
		return RepoNameFromPath(path)
	}
	return ""
}

package client

// Resolving the head of a change request.
//
// A request names the commit it reviews and, when that commit is a branch's tip,
// the branch it follows. Both must be what the forge sees, not what this clone
// last fetched: a clone that is behind would otherwise record a commit the
// branch has already moved past, and a request for a commit the base already has
// would review nothing at all.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Head is the commit a request follows and the branch, when it has one.
type Head struct {
	SHA string
	// Branch is the branch the request follows. It is empty when the head is a
	// tag or a bare commit, which pins the request to that commit.
	Branch string
	// Stale reports that the branch exists locally and on the remote at
	// different commits, and the remote tip is the one recorded.
	Stale bool
	// LocalOnly reports that the name is a branch with no remote counterpart, so
	// the request points at the local commit until the branch is pushed.
	LocalOnly bool
}

// ResolveHead turns a branch, tag or commit into the full id a request will
// follow. A branch is resolved on the remote the metadata write pushes to, so a
// stale clone cannot record an old tip. allowOffline lets a --no-push caller use
// the local ref when the remote cannot be reached; a caller that will push
// should not guess.
func ResolveHead(b *Branch, rev string, allowOffline bool) (Head, error) {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		rev = "HEAD"
	}
	name := strings.TrimPrefix(rev, "refs/heads/")
	// "HEAD" passes check-ref-format as a branch name, which would send a detached
	// HEAD through the branch path; it is a revision, not a branch.
	if name != "" && name != "HEAD" && b.Repo.ValidBranch(name) {
		local, _ := b.Repo.RevParse("refs/heads/" + name)
		remote, ok, err := RemoteBranchTip(b, name)
		switch {
		case err != nil && !allowOffline:
			return Head{}, fmt.Errorf("cannot check %s on %s: %w", name, b.Remote, err)
		case err != nil:
			if local != "" {
				return Head{SHA: local, Branch: name, LocalOnly: true}, nil
			}
			// No local branch either: let the revision resolve below, or fail there.
		case ok:
			return Head{SHA: remote, Branch: name, Stale: local != "" && local != remote}, nil
		case local != "":
			return Head{SHA: local, Branch: name, LocalOnly: true}, nil
		}
	}
	out, err := b.Repo.RevParseFull(rev)
	if err != nil || out == "" {
		return Head{}, fmt.Errorf("%q does not name a commit", rev)
	}
	return Head{SHA: out}, nil
}

// RemoteBranchTip reads a branch's tip from the remote without fetching it, so
// the answer is the forge's current view. A missing branch is ("", false, nil);
// an unreachable remote is an error, because "not found" and "could not ask" are
// different answers.
func RemoteBranchTip(b *Branch, name string) (string, bool, error) {
	cmd := exec.Command("git", "ls-remote", "--heads", b.Remote, "refs/heads/"+name)
	cmd.Dir = b.Repo.Dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", false, fmt.Errorf("ls-remote %s: %w: %s", b.Remote, err, strings.TrimSpace(errb.String()))
	}
	fields := strings.Fields(out.String())
	if len(fields) != 2 || fields[1] != "refs/heads/"+name || fields[0] == "" {
		return "", false, nil
	}
	return fields[0], true, nil
}

// NothingToReview reports whether head is already contained in base, which makes
// a request for it an empty review.
//
// The base is the remote's branch, not this clone's: a feature worktree usually
// commits on its local base branch, so the local ref can be the head itself and
// would call every request empty. Only when the remote cannot answer does the
// last fetched tracking ref, then the local branch, stand in. The ancestry check
// is skipped for a tip this clone does not have; equality still holds.
func NothingToReview(b *Branch, base, head string) bool {
	base = strings.TrimPrefix(strings.TrimSpace(base), "refs/heads/")
	if base == "" || head == "" {
		return false
	}
	var tips []string
	if tip, ok, err := RemoteBranchTip(b, base); err == nil && ok {
		tips = append(tips, tip)
	} else {
		if !IsRemoteURL(b.Remote) {
			if tip, err := b.Repo.RevParse("refs/remotes/" + b.Remote + "/" + base); err == nil && tip != "" {
				tips = append(tips, tip)
			}
		}
		if tip, err := b.Repo.RevParse("refs/heads/" + base); err == nil && tip != "" {
			tips = append(tips, tip)
		}
	}
	for _, tip := range tips {
		if tip == head {
			return true
		}
	}
	for _, tip := range tips {
		if in, err := b.Repo.IsAncestor(head, tip); err == nil && in {
			return true
		}
	}
	return false
}

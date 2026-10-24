package hook

// Lock enforcement at the push boundary.
//
// git-lfs enforces locks on the *client*: its pre-push hook asks the server which locks
// exist and refuses to send a push that touches somebody else's. That is a courtesy, not
// a rule — a client with the hook disabled, or a plain `git push` of a binary that was
// never tracked, walks straight past it. So the refusal lives here, at the one place
// this forge already enforces everything else, and the client-side check becomes what it
// always was: a faster error message.
//
// What this protects is narrow on purpose. A lock names one path; the push is refused
// only if it *changes* that path. Reading, branching, merging something untouched and
// force-pushing history are all left alone, because none of them can discard the work the
// lock exists to protect.

import (
	"fmt"
	"sort"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/locks"
)

// lockedPathFindings reports a push that would write over a path another account holds.
// actorID is the account the SSH key resolved to; who renders ids as names.
func lockedPathFindings(g *gitx.Repo, c change, table map[string]locks.Lock, actorID string, who func(string) string) ([]string, error) {
	// A tag names a commit that already exists, so it changes no path. A ref deletion
	// removes a name, not a file.
	if !isBranchPush(c) {
		return nil, nil
	}
	paths, err := changedPaths(g, c)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range paths {
		held, ok := table[p]
		if !ok || held.Owner == actorID {
			continue
		}
		out = append(out, fmt.Sprintf(
			"%s: %s is locked by %s — unlock it with `git lfs unlock %s`, or ask them to "+
				"release it, before pushing a change to it",
			c.ref, p, who(held.Owner), p))
	}
	return out, nil
}

// isBranchPush is a push that can change a working tree: a branch, updated to a commit
// that is not a deletion.
func isBranchPush(c change) bool {
	if len(c.ref) < len("refs/heads/") || c.ref[:len("refs/heads/")] != "refs/heads/" {
		return false
	}
	return c.new != "" && c.new != gitx.ZeroSHA
}

// changedPaths is every path the push writes, deletes or renames. A new branch is
// compared against the empty tree, which is what its creation is.
func changedPaths(g *gitx.Repo, c change) ([]string, error) {
	if c.old == "" || c.old == gitx.ZeroSHA {
		blobs, err := g.LsTreeR(c.new)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(blobs))
		for _, b := range blobs {
			out = append(out, b.Name)
		}
		sort.Strings(out)
		return out, nil
	}
	status, err := g.DiffStatus(c.old, c.new)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(status))
	for p := range status {
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

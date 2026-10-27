package git

// "Would this land?" without a worktree.
//
// `git merge-tree --write-tree` performs the merge in memory and names the paths
// that conflict. A change request page can then say "this needs a rebase" instead
// of leaving the discovery to whoever runs `git merge` locally an hour later.
// Nothing is written: the tree it names is thrown away and the repository is
// unchanged, which is what makes it safe to run on a page view.

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// treeIDRE is what a successful merge prints first: the id of the tree it built.
var treeIDRE = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// MergeConflicts reports the paths that would conflict if head were merged into
// base. An empty slice means the merge is clean; an error means the question could
// not be asked.
//
// merge-tree exits 1 both when the merge conflicts and when it cannot resolve a
// revision, so the exit status alone is not an answer. What separates them is the
// output: a real merge prints the resulting tree's id first, and a refusal prints
// a message instead.
func (r *Repo) MergeConflicts(base, head string) ([]string, error) {
	_, conflicts, err := r.MergeTree(base, head)
	return conflicts, err
}

// MergeTree performs the same in-memory merge and also returns the id of the tree
// it built, which is what a real merge commit needs. Asking for it is how a
// landing operation merges without a worktree: the tree is in the object store,
// so a commit over it costs nothing even when the merge is thrown away because the
// ref moved in the meantime.
func (r *Repo) MergeTree(base, head string) (string, []string, error) {
	out, errs, err := r.run(nil, "merge-tree", "--write-tree", "--name-only", "--no-messages", base, head)
	text := string(out)
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 1 {
			return "", nil, fmt.Errorf("merge-tree %s %s: %w: %s", base, head, err, errs)
		}
		if !treeIDAhead(text) {
			reason := strings.TrimSpace(text)
			if reason == "" {
				reason = errs
			}
			return "", nil, fmt.Errorf("cannot merge %s into %s: %s", head, base, reason)
		}
	}
	tree, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(tree), parseMergeTree(text), nil
}

// treeIDAhead reports whether the output starts with a tree id rather than a
// complaint.
func treeIDAhead(out string) bool {
	first, _, _ := strings.Cut(out, "\n")
	return treeIDRE.MatchString(strings.TrimSpace(first))
}

// parseMergeTree reads --write-tree output: the merged tree's id, then one
// conflicted path per line. A clean merge prints the id and nothing else.
func parseMergeTree(out string) []string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) < 2 {
		return nil
	}
	var paths []string
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			break // informational messages follow, and they are not paths
		}
		paths = append(paths, line)
	}
	return paths
}

// MergeBase is the commit where two histories diverged, which is the "old" side of
// a three-dot review: what the branch changed relative to, not the tip it will be
// merged onto.
func (r *Repo) MergeBase(a, b string) (string, error) {
	out, errs, err := r.run(nil, "merge-base", a, b)
	if err != nil {
		return "", fmt.Errorf("merge-base %s %s: %w: %s", a, b, err, errs)
	}
	return strings.TrimSpace(string(out)), nil
}

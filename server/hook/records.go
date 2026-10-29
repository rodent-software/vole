package hook

// CI run records no longer live on the metadata branch. A runner sends the result
// over its authenticated finish channel, and the server stores it in runs.db. The
// push boundary's only remaining job is to refuse a client that tries to put a
// record back: a record in Git would be ignored by the server and would grow the
// branch again.
//
// Deletions are allowed so an operator can remove records written before the move.
// Additions, edits and renames are refused.

import (
	"fmt"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
)

func recordFindings(g *git.Repo, c change) []string {
	changes, err := runs.RecordChanges(g, c.old, c.new)
	if err != nil {
		return []string{fmt.Sprintf("%s: cannot read the run records in this push: %v", c.ref, err)}
	}
	var problems []string
	for _, ch := range changes {
		if ch.Status == "D" {
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"%s: run records are stored in the instance database now; a runner reports a result with finish, not a push",
			ch.Path))
	}
	return problems
}

// openRuns opens the run queue for one gate check. The pre-receive hook is a
// process that answers one push and exits, so the store is opened per check and not
// closed: the close would come after the answer, and the process ends there anyway.
// The server, which is long-lived, passes its own open handle instead.
func openRuns(path string) func() (*runs.Store, error) {
	if path == "" {
		return nil
	}
	return func() (*runs.Store, error) { return runs.Open(path) }
}

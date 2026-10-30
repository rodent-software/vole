package server_test

// The index used to become current on the next read, which put the delta of a
// push inside a page render. Post-receive applies it as the push lands; this is
// the wiring test: a push, then a query with no Ensure in between.

import (
	"testing"

	"github.com/rodent-software/vole/forge/index"
)

func TestPushRefreshesTheIndexBeforeTheNextRead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	m := mustRepo(t, f)

	work := f.issuesRepo(t, issueFiles(testIssueID, "Indexed by the push", "body\n"))
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push issues: %v\n%s", err, errs)
	}

	// No Ensure: post-receive ran in the push, so the rows are already there.
	rows, err := f.srv.Index.Issues(m.ID, index.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != testIssueID {
		t.Fatalf("the push did not refresh the index: %+v", rows)
	}
	if rows[0].Title != "Indexed by the push" {
		t.Fatalf("row title = %q", rows[0].Title)
	}
}

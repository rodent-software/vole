package web

import (
	"testing"
	"time"

	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

func adminWebFixture(t *testing.T) *webFixture {
	t.Helper()
	f := newWebFixture(t)
	if _, _, err := f.ident.CreateWithInviteRole("root", access.Admin, "setup", time.Hour); err != nil {
		t.Fatal(err)
	}
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	acl, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := acl.SetEntry("root", access.Admin.String()); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(acl, "setup"); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.Upsert(m); err != nil {
		t.Fatal(err)
	}
	return f
}

// seedCommit puts a small tree on main and returns its commit id.
func seedCommit(t *testing.T, f *webFixture, m *repo.Meta) string {
	t.Helper()
	head, err := git.CommitFiles(m.Git(), "refs/heads/main", func(files map[string][]byte) error {
		files["README.md"] = []byte("# Demo\n\nA small repository.\n")
		files["main.go"] = []byte("package main\n\nfunc main() {}\n")
		files["dir/file.txt"] = []byte("hello\nworld\n")
		return nil
	}, "initial commit", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	return head
}

// seedRequest creates a change request from a feature branch and returns it.
func seedRequest(t *testing.T, f *webFixture, m *repo.Meta, head string) *metadata.Request {
	t.Helper()
	if err := m.Git().UpdateRef("refs/heads/feature", head); err != nil {
		t.Fatal(err)
	}
	req, err := metadata.NewRequest("Adjust readme", "body text", "alice", "main", head, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	req.HeadRef = "feature"
	if err := metadata.CreateRequest(m.Git(), req, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	return req
}

func loadIssueID(t *testing.T, m *repo.Meta) string {
	t.Helper()
	issues, err := metadata.LoadIssues(m.Git(), metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) == 0 {
		t.Fatal("fixture issue was not created")
	}
	return issues[0].ID
}

// swap sets *target to value and returns a function that restores the old value.
// Tests use it instead of copying Web, which contains locks.
func swap[T any](target *T, value T) func() {
	old := *target
	*target = value
	return func() { *target = old }
}

package index

// The search surface: what a query finds, in what order, and what it must not
// find after a deletion. The rows are derived from the same branch as the lists,
// so these tests use the same fixture.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

func newSecondRepo(t *testing.T, s *Store, name string) (*repo.Meta, *git.Repo) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name+".git")
	if err := git.InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(dir)
	tree, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	seed, err := g.CommitTree(tree, "", "seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(metadata.Ref, seed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO repos(id, name, created) VALUES(?,?,0)`, name, name); err != nil {
		t.Fatal(err)
	}
	return &repo.Meta{ID: name, Name: name, Dir: dir}, g
}

func addIssueComment(t *testing.T, g *git.Repo, issueID, body string, at time.Time) *metadata.Comment {
	t.Helper()
	c, err := metadata.NewIssueComment(body, "wilbur", at)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddIssueComment(g, issueID, c, "wilbur"); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSearchFindsIssuesChangesAndComments(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Retry budget", now, nil, nil)
	req := createIndexedRequest(t, g, "Add a retry budget to the client", now.Add(time.Minute), nil)
	addIssueComment(t, g, iss.ID, "the flaky network needs a retry budget", now.Add(2*time.Minute))
	reqComment, err := metadata.NewRequestComment("flaky network again", "wilbur", now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.AddRequestComment(g, req.ID, reqComment, "wilbur"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	results, err := s.Search([]string{m.ID}, "retry", 20)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, r := range results {
		kinds[r.Kind] = true
		if r.RepoID != m.ID {
			t.Fatalf("result from another repo: %+v", r)
		}
	}
	for _, want := range []string{KindIssue, KindRequest, KindIssueComment} {
		if !kinds[want] {
			t.Fatalf("search for retry did not find a %s: %+v", want, results)
		}
	}
	// A comment result names its parent and that parent's number.
	for _, r := range results {
		if r.Kind != KindIssueComment {
			continue
		}
		if r.ParentID != iss.ID || r.Number != 1 {
			t.Fatalf("issue comment result = %+v, want parent %s at #1", r, iss.ID)
		}
	}

	// A prefix finds the word, and punctuation in the box cannot break FTS5's
	// grammar.
	for _, term := range []string{"retr", `"retry"`, "retry-network", "RETRY"} {
		if _, err := s.Search([]string{m.ID}, term, 20); err != nil {
			t.Fatalf("search %q: %v", term, err)
		}
	}
	if results, err := s.Search([]string{m.ID}, "flaky", 20); err != nil {
		t.Fatal(err)
	} else if len(results) != 2 {
		t.Fatalf("search for flaky = %+v, want the two comments", results)
	}
}

func TestSearchIsScopedToTheGivenRepositories(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	other, og := newSecondRepo(t, s, "other")
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	createIndexedIssue(t, g, "Shared word in demo", now, nil, nil)
	otherIssue, err := metadata.NewIssue("Shared word in other", "body", "keenan", nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.CreateIssue(og, otherIssue, "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(other); err != nil {
		t.Fatal(err)
	}

	results, err := s.Search([]string{m.ID}, "shared", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].RepoID != m.ID {
		t.Fatalf("scoped search = %+v, want only %s", results, m.ID)
	}
	both, err := s.Search([]string{m.ID, other.ID}, "shared", 20)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, r := range both {
		seen[r.RepoID] = true
	}
	if !seen[m.ID] || !seen[other.ID] {
		t.Fatalf("both-repo search = %+v, want one result per repo", both)
	}
	if results, err := s.Search(nil, "shared", 20); err != nil || len(results) != 0 {
		t.Fatalf("search with no repos = %+v, %v; want nothing", results, err)
	}
}

func TestSearchAnswersNumbersAndIDPrefixesFirst(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "First", now, nil, nil)
	req := createIndexedRequest(t, g, "Second", now.Add(time.Minute), nil)
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}

	for _, term := range []string{"#2", "2"} {
		results, err := s.Search([]string{m.ID}, term, 20)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) == 0 || results[0].ID != req.ID || results[0].Kind != KindRequest || results[0].Number != 2 {
			t.Fatalf("search %q first result = %+v, want request %s at #2", term, results, req.ID)
		}
	}
	results, err := s.Search([]string{m.ID}, iss.ID[:10], 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) == 0 || results[0].ID != iss.ID || results[0].Kind != KindIssue {
		t.Fatalf("id prefix search = %+v, want issue %s", results, iss.ID)
	}
}

func TestSearchForgetsDeletedCommentsAndEntities(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Keep", now, nil, nil)
	gone := createIndexedRequest(t, g, "Delete me", now.Add(time.Minute), nil)
	comment := addIssueComment(t, g, iss.ID, "a sentence about mandolins", now.Add(2*time.Minute))
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if results, err := s.Search([]string{m.ID}, "mandolins", 20); err != nil || len(results) != 1 {
		t.Fatalf("search before deletion = %+v, %v", results, err)
	}

	if _, err := metadata.DeleteIssueComment(g, iss.ID, comment.ID, "wilbur"); err != nil {
		t.Fatal(err)
	}
	prefix := metadata.RequestsDir + "/" + gone.ID + "/"
	if _, err := git.CommitFiles(g, metadata.Ref, func(files map[string][]byte) error {
		for path := range files {
			if strings.HasPrefix(path, prefix) {
				delete(files, path)
			}
		}
		return nil
	}, "delete the request", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if results, err := s.Search([]string{m.ID}, "mandolins", 20); err != nil || len(results) != 0 {
		t.Fatalf("deleted comment still found: %+v, %v", results, err)
	}
	if results, err := s.Search([]string{m.ID}, "Delete", 20); err != nil || len(results) != 0 {
		t.Fatalf("deleted request still found: %+v, %v", results, err)
	}
}

// TestIndexRepoRebuildsSearch is the same contract as the other tables: a
// rebuild and a delta must describe the same repository.
func TestIndexRepoRebuildsSearch(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	now := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	iss := createIndexedIssue(t, g, "Rebuild search", now, nil, nil)
	addIssueComment(t, g, iss.ID, "this comment must be reindexed", now.Add(time.Minute))
	if err := s.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	results, err := s.Search([]string{m.ID}, "reindexed", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Kind != KindIssueComment || results[0].ParentID != iss.ID {
		t.Fatalf("rebuilt search = %+v", results)
	}
}

package server_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	voleid "github.com/rodent-software/vole/core/id"
)

func TestRepositorySearchOnlyFindsVisibleRepositories(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	notes, err := f.srv.Repos.Create("notes", f.ownerID, "release notes and drafts")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(notes); err != nil {
		t.Fatal(err)
	}
	f.publish("notes")

	secret, err := f.srv.Repos.Create("secret", f.ownerID, "hidden roadmap")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secret); err != nil {
		t.Fatal(err)
	}

	if _, body := f.get("/?q=notes"); !strings.Contains(body, `href="/r/notes"`) || strings.Contains(body, "secret") {
		t.Fatalf("name search = %q", body)
	}
	if _, body := f.get("/?q=RELEASE"); !strings.Contains(body, `href="/r/notes"`) {
		t.Fatalf("case-insensitive description search missed notes:\n%s", body)
	}
	if _, body := f.get("/?q=hidden"); strings.Contains(body, "secret") {
		t.Fatalf("search leaked a private repository:\n%s", body)
	}
	if _, body := f.get("/?q=nothingmatches"); !strings.Contains(body, "No repositories match") {
		t.Fatalf("empty search state missing:\n%s", body)
	}
	if _, body := f.get("/"); !strings.Contains(body, `name="q"`) {
		t.Fatalf("index page has no search form:\n%s", body)
	}
}

func TestIssueListPaginates(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	files := map[string]string{}
	now := time.Now().UTC()
	for i := 1; i <= 27; i++ {
		id, err := voleid.New(now.Add(time.Duration(i) * time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
		files["issues/"+id+"/issue.md"] = issueFile(
			fmt.Sprintf("Issue %02d", i), "keenan", "open", "2026-10-22T21:00:00Z", nil, "body\n",
		)
	}
	work := f.issuesRepo(t, files)
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("issues push: %s", errs)
	}

	_, page1 := f.get("/r/" + f.repo + "/issues")
	if !strings.Contains(page1, "Issue 27") || strings.Contains(page1, "Issue 01") {
		t.Fatalf("page 1 has the wrong issues:\n%s", page1)
	}
	if !strings.Contains(page1, "page 1 of 2") || !strings.Contains(page1, ">Next<") {
		t.Fatalf("page 1 has no next link:\n%s", page1)
	}
	_, page2 := f.get("/r/" + f.repo + "/issues?page=2")
	if !strings.Contains(page2, "Issue 01") || !strings.Contains(page2, "Issue 02") {
		t.Fatalf("page 2 is missing the oldest issues:\n%s", page2)
	}
	if strings.Contains(page2, "Issue 27") {
		t.Fatalf("page 2 repeated the newest issue:\n%s", page2)
	}
	if !strings.Contains(page2, ">Previous<") {
		t.Fatalf("page 2 has no previous link:\n%s", page2)
	}
}

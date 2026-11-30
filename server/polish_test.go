package server_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/forge/repo"
)

func TestRepositorySearchOnlyFindsVisibleRepositories(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	notes, err := f.srv.Repos.Create("notes", repo.CreateOptions{Owner: f.ownerID, Description: "release notes and drafts"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(notes); err != nil {
		t.Fatal(err)
	}
	f.publish("notes")

	secret, err := f.srv.Repos.Create("secret", repo.CreateOptions{Owner: f.ownerID, Description: "hidden roadmap"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secret); err != nil {
		t.Fatal(err)
	}

	if _, body := f.get("/?q=notes"); !strings.Contains(body, `href="/notes"`) || strings.Contains(body, "secret") {
		t.Fatalf("name search = %q", body)
	}
	if _, body := f.get("/?q=RELEASE"); !strings.Contains(body, `href="/notes"`) {
		t.Fatalf("case-insensitive description search missed notes:\n%s", body)
	}
	if _, body := f.get("/?q=hidden"); strings.Contains(body, "secret") {
		t.Fatalf("search leaked a private repository:\n%s", body)
	}
	if _, body := f.get("/?q=nothingmatches"); !strings.Contains(body, "No repositories match") {
		t.Fatalf("empty search state missing:\n%s", body)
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

	_, page1 := f.get("/" + f.repo + "/issues")
	if !strings.Contains(page1, "Issue 27") || strings.Contains(page1, "Issue 01") {
		t.Fatalf("page 1 has the wrong issues:\n%s", page1)
	}
	if !strings.Contains(page1, "page 1 of 2") || !strings.Contains(page1, ">Next<") {
		t.Fatalf("page 1 has no next link:\n%s", page1)
	}
	_, page2 := f.get("/" + f.repo + "/issues?page=2")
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

func TestCodeSearchFindsNamesAndContents(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"main.go":       "package main\n// HelloNeedle lives here\n",
		"docs/guide.md": "# Guide\nneedle in docs\n",
		"README.md":     "nothing to find\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	code, body := f.get("/" + f.repo + "/search?q=needle&ref=main")
	if code != 200 {
		t.Fatalf("search page = %d", code)
	}
	for _, want := range []string{"main.go", "docs/guide.md", "HelloNeedle", "needle in docs"} {
		if !strings.Contains(body, want) {
			t.Fatalf("content search does not show %q:\n%s", want, body)
		}
	}
	if !strings.Contains(body, "main.go#L2") {
		t.Fatalf("content search has no line anchor:\n%s", body)
	}
	if _, body := f.get("/" + f.repo + "/search?q=guide&ref=main"); !strings.Contains(body, "docs/guide.md") {
		t.Fatalf("file name search missed docs/guide.md:\n%s", body)
	}
	if _, body := f.get("/" + f.repo + "/search?q=nothingmatches&ref=main"); !strings.Contains(body, "No file names match") || !strings.Contains(body, "No file content matches") {
		t.Fatalf("empty search state missing:\n%s", body)
	}
	if code, _ := f.get("/" + f.repo + "/search?q=needle&ref=nope"); code != 200 {
		t.Fatalf("unknown ref = %d, want an empty search page", code)
	}
}

func TestHomeFeedMergesVisibleRepositories(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	// The rail sits beside the introduction card; without one the page is the
	// repository list alone.
	f.instanceRepo(t, map[string][]byte{"profile/README.md": []byte("What this forge is for.")})
	work := workRepo(t, map[string]string{"readme.md": "public\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("public push: %s", errs)
	}
	publicIssues := f.issuesRepo(t, issueFiles("01M5JR2JK29KKMAA1T9MDNTPE1", "Public issue marker", "body\n"))
	if _, errs, err := f.git(publicIssues, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("public issues push: %s", errs)
	}

	secret, err := f.srv.Repos.Create("secret", repo.CreateOptions{Owner: f.ownerID, Description: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secret); err != nil {
		t.Fatal(err)
	}
	privateWork := workRepo(t, map[string]string{"hidden.md": "private\n"})
	if _, errs, err := f.git(privateWork, "push", f.sshURL("secret"), "main:refs/heads/main"); err != nil {
		t.Fatalf("private push: %s", errs)
	}
	privateIssues := f.issuesRepo(t, issueFiles("01M5JR2JK29KKMAA1T9MDNTPE2", "Private issue marker", "body\n"))
	if _, errs, err := f.git(privateIssues, "push", f.sshURL("secret"), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("private issues push: %s", errs)
	}

	_, body := f.get("/")
	if !strings.Contains(body, "Public issue marker") || !strings.Contains(body, `href="/demo"`) {
		t.Fatalf("home feed does not show the public repository:\n%s", body)
	}
	if strings.Contains(body, "Private issue marker") || strings.Contains(body, `href="/secret"`) {
		t.Fatalf("home feed leaked a private repository:\n%s", body)
	}
}

package server_test

// The shell is shared by every page: a missing path, a private repository, and a
// normal page must all come back as Vole HTML, not as a bare Go error string.

import (
	"strings"
	"testing"
	"time"
)

func TestUnknownPathIsAVolePage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.get("/no/such/page")
	if code != 404 {
		t.Fatalf("unknown path = %d, want 404", code)
	}
	if !strings.Contains(body, "Back to repositories") {
		t.Fatalf("unknown path is not the styled not-found page:\n%s", body)
	}
}

func TestRepositoryPagesShareTheTabHeader(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	for _, path := range []string{
		"/r/" + f.repo,
		"/r/" + f.repo + "/activity",
		"/r/" + f.repo + "/code",
		"/r/" + f.repo + "/issues",
		"/r/" + f.repo + "/requests",
		"/r/" + f.repo + "/releases",
		"/r/" + f.repo + "/runs",
		"/r/" + f.repo + "/locks",
	} {
		code, body := f.get(path)
		if code != 200 {
			t.Fatalf("%s = %d", path, code)
		}
		for _, want := range []string{">Overview<", ">Activity<", ">Code<", ">Issues<", ">Changes<", ">Releases<", ">Runs<", ">Locks<"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s is missing the %s tab:\n%s", path, want, body)
			}
		}
	}
}

func TestStaticAssetsAreServedFromTheBinary(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	code, body := f.get("/static/vole.css")
	if code != 200 {
		t.Fatalf("stylesheet = %d", code)
	}
	if !strings.Contains(body, "--accent") {
		t.Fatalf("stylesheet does not look like the token sheet:\n%s", body[:min(len(body), 200)])
	}
}

func TestRunsPageListsQueuedWork(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	run := queuedRun("01RUNPAGETEST0000000000000", f.repo, "unit-tests", time.Now().UTC())
	if _, err := f.srv.Runs.Enqueue(run, nil); err != nil {
		t.Fatal(err)
	}
	code, body := f.get("/r/" + f.repo + "/runs")
	if code != 200 {
		t.Fatalf("runs page = %d", code)
	}
	for _, want := range []string{"unit-tests", "/r/" + f.repo + "/runs/" + run.ID, "Queued"} {
		if !strings.Contains(body, want) {
			t.Fatalf("runs page does not show %q:\n%s", want, body)
		}
	}
}

func TestOverviewAndActivityPages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"README.md": "# Overview project\n\nA short description.\n",
		"main.go":   "package main\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	code, body := f.get("/r/" + f.repo)
	if code != 200 {
		t.Fatalf("overview = %d", code)
	}
	for _, want := range []string{"Overview project", "Recent commits", "Recent runs", "contributors", "Languages", "Go"} {
		if !strings.Contains(body, want) {
			t.Fatalf("overview page does not show %q:\n%s", want, body)
		}
	}
	// The activity tab is a separate page, and its commit filter is a fragment.
	code, body = f.get("/r/" + f.repo + "/activity")
	if code != 200 || !strings.Contains(body, "Activity") || !strings.Contains(body, "initial") {
		t.Fatalf("activity page = %d:\n%s", code, body)
	}
	resp, fragment := f.htmxGet(t, "/r/"+f.repo+"/activity?kind=commits", "")
	if resp.StatusCode != 200 || !strings.Contains(fragment, `id="activity-feed"`) ||
		strings.Contains(fragment, "<!doctype html>") || !strings.Contains(fragment, "initial") {
		t.Fatalf("commit activity fragment = %d:\n%s", resp.StatusCode, fragment)
	}
	// Code browsing moved to its own tab, and that page still lists the tree.
	if code, codePage := f.get("/r/" + f.repo + "/code"); code != 200 || !strings.Contains(codePage, "main.go") {
		t.Fatalf("code page = %d:\n%s", code, codePage)
	}
}

func TestSourceBlobIsHighlightedAndEscaped(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"main.go": "package main\n\n// <script>alert(1)</script>\nfunc main() {}\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	code, body := f.get("/r/" + f.repo + "/blob/main/main.go")
	if code != 200 {
		t.Fatalf("blob = %d", code)
	}
	if !strings.Contains(body, `class="chroma"`) {
		t.Fatalf("source was not highlighted:\n%s", body[:min(len(body), 500)])
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("source blob executed a tag:\n%s", body)
	}
}

func TestActivityFeedIncludesIssuesAndFilters(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"README.md": "# activity\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	issues := f.issuesRepo(t, issueFiles("01M5JR2JK29KKMAA1T9MDNTPE1", "Activity issue", "body\n"))
	if _, errs, err := f.git(issues, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("issues push: %s", errs)
	}

	_, body := f.get("/r/" + f.repo + "/activity")
	for _, want := range []string{"Activity issue", "opened issue", "committed"} {
		if !strings.Contains(body, want) {
			t.Fatalf("activity feed does not show %q:\n%s", want, body)
		}
	}
	_, body = f.get("/r/" + f.repo + "/activity?kind=issues")
	if !strings.Contains(body, "Activity issue") {
		t.Fatalf("issue filter dropped the issue:\n%s", body)
	}
	if strings.Contains(body, "committed") {
		t.Fatalf("issue filter kept a commit:\n%s", body)
	}
	resp, fragment := f.htmxGet(t, "/r/"+f.repo+"/activity?kind=issues", "")
	if resp.StatusCode != 200 || !strings.Contains(fragment, `id="activity-feed"`) ||
		!strings.Contains(fragment, "Activity issue") {
		t.Fatalf("issue activity fragment = %d:\n%s", resp.StatusCode, fragment)
	}
}

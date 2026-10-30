package server_test

// The search page: one query over issues, changes and comments, filtered by the
// same visibility rule the pages use.

import (
	"net/url"
	"strings"
	"testing"
)

func TestSearchFindsIssuesChangesAndComments(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserPost(t, "/r/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Widget telemetry"}, "body": {"the telemetry is noisy\n"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	issueURL := resp.Header.Get("Location")
	issueID := strings.TrimPrefix(issueURL, "/r/"+f.repo+"/issues/")

	resp, body = f.browserPost(t, "/r/"+f.repo+"/requests", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Reduce widget telemetry"}, "body": {"fewer events\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	changeURL := resp.Header.Get("Location")

	resp, body = f.browserPost(t, "/r/"+f.repo+"/issues/"+issueID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"a mandolin is not a widget\n"},
	})
	if resp.StatusCode >= 400 {
		t.Fatalf("comment: %d\n%s", resp.StatusCode, body)
	}

	// One term finds all three kinds; the comment result names its issue.
	_, page := f.browserGet(t, "/search?q=widget", cookie)
	for _, want := range []string{"Widget telemetry", "Reduce widget telemetry"} {
		if !strings.Contains(page, want) {
			t.Fatalf("search did not find %q:\n%s", want, page)
		}
	}
	if !strings.Contains(page, "Comment on an issue") {
		t.Fatalf("search did not name the comment result:\n%s", page)
	}

	// A body-only word finds the comment and links to it on the issue page, with
	// the matched word marked in the snippet.
	_, page = f.browserGet(t, "/search?q=mandolin", cookie)
	if !strings.Contains(page, "Comment on an issue") || !strings.Contains(page, issueURL+"#c-") {
		t.Fatalf("comment search did not link to its thread:\n%s", page)
	}
	if !strings.Contains(page, "<mark>mandolin</mark>") {
		t.Fatalf("comment search did not mark the match:\n%s", page)
	}

	// A `#42` number finds the entity it names.
	_, page = f.browserGet(t, "/search?q=%232", cookie)
	if !strings.Contains(page, changeURL) {
		t.Fatalf("number search did not find the change:\n%s", page)
	}
}

func TestSearchDoesNotShowPrivateRepositories(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	secret, err := f.srv.Repos.Create("secret", f.ownerID, "private work")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(secret); err != nil {
		t.Fatal(err)
	}
	work := f.issuesRepo(t, issueFiles(testIssueID, "Plutonium roadmap", "not for everyone\n"))
	if _, errs, err := f.git(work, "push", f.sshURL("secret"), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push private issue: %s", errs)
	}

	// The owner's search refreshes the private repository's rows, so the
	// anonymous answer below is the visibility rule and not a missing index.
	sess, cookie := f.browserSession(t, f.ownerID)
	if _, page := f.browserGet(t, "/search?q=plutonium", cookie); !strings.Contains(page, "Plutonium roadmap") {
		t.Fatalf("the owner cannot find the private issue:\n%s", page)
	}
	_ = sess

	code, page := f.get("/search?q=plutonium")
	if code != 200 {
		t.Fatalf("anonymous search: %d", code)
	}
	if strings.Contains(page, "Plutonium roadmap") {
		t.Fatalf("anonymous search returned a private issue:\n%s", page)
	}
	if !strings.Contains(page, "Nothing matches") {
		t.Fatalf("anonymous search did not report an empty result:\n%s", page)
	}
}

package server_test

// The command palette: one query over issues, changes and comments, filtered by
// the same visibility rule the pages use.

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"rodent.software/vole/forge/repo"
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

	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Widget telemetry"}, "body": {"the telemetry is noisy\n"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	issueURL := resp.Header.Get("Location")
	issueID := strings.TrimPrefix(issueURL, "/"+f.repo+"/issues/")

	resp, body = f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Reduce widget telemetry"}, "body": {"fewer events\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	changeURL := resp.Header.Get("Location")

	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+issueID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"a mandolin is not a widget\n"},
	})
	if resp.StatusCode >= 400 {
		t.Fatalf("comment: %d\n%s", resp.StatusCode, body)
	}

	// One term finds all three kinds; the comment result names its issue. The
	// palette is the whole result list now, so the fragment is the page.
	page := f.palette(t, "widget", cookie)
	if strings.Contains(page, "<html") || strings.Contains(page, `class="topbar"`) {
		t.Fatalf("palette returned page chrome instead of rows:\n%s", page)
	}
	for _, want := range []string{"Widget telemetry", "Reduce widget telemetry", "Comment on an issue"} {
		if !strings.Contains(page, want) {
			t.Fatalf("search did not find %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "All results for") {
		t.Fatalf("palette still links a removed full result page:\n%s", page)
	}

	// A body-only word finds the comment and links to it on the issue page, with
	// the matched word marked in the snippet.
	page = f.palette(t, "mandolin", cookie)
	if !strings.Contains(page, "Comment on an issue") || !strings.Contains(page, issueURL+"#c-") {
		t.Fatalf("comment search did not link to its thread:\n%s", page)
	}
	if !strings.Contains(page, "<mark>mandolin</mark>") {
		t.Fatalf("comment search did not mark the match:\n%s", page)
	}

	// A `#42` number finds the entity it names.
	page = f.palette(t, "#2", cookie)
	if !strings.Contains(page, changeURL) {
		t.Fatalf("number search did not find the change:\n%s", page)
	}

	// The fragment URL is also a browser location. A reader who opens it gets
	// the shell, not a bare list.
	bare, _ := f.browserGet(t, "/-/search/palette?q=mandolin", cookie)
	if bare.StatusCode != http.StatusFound || bare.Header.Get("Location") != "/" {
		t.Fatalf("palette without the HTMX header = %d %q, want a redirect home", bare.StatusCode, bare.Header.Get("Location"))
	}
}

// Repositories, accounts and release tags join the palette and keep the same
// visibility rule as repository pages.
func TestSearchFindsRepositoriesAccountsAndReleases(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v9.8.7", "-m", "release notes\n"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v9.8.7:refs/tags/v9.8.7"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	_, cookie := f.browserSession(t, f.ownerID)

	page := f.palette(t, "demo", cookie)
	if !strings.Contains(page, "Repositories") || !strings.Contains(page, `href="/demo"`) ||
		!strings.Contains(page, "Repository") {
		t.Fatalf("palette did not find the repository:\n%s", page)
	}
	page = f.palette(t, "keenan", cookie)
	if !strings.Contains(page, "Accounts") || !strings.Contains(page, `href="/-/u/keenan"`) ||
		!strings.Contains(page, "Account") {
		t.Fatalf("palette did not find the account:\n%s", page)
	}
	page = f.palette(t, "v9.8.7", cookie)
	if !strings.Contains(page, "Releases") || !strings.Contains(page, `href="/demo/releases/v9.8.7"`) ||
		!strings.Contains(page, "Release") {
		t.Fatalf("palette did not find the release:\n%s", page)
	}
}

// TestSearchPaletteIsWiredIntoTheTopBar: the launcher, the dialog and the
// fragment it fetches are one feature; a rename in one file silently leaves the
// others pointing at nothing. The old /search page is gone, so nothing may link
// to it.
func TestSearchPaletteIsWiredIntoTheTopBar(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	code, page := f.get("/")
	if code != http.StatusOK {
		t.Fatalf("home = %d", code)
	}
	for _, want := range []string{
		`class="topsearch-box"`,
		`data-palette-open`,
		`data-palette-key`,
		`aria-keyshortcuts="Control+K Meta+K"`,
		`id="search-palette"`,
		`id="search-palette-input"`,
		`hx-get="/-/search/palette"`,
		`id="palette-results"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the shell is missing %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, `href="/search"`) {
		t.Fatalf("the shell still links the removed search page:\n%s", page)
	}
	if code, _ := f.get("/search"); code != http.StatusNotFound {
		t.Fatalf("/search = %d, want the styled 404", code)
	}
}

func TestSearchDoesNotShowPrivateRepositories(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	secret, err := f.srv.Repos.Create("secret", repo.CreateOptions{Owner: f.ownerID, Description: "private work"})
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
	_, cookie := f.browserSession(t, f.ownerID)
	if page := f.palette(t, "plutonium", cookie); !strings.Contains(page, "Plutonium roadmap") {
		t.Fatalf("the owner cannot find the private issue:\n%s", page)
	}

	page := f.palette(t, "plutonium", "")
	if strings.Contains(page, "Plutonium roadmap") {
		t.Fatalf("anonymous search returned a private issue:\n%s", page)
	}
	if !strings.Contains(page, "Nothing matches") {
		t.Fatalf("anonymous search did not report an empty result:\n%s", page)
	}
	if page := f.palette(t, "secret", cookie); !strings.Contains(page, `href="/secret"`) {
		t.Fatalf("the owner cannot find the private repository:\n%s", page)
	}
	if page := f.palette(t, "secret", ""); strings.Contains(page, `href="/secret"`) {
		t.Fatalf("anonymous search returned the private repository:\n%s", page)
	}
}

// palette fetches the command palette's fragment the way HTMX does.
func (f *fixture) palette(t *testing.T, query, cookie string) string {
	t.Helper()
	req, err := http.NewRequest("GET", f.http.URL+"/-/search/palette?q="+url.QueryEscape(query), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("HX-Request", "true")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("palette = %d\n%s", resp.StatusCode, body)
	}
	return string(body)
}

package server_test

// The browser is a complete surface for the two discussion objects: an issue can
// be filed, answered, closed and reopened, and a change can be opened, discussed,
// closed and reopened. Each write goes through the same metadata writer as the
// CLI, so the branch is the only source of truth.

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/metadata"
)

func TestIssueCanBeClosedAndReopenedInTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserPost(t, "/r/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Close me from the web"}, "body": {"body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/r/"+f.repo+"/issues/")
	if id == "" {
		t.Fatalf("no issue id in %q", resp.Header.Get("Location"))
	}

	resp, body = f.browserPost(t, "/r/"+f.repo+"/issues/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"closed"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("close issue: %d\n%s", resp.StatusCode, body)
	}
	_, page := f.browserGet(t, "/r/"+f.repo+"/issues/"+id, cookie)
	if !strings.Contains(page, "Reopen issue") || !strings.Contains(page, `class="state closed"`) {
		t.Fatalf("closed issue does not offer a reopen:\n%s", page)
	}
	// The default list is open issues; the closed one is behind the All filter.
	if _, list := f.browserGet(t, "/r/"+f.repo+"/issues", cookie); strings.Contains(list, "Close me from the web") {
		t.Fatalf("closed issue is still in the open list:\n%s", list)
	}
	if _, list := f.browserGet(t, "/r/"+f.repo+"/issues?state=all", cookie); !strings.Contains(list, "Close me from the web") {
		t.Fatalf("closed issue is missing from the All list:\n%s", list)
	}

	resp, body = f.browserPost(t, "/r/"+f.repo+"/issues/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"open"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("reopen issue: %d\n%s", resp.StatusCode, body)
	}
	if _, page := f.browserGet(t, "/r/"+f.repo+"/issues/"+id, cookie); !strings.Contains(page, "Close issue") {
		t.Fatalf("reopened issue does not offer a close:\n%s", page)
	}
}

func TestChangeCanBeDiscussedAndClosedInTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/r/"+f.repo+"/requests", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Browser change"}, "body": {"please review\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/r/"+f.repo+"/requests/")
	if id == "" {
		t.Fatalf("no change id in %q", resp.Header.Get("Location"))
	}

	resp, body = f.browserPost(t, "/r/"+f.repo+"/requests/"+id+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Looks good from the browser.\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("comment: %d\n%s", resp.StatusCode, body)
	}
	_, page := f.browserGet(t, "/r/"+f.repo+"/requests/"+id, cookie)
	if !strings.Contains(page, "Looks good from the browser.") {
		t.Fatalf("the browser comment is not on the page:\n%s", page)
	}

	resp, body = f.browserPost(t, "/r/"+f.repo+"/requests/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"closed"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("close change: %d\n%s", resp.StatusCode, body)
	}
	if _, list := f.browserGet(t, "/r/"+f.repo+"/requests", cookie); strings.Contains(list, "Browser change") {
		t.Fatalf("closed change is still in the open list:\n%s", list)
	}
	if _, list := f.browserGet(t, "/r/"+f.repo+"/requests?state=all", cookie); !strings.Contains(list, "Browser change") {
		t.Fatalf("closed change is missing from the All list:\n%s", list)
	}
	if _, page := f.browserGet(t, "/r/"+f.repo+"/requests/"+id, cookie); !strings.Contains(page, "Reopen change") {
		t.Fatalf("closed change does not offer a reopen:\n%s", page)
	}

	resp, body = f.browserPost(t, "/r/"+f.repo+"/requests/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"open"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("reopen change: %d\n%s", resp.StatusCode, body)
	}
	if _, page := f.browserGet(t, "/r/"+f.repo+"/requests/"+id, cookie); !strings.Contains(page, "Close change") {
		t.Fatalf("reopened change does not offer a close:\n%s", page)
	}
}

func TestNewIssueAndChangePages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/r/"+f.repo+"/issues/new", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `action="/r/`+f.repo+`/issues"`) || !strings.Contains(body, "Open issue") {
		t.Fatalf("new issue page = %d:\n%s", resp.StatusCode, body)
	}
	// The CSRF token is on the form, not in a popover that has to be opened first.
	if !strings.Contains(body, sess.CSRF) {
		t.Fatal("new issue page has no CSRF token")
	}

	resp, body = f.browserGet(t, "/r/"+f.repo+"/requests/new", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `action="/r/`+f.repo+`/requests"`) ||
		!strings.Contains(body, "feature") || !strings.Contains(body, "Open change request") {
		t.Fatalf("new change page = %d:\n%s", resp.StatusCode, body)
	}

	// The list page links to the pages instead of embedding the forms.
	if _, page := f.browserGet(t, "/r/"+f.repo+"/issues", cookie); !strings.Contains(page, "/issues/new") {
		t.Fatal("issues list does not link to the new issue page")
	}
	if _, page := f.browserGet(t, "/r/"+f.repo+"/requests", cookie); !strings.Contains(page, "/requests/new") {
		t.Fatal("changes list does not link to the new change page")
	}
}

func TestIssueLabelsCanBeSetAndEditedInTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserPost(t, "/r/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Labels from the browser"}, "body": {"body\n"},
		"label": {"bug", "web"}, "labels": {"perf, docs"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/r/"+f.repo+"/issues/")
	if id == "" {
		t.Fatalf("no issue id in %q", resp.Header.Get("Location"))
	}
	iss, err := index.LoadIssue(mustRepo(t, f), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(iss.Labels, ","); got != "bug,docs,perf,web" {
		t.Fatalf("created labels = %q", got)
	}

	// The detail page seeds the token input with the current labels and offers a
	// save form. The browser turns that value into chips.
	_, page := f.browserGet(t, "/r/"+f.repo+"/issues/"+id, cookie)
	for _, want := range []string{`hx-trigger="token-change"`, `value="bug, docs, perf, web"`, `data-label-input`} {
		if !strings.Contains(page, want) {
			t.Fatalf("issue page does not show %q:\n%s", want, page)
		}
	}
	// A new issue page offers the labels already used in the repository.
	if _, page := f.browserGet(t, "/r/"+f.repo+"/issues/new", cookie); !strings.Contains(page, `data-label-option="bug"`) {
		t.Fatalf("new issue page has no existing label picker:\n%s", page)
	}

	resp, body = f.browserPost(t, "/r/"+f.repo+"/issues/"+id+"/labels", cookie, url.Values{
		"csrf": {sess.CSRF}, "label": {"bug"}, "labels": {"ux"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit labels: %d\n%s", resp.StatusCode, body)
	}
	iss, err = index.LoadIssue(mustRepo(t, f), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(iss.Labels, ","); got != "bug,ux" {
		t.Fatalf("edited labels = %q", got)
	}
	_, page = f.browserGet(t, "/r/"+f.repo+"/issues/"+id, cookie)
	if !strings.Contains(page, `value="bug, ux"`) || strings.Contains(page, `value="bug, docs, perf, web"`) {
		t.Fatalf("edited labels are not reflected in the picker:\n%s", page)
	}
}

func TestIssueAssigneesCanBeSetAndEditedInTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	f.addWriter(t) // wilbur: maintain access, so assignable
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserPost(t, "/r/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Assignees from the browser"}, "body": {"body\n"},
		"assignee": {"wilbur"}, "assignees": {"keenan"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/r/"+f.repo+"/issues/")
	if id == "" {
		t.Fatalf("no issue id in %q", resp.Header.Get("Location"))
	}
	iss, err := index.LoadIssue(mustRepo(t, f), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(iss.Assignees, ","); got != "keenan,wilbur" {
		t.Fatalf("created assignees = %q", got)
	}

	_, page := f.browserGet(t, "/r/"+f.repo+"/issues/"+id, cookie)
	for _, want := range []string{`hx-trigger="token-change"`, `value="keenan, wilbur"`, `data-label-item="assignee"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("issue page does not show %q:\n%s", want, page)
		}
	}
	if _, page := f.browserGet(t, "/r/"+f.repo+"/issues/new", cookie); !strings.Contains(page, `data-label-option="wilbur"`) {
		t.Fatalf("new issue page does not offer wilbur as an assignee:\n%s", page)
	}

	resp, body = f.browserPost(t, "/r/"+f.repo+"/issues/"+id+"/assignees", cookie, url.Values{
		"csrf": {sess.CSRF}, "assignee": {"wilbur"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit assignees: %d\n%s", resp.StatusCode, body)
	}
	iss, err = index.LoadIssue(mustRepo(t, f), id)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(iss.Assignees, ","); got != "wilbur" {
		t.Fatalf("edited assignees = %q", got)
	}
	_, page = f.browserGet(t, "/r/"+f.repo+"/issues/"+id, cookie)
	if !strings.Contains(page, `value="wilbur"`) || strings.Contains(page, `value="keenan, wilbur"`) {
		t.Fatalf("edited assignees are not reflected in the picker:\n%s", page)
	}

	// An assignee nobody can resolve is a typo, not a person.
	resp, body = f.browserPost(t, "/r/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Bad assignee"}, "body": {"body\n"},
		"assignee": {"nobody"},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown assignee accepted: %d\n%s", resp.StatusCode, body)
	}
}

func (f *fixture) htmxPost(t *testing.T, path, cookie string, form url.Values) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("POST", f.http.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", cookie)
	req.Header.Set("HX-Request", "true")
	resp, err := noRedirectAuth.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestIssueSidebarFragmentsUpdateWithHtmx(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	f.addWriter(t)
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserPost(t, "/r/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"HTMX issue"}, "body": {"body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/r/"+f.repo+"/issues/")

	// Labels: the response is the fragment, not a page and not a redirect.
	resp, body = f.htmxPost(t, "/r/"+f.repo+"/issues/"+id+"/labels", cookie, url.Values{
		"csrf": {sess.CSRF}, "label": {"bug"}, "labels": {"ux"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("htmx labels: %d\n%s", resp.StatusCode, body)
	}
	if strings.Contains(body, "<!doctype html>") || !strings.Contains(body, `id="issue-labels"`) ||
		!strings.Contains(body, `value="bug, ux"`) {
		t.Fatalf("labels response is not the expected fragment:\n%s", body)
	}

	// State: closing returns the state fragment with the reopen action.
	resp, body = f.htmxPost(t, "/r/"+f.repo+"/issues/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"closed"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="issue-state"`) ||
		!strings.Contains(body, "Reopen issue") {
		t.Fatalf("state response is not the expected fragment (%d):\n%s", resp.StatusCode, body)
	}

	// Assignees: the replacement fragment seeds the token input and keeps the
	// save control.
	resp, body = f.htmxPost(t, "/r/"+f.repo+"/issues/"+id+"/assignees", cookie, url.Values{
		"csrf": {sess.CSRF}, "assignee": {"wilbur"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="issue-assignees"`) ||
		!strings.Contains(body, `value="wilbur"`) || !strings.Contains(body, `hx-trigger="token-change"`) {
		t.Fatalf("assignees response is not the expected fragment (%d):\n%s", resp.StatusCode, body)
	}

	// Comments: the thread fragment includes the new comment and the composer.
	resp, body = f.htmxPost(t, "/r/"+f.repo+"/issues/"+id+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Posted over HTMX.\n"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="issue-thread"`) ||
		!strings.Contains(body, "Posted over HTMX.") {
		t.Fatalf("comment response is not the expected fragment (%d):\n%s", resp.StatusCode, body)
	}
}

func TestRequestSidebarAndDiscussionUpdateWithHtmx(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addWriter(t) // wilbur: maintain, and not the request author
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	ownerSess, ownerCookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/r/"+f.repo+"/requests", ownerCookie, url.Values{
		"csrf": {ownerSess.CSRF}, "title": {"HTMX change"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/r/"+f.repo+"/requests/")

	// A maintainer approves; the sidebar comes back with the approval and progress.
	writerSess, writerCookie := f.browserSession(t, f.writerID)
	resp, body = f.htmxPost(t, "/r/"+f.repo+"/requests/"+id+"/approve", writerCookie, url.Values{
		"csrf": {writerSess.CSRF},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="request-sidebar"`) ||
		!strings.Contains(body, "1 of 1 required approval(s).") {
		t.Fatalf("approval response is not the expected sidebar (%d):\n%s", resp.StatusCode, body)
	}

	// Posting a comment replaces only the discussion fragment.
	resp, body = f.htmxPost(t, "/r/"+f.repo+"/requests/"+id+"/comments", ownerCookie, url.Values{
		"csrf": {ownerSess.CSRF}, "body": {"Review note over HTMX.\n"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="request-discussion"`) ||
		!strings.Contains(body, "Review note over HTMX.") {
		t.Fatalf("discussion response is not the expected fragment (%d):\n%s", resp.StatusCode, body)
	}

	// Closing swaps the sidebar and changes the action to reopen.
	resp, body = f.htmxPost(t, "/r/"+f.repo+"/requests/"+id+"/state", ownerCookie, url.Values{
		"csrf": {ownerSess.CSRF}, "state": {"closed"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="request-sidebar"`) ||
		!strings.Contains(body, "Reopen change") {
		t.Fatalf("state response is not the expected sidebar (%d):\n%s", resp.StatusCode, body)
	}
}

func (f *fixture) htmxGet(t *testing.T, path, cookie string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest("GET", f.http.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("HX-Request", "true")
	resp, err := noRedirectAuth.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestIssueAndChangeListsReturnFragmentsForHtmx(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	files := map[string]string{
		"issues/01M5JR2JK29KKMAA1T9MDNTPD1/issue.md": issueFile("Open thing", "keenan", "open", "2026-10-22T21:00:00Z", []string{"bug"}, "body\n"),
		"issues/01M5JR2JK29KKMAA1T9MDNTPD2/issue.md": issueFile("Closed thing", "keenan", "closed", "2026-10-22T21:00:00Z", []string{"bug"}, "body\n"),
	}
	work := f.issuesRepo(t, files)
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	resp, body := f.htmxGet(t, "/r/"+f.repo+"/issues?state=closed", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="issue-list"`) ||
		strings.Contains(body, "<!doctype html>") {
		t.Fatalf("issues fragment = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "Closed thing") || strings.Contains(body, "Open thing") {
		t.Fatalf("issues fragment did not apply the state filter:\n%s", body)
	}
	if !strings.Contains(body, `hx-target="#issue-list"`) {
		t.Fatal("issues fragment lost its HTMX target")
	}

	resp, body = f.htmxGet(t, "/r/"+f.repo+"/requests?state=all", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="change-list"`) ||
		strings.Contains(body, "<!doctype html>") {
		t.Fatalf("changes fragment = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `hx-target="#change-list"`) {
		t.Fatal("changes fragment lost its HTMX target")
	}
}

func TestLineAnchoredReviewCommentFromTheWeb(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/r/"+f.repo+"/requests", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Line comments"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/r/"+f.repo+"/requests/")

	// The diff offers a per-line comment link on the added line.
	_, page := f.browserGet(t, "/r/"+f.repo+"/requests/"+id, cookie)
	if !strings.Contains(page, "path=readme.md") || !strings.Contains(page, "line=2") {
		t.Fatalf("diff has no line comment link:\n%s", page)
	}

	// Following it opens the composer with the anchor pre-filled.
	_, page = f.browserGet(t, "/r/"+f.repo+"/requests/"+id+"?path=readme.md&line=2&side=new", cookie)
	if !strings.Contains(page, "Commenting on") || !strings.Contains(page, `name="path" value="readme.md"`) ||
		!strings.Contains(page, `name="line" value="2"`) {
		t.Fatalf("anchored composer is not pre-filled:\n%s", page)
	}

	// Posting it through HTMX stores the anchor and returns the discussion.
	resp, body = f.htmxPost(t, "/r/"+f.repo+"/requests/"+id+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"This line needs a second look."},
		"path": {"readme.md"}, "line": {"2"}, "side": {"new"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="request-discussion"`) ||
		!strings.Contains(body, "This line needs a second look.") {
		t.Fatalf("anchored comment response = %d:\n%s", resp.StatusCode, body)
	}
	req, err := metadata.GetRequest(mustRepo(t, f).Git(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Comments) != 1 || req.Comments[0].Anchor == nil {
		t.Fatalf("anchored comment was not stored: %+v", req.Comments)
	}
	a := req.Comments[0].Anchor
	if a.Path != "readme.md" || a.Line != 2 || a.Side != "new" || a.Blob == "" {
		t.Fatalf("anchor = %+v", a)
	}
}

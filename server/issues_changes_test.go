package server_test

// The browser is a complete surface for the two discussion objects: an issue can
// be filed, answered, closed and reopened, and a change can be opened, discussed,
// closed and reopened. Each write goes through the same metadata writer as the
// CLI, so the branch is the only source of truth.

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/index"
	"rodent.software/vole/metadata"
)

func TestIssueCanBeClosedAndReopenedInTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Close me from the web"}, "body": {"body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/issues/")
	if id == "" {
		t.Fatalf("no issue id in %q", resp.Header.Get("Location"))
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"closed"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("close issue: %d\n%s", resp.StatusCode, body)
	}
	_, page := f.browserGet(t, "/"+f.repo+"/issues/"+id, cookie)
	if !strings.Contains(page, "Reopen</button>") || !strings.Contains(page, `class="state closed"`) {
		t.Fatalf("closed issue does not offer a reopen:\n%s", page)
	}
	// The default list is open issues; the closed one is behind the All filter.
	if _, list := f.browserGet(t, "/"+f.repo+"/issues", cookie); strings.Contains(list, "Close me from the web") {
		t.Fatalf("closed issue is still in the open list:\n%s", list)
	}
	if _, list := f.browserGet(t, "/"+f.repo+"/issues?state=all", cookie); !strings.Contains(list, "Close me from the web") {
		t.Fatalf("closed issue is missing from the All list:\n%s", list)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"open"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("reopen issue: %d\n%s", resp.StatusCode, body)
	}
	if _, page := f.browserGet(t, "/"+f.repo+"/issues/"+id, cookie); !strings.Contains(page, "Close</button>") ||
		!strings.Contains(page, `class="danger"`) {
		t.Fatalf("reopened issue does not offer a close:\n%s", page)
	}
}

// The browser could file, triage, discuss and close an issue or a change, but it
// could not correct what one said. The edit controls are the missing half: the
// author and a maintainer may rewrite the title and description in place, and
// nobody else may, on either surface. The standalone edit page stays as the
// no-JavaScript fallback.
func TestIssueAndChangeDetailsCanBeEditedInTheBrowser(t *testing.T) {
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

	// An issue: the page offers Edit, the form carries what the issue says, and
	// saving returns to the issue with the new prose.
	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"First draft"}, "body": {"original body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	issueID := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/issues/")
	if issueID == "" {
		t.Fatalf("no issue id in %q", resp.Header.Get("Location"))
	}
	_, page := f.browserGet(t, "/"+f.repo+"/issues/"+issueID, cookie)
	if !strings.Contains(page, "data-title-edit") || !strings.Contains(page, "data-title-edit-form") ||
		!strings.Contains(page, `data-comment-menu`) || !strings.Contains(page, "Copy text") ||
		!strings.Contains(page, "data-comment-edit") || !strings.Contains(page, `name="field" value="title"`) ||
		!strings.Contains(page, `name="field" value="body"`) || !strings.Contains(page, "data-autosize") {
		t.Fatalf("the issue page offers no in-place title and description controls:\n%s", page)
	}
	resp, form := f.browserGet(t, "/"+f.repo+"/issues/"+issueID+"/edit", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(form, `action="/`+f.repo+`/issues/`+issueID+`/edit"`) ||
		!strings.Contains(form, `value="First draft"`) || !strings.Contains(form, "original body") {
		t.Fatalf("issue edit page = %d:\n%s", resp.StatusCode, form)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+issueID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Corrected issue"}, "body": {"corrected issue body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit issue: %d\n%s", resp.StatusCode, body)
	}
	iss, err := index.LoadIssue(mustRepo(t, f), issueID)
	if err != nil {
		t.Fatal(err)
	}
	if iss.Title != "Corrected issue" || strings.TrimSpace(iss.Description) != "corrected issue body" {
		t.Fatalf("edited issue = %q / %q", iss.Title, iss.Description)
	}
	if _, page := f.browserGet(t, "/"+f.repo+"/issues/"+issueID, cookie); !strings.Contains(page, "Corrected issue") ||
		!strings.Contains(page, "corrected issue body") {
		t.Fatalf("the issue page does not show the edit:\n%s", page)
	}

	// The title pencil posts only the title. Its response is the heading, not the
	// description, so a description draft is left alone.
	resp, body = f.htmxPost(t, "/"+f.repo+"/issues/"+issueID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "field": {"title"}, "title": {"In-place issue"},
	})
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "<!doctype html>") ||
		!strings.Contains(body, `id="issue-head"`) || !strings.Contains(body, "In-place issue") ||
		strings.Contains(body, `id="issue-description"`) {
		t.Fatalf("issue inline title edit = %d:\n%s", resp.StatusCode, body)
	}
	if iss, err = index.LoadIssue(mustRepo(t, f), issueID); err != nil ||
		iss.Title != "In-place issue" || strings.TrimSpace(iss.Description) != "corrected issue body" {
		t.Fatalf("inline issue title edit = %+v, %v", iss, err)
	}

	// The description menu posts only the description, and comes back as the
	// description card with the title untouched.
	resp, body = f.htmxPost(t, "/"+f.repo+"/issues/"+issueID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "field": {"body"}, "body": {"in-place issue body\n"},
	})
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "<!doctype html>") ||
		!strings.Contains(body, `id="issue-description"`) || !strings.Contains(body, "in-place issue body") ||
		strings.Contains(body, `id="issue-head"`) {
		t.Fatalf("issue inline description edit = %d:\n%s", resp.StatusCode, body)
	}
	if iss, err = index.LoadIssue(mustRepo(t, f), issueID); err != nil ||
		iss.Title != "In-place issue" || strings.TrimSpace(iss.Description) != "in-place issue body" {
		t.Fatalf("inline issue description edit = %+v, %v", iss, err)
	}

	// A refused title keeps the title form open with what was typed; the
	// description card is not part of the response.
	resp, body = f.htmxPost(t, "/"+f.repo+"/issues/"+issueID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "field": {"title"}, "title": {""},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "an issue needs a title") ||
		!strings.Contains(body, `data-title-edit-form`) || !strings.Contains(body, `autofocus`) ||
		strings.Contains(body, `id="issue-description"`) {
		t.Fatalf("refused inline issue title edit = %d:\n%s", resp.StatusCode, body)
	}

	// A change: same controls, and the same writer.
	resp, body = f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"First change draft"}, "body": {"original change body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	changeID := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")
	if changeID == "" {
		t.Fatalf("no change id in %q", resp.Header.Get("Location"))
	}
	_, page = f.browserGet(t, "/"+f.repo+"/changes/"+changeID, cookie)
	if !strings.Contains(page, "data-title-edit") || !strings.Contains(page, "data-title-edit-form") ||
		!strings.Contains(page, `data-comment-menu`) || !strings.Contains(page, "Copy text") ||
		!strings.Contains(page, "data-comment-edit") || !strings.Contains(page, `name="field" value="title"`) ||
		!strings.Contains(page, `name="field" value="body"`) || !strings.Contains(page, "data-autosize") {
		t.Fatalf("the change page offers no in-place title and description controls:\n%s", page)
	}
	// The Files tab reuses the change head but has no description form there, so
	// its title pencil must keep the ordinary link to the standalone page.
	if _, files := f.browserGet(t, "/"+f.repo+"/changes/"+changeID+"/files", cookie); !strings.Contains(files, "/changes/"+changeID+"/edit") ||
		strings.Contains(files, "data-title-edit") {
		t.Fatalf("the Files tab does not link to the edit page:\n%s", files)
	}
	resp, form = f.browserGet(t, "/"+f.repo+"/changes/"+changeID+"/edit", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(form, `action="/`+f.repo+`/changes/`+changeID+`/edit"`) ||
		!strings.Contains(form, `value="First change draft"`) || !strings.Contains(form, "original change body") {
		t.Fatalf("change edit page = %d:\n%s", resp.StatusCode, form)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+changeID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Corrected change"}, "body": {"corrected change body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("edit change: %d\n%s", resp.StatusCode, body)
	}
	req, err := metadata.GetRequest(mustRepo(t, f).Git(), changeID)
	if err != nil {
		t.Fatal(err)
	}
	if req.Title != "Corrected change" || strings.TrimSpace(req.Description) != "corrected change body" {
		t.Fatalf("edited change = %q / %q", req.Title, req.Description)
	}
	if _, page := f.browserGet(t, "/"+f.repo+"/changes/"+changeID, cookie); !strings.Contains(page, "Corrected change") ||
		!strings.Contains(page, "corrected change body") {
		t.Fatalf("the change page does not show the edit:\n%s", page)
	}

	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+changeID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "field": {"title"}, "title": {"In-place change"},
	})
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "<!doctype html>") ||
		!strings.Contains(body, `id="request-head"`) || !strings.Contains(body, "In-place change") ||
		strings.Contains(body, `id="request-description"`) || strings.Contains(body, `id="request-alert"`) {
		t.Fatalf("change inline title edit = %d:\n%s", resp.StatusCode, body)
	}
	if req, err = metadata.GetRequest(mustRepo(t, f).Git(), changeID); err != nil ||
		req.Title != "In-place change" || strings.TrimSpace(req.Description) != "corrected change body" {
		t.Fatalf("inline change title edit = %+v, %v", req, err)
	}
	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+changeID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "field": {"body"}, "body": {"in-place change body\n"},
	})
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "<!doctype html>") ||
		!strings.Contains(body, `id="request-description"`) || !strings.Contains(body, "in-place change body") ||
		strings.Contains(body, `id="request-head"`) {
		t.Fatalf("change inline description edit = %d:\n%s", resp.StatusCode, body)
	}
	if req, err = metadata.GetRequest(mustRepo(t, f).Git(), changeID); err != nil ||
		req.Title != "In-place change" || strings.TrimSpace(req.Description) != "in-place change body" {
		t.Fatalf("inline change description edit = %+v, %v", req, err)
	}
	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+changeID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "field": {"title"}, "title": {""},
	})
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "<!doctype html>") ||
		!strings.Contains(body, "a change needs a title") || !strings.Contains(body, `data-title-edit-form`) ||
		!strings.Contains(body, `autofocus`) || strings.Contains(body, `id="request-description"`) {
		t.Fatalf("refused inline change title edit = %d:\n%s", resp.StatusCode, body)
	}

	// Somebody who is neither the author nor a maintainer may open neither form
	// and may not post either edit.
	pub, _ := keypair(t, filepath.Join(f.cfg.DataDir, "id_stranger"))
	stranger, err := f.srv.Identity.Create("stranger", pub, "test")
	if err != nil {
		t.Fatal(err)
	}
	strangerSess, strangerCookie := f.browserSession(t, stranger.Name)
	for _, path := range []string{
		"/" + f.repo + "/issues/" + issueID + "/edit",
		"/" + f.repo + "/changes/" + changeID + "/edit",
	} {
		if resp, _ := f.browserGet(t, path, strangerCookie); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("stranger got %d from %s, want 403", resp.StatusCode, path)
		}
	}
	for _, path := range []string{
		"/" + f.repo + "/issues/" + issueID + "/edit",
		"/" + f.repo + "/changes/" + changeID + "/edit",
	} {
		resp, _ := f.browserPost(t, path, strangerCookie, url.Values{
			"csrf": {strangerSess.CSRF}, "title": {"Not mine"}, "body": {"not mine\n"},
		})
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("stranger's edit of %s = %d, want 403", path, resp.StatusCode)
		}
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
	resp, body := f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Browser change"}, "body": {"please review\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")
	if id == "" {
		t.Fatalf("no change id in %q", resp.Header.Get("Location"))
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Looks good from the browser.\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("comment: %d\n%s", resp.StatusCode, body)
	}
	_, page := f.browserGet(t, "/"+f.repo+"/changes/"+id, cookie)
	if !strings.Contains(page, "Looks good from the browser.") {
		t.Fatalf("the browser comment is not on the page:\n%s", page)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"closed"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("close change: %d\n%s", resp.StatusCode, body)
	}
	if _, list := f.browserGet(t, "/"+f.repo+"/changes", cookie); strings.Contains(list, "Browser change") {
		t.Fatalf("closed change is still in the open list:\n%s", list)
	}
	if _, list := f.browserGet(t, "/"+f.repo+"/changes?state=all", cookie); !strings.Contains(list, "Browser change") {
		t.Fatalf("closed change is missing from the All list:\n%s", list)
	}
	if _, page := f.browserGet(t, "/"+f.repo+"/changes/"+id, cookie); !strings.Contains(page, "Reopen</button>") {
		t.Fatalf("closed change does not offer a reopen:\n%s", page)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"open"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("reopen change: %d\n%s", resp.StatusCode, body)
	}
	if _, page := f.browserGet(t, "/"+f.repo+"/changes/"+id, cookie); !strings.Contains(page, "Close</button>") ||
		!strings.Contains(page, `class="danger"`) {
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

	resp, body := f.browserGet(t, "/"+f.repo+"/issues/new", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `action="/`+f.repo+`/issues"`) || !strings.Contains(body, "Open issue") {
		t.Fatalf("new issue page = %d:\n%s", resp.StatusCode, body)
	}
	// The CSRF token is on the form, not in a popover that has to be opened first.
	if !strings.Contains(body, sess.CSRF) {
		t.Fatal("new issue page has no CSRF token")
	}
	// The long-form editor is the last field, after the short metadata inputs.
	labelsAt := strings.Index(body, `data-label-item="label"`)
	assigneesAt := strings.Index(body, `data-label-item="assignee"`)
	issueEditorAt := strings.Index(body, `data-md-editor`)
	issueSubmitAt := strings.Index(body, "Open issue")
	if labelsAt < 0 || assigneesAt < 0 || issueEditorAt < 0 ||
		(labelsAt >= assigneesAt || assigneesAt >= issueEditorAt || issueEditorAt >= issueSubmitAt) {
		t.Fatalf("new issue fields are out of order: labels=%d assignees=%d editor=%d submit=%d\n%s",
			labelsAt, assigneesAt, issueEditorAt, issueSubmitAt, body)
	}

	resp, body = f.browserGet(t, "/"+f.repo+"/changes/new", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `action="/`+f.repo+`/changes"`) ||
		!strings.Contains(body, "feature") || !strings.Contains(body, "Open change") {
		t.Fatalf("new change page = %d:\n%s", resp.StatusCode, body)
	}
	closesAt := strings.Index(body, `name="closes"`)
	requestEditorAt := strings.Index(body, `data-md-editor`)
	requestSubmitAt := strings.Index(body, "Open change")
	if closesAt < 0 || requestEditorAt < 0 ||
		(closesAt >= requestEditorAt || requestEditorAt >= requestSubmitAt) {
		t.Fatalf("new change fields are out of order: closes=%d editor=%d submit=%d\n%s",
			closesAt, requestEditorAt, requestSubmitAt, body)
	}

	// The list page links to the pages instead of embedding the forms.
	if _, page := f.browserGet(t, "/"+f.repo+"/issues", cookie); !strings.Contains(page, "/issues/new") {
		t.Fatal("issues list does not link to the new issue page")
	}
	if _, page := f.browserGet(t, "/"+f.repo+"/changes", cookie); !strings.Contains(page, "/changes/new") {
		t.Fatal("changes list does not link to the new change page")
	}
}

func TestIssueLabelsCanBeSetAndEditedInTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Labels from the browser"}, "body": {"body\n"},
		"label": {"bug", "web", "perf", "docs"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/issues/")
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
	_, page := f.browserGet(t, "/"+f.repo+"/issues/"+id, cookie)
	for _, want := range []string{`hx-trigger="token-change"`, `value="bug, docs, perf, web"`, `data-label-input`} {
		if !strings.Contains(page, want) {
			t.Fatalf("issue page does not show %q:\n%s", want, page)
		}
	}
	// A new issue page offers the labels already used in the repository.
	if _, page := f.browserGet(t, "/"+f.repo+"/issues/new", cookie); !strings.Contains(page, `data-label-option="bug"`) {
		t.Fatalf("new issue page has no existing label picker:\n%s", page)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+id+"/labels", cookie, url.Values{
		"csrf": {sess.CSRF}, "label": {"bug", "ux"},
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
	_, page = f.browserGet(t, "/"+f.repo+"/issues/"+id, cookie)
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

	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Assignees from the browser"}, "body": {"body\n"},
		"assignee": {"wilbur", "keenan"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/issues/")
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

	_, page := f.browserGet(t, "/"+f.repo+"/issues/"+id, cookie)
	for _, want := range []string{`hx-trigger="token-change"`, `value="keenan, wilbur"`, `data-label-item="assignee"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("issue page does not show %q:\n%s", want, page)
		}
	}
	if _, page := f.browserGet(t, "/"+f.repo+"/issues/new", cookie); !strings.Contains(page, `data-label-option="wilbur"`) {
		t.Fatalf("new issue page does not offer wilbur as an assignee:\n%s", page)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+id+"/assignees", cookie, url.Values{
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
	_, page = f.browserGet(t, "/"+f.repo+"/issues/"+id, cookie)
	if !strings.Contains(page, `value="wilbur"`) || strings.Contains(page, `value="keenan, wilbur"`) {
		t.Fatalf("edited assignees are not reflected in the picker:\n%s", page)
	}

	// An assignee nobody can resolve is a typo, not a person.
	resp, body = f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Bad assignee"}, "body": {"body\n"},
		"assignee": {"nobody"},
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown assignee accepted: %d\n%s", resp.StatusCode, body)
	}
}

func TestChangeLinksIssuesFromTheIssuesSection(t *testing.T) {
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
	createIssue := func(title string) string {
		t.Helper()
		resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
			"csrf": {sess.CSRF}, "title": {title}, "body": {"body\n"},
		})
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("create issue %q: %d\n%s", title, resp.StatusCode, body)
		}
		id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/issues/")
		if id == "" {
			t.Fatalf("no issue id in %q", resp.Header.Get("Location"))
		}
		return id
	}
	first := createIssue("First linked issue")
	second := createIssue("Second linked issue")

	resp, body := f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Linked issues"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"}, "closes": {first},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")
	if id == "" {
		t.Fatalf("no change id in %q", resp.Header.Get("Location"))
	}

	// The Issues section uses the overview's issue rows and offers the link
	// controls instead of the old one-line "Closes ... when merged".
	_, page := f.browserGet(t, "/"+f.repo+"/changes/"+id, cookie)
	for _, want := range []string{
		`id="request-issues"`, "First linked issue", `value="` + first + `"`,
		`value="remove"`, `request-unlink`, `class="request-issue-search"`,
		`hx-get="/` + f.repo + `/changes/` + id + `/live"`,
		`hx-trigger="every 20s, vole-refresh from:body"`, `hx-swap="none"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the request page is missing %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "when merged.") {
		t.Fatalf("the old closes line is still on the page:\n%s", page)
	}
	if strings.Contains(page, "document.activeElement") {
		t.Fatalf("the poll still guards on focus instead of updating only data regions:\n%s", page)
	}

	// The search box filters by title, `#number` and ULID prefix. A match is a
	// button that posts the link, and the Issues section comes back in place.
	m := mustRepo(t, f)
	nums, err := metadata.LoadNumbers(m.Git(), metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	number, ok := nums.Of(second)
	if !ok {
		t.Fatalf("the second issue has no number")
	}
	for _, query := range []string{"Second", "#" + strconv.Itoa(number), second[:8]} {
		resp, results := f.htmxGet(t, "/"+f.repo+"/changes/"+id+"/issues/search?q="+url.QueryEscape(query), cookie)
		if resp.StatusCode != http.StatusOK || !strings.Contains(results, "Second linked issue") ||
			!strings.Contains(results, `value="`+second+`"`) || !strings.Contains(results, `value="add"`) ||
			!strings.Contains(results, `hx-target="#request-issues"`) ||
			!strings.Contains(results, `request-issue-popover`) {
			t.Fatalf("search %q is not the expected result (%d):\n%s", query, resp.StatusCode, results)
		}
	}
	// An issue already linked is not offered, so a shared title cannot hide the
	// rows that are still available.
	resp, results := f.htmxGet(t, "/"+f.repo+"/changes/"+id+"/issues/search?q=First", cookie)
	if resp.StatusCode != http.StatusOK || strings.Contains(results, "First linked issue") ||
		!strings.Contains(results, "No issues match") {
		t.Fatalf("a linked issue is still in the search results (%d):\n%s", resp.StatusCode, results)
	}
	// Clearing the field removes the popover rather than leaving a blank panel.
	resp, results = f.htmxGet(t, "/"+f.repo+"/changes/"+id+"/issues/search?q=", cookie)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(results) != "" {
		t.Fatalf("an empty search left a panel (%d):\n%s", resp.StatusCode, results)
	}

	// Clicking a result posts its id, and the section comes back with both links.
	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+id+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "action": {"add"}, "issue": {second},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="request-issues"`) ||
		!strings.Contains(body, "Second linked issue") || !strings.Contains(body, "First linked issue") {
		t.Fatalf("add issue response is not the expected section (%d):\n%s", resp.StatusCode, body)
	}
	if got, err := metadata.GetRequest(m.Git(), id); err != nil || len(got.Closes) != 2 {
		t.Fatalf("linked issues = %v, %v; want both", got, err)
	}

	// Removing a link is the same write, and the row disappears.
	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+id+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "action": {"remove"}, "issue": {first},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="request-issues"`) ||
		strings.Contains(body, "First linked issue") || !strings.Contains(body, "Second linked issue") {
		t.Fatalf("remove issue response is not the expected section (%d):\n%s", resp.StatusCode, body)
	}
	got, err := metadata.GetRequest(m.Git(), id)
	if err != nil || len(got.Closes) != 1 || got.Closes[0] != second {
		t.Fatalf("linked issues = %v, %v; want only %s", got, err, second)
	}

	// A duplicate says so beside the control instead of rewriting the list.
	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+id+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "action": {"add"}, "issue": {second},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "already linked") {
		t.Fatalf("duplicate link response (%d):\n%s", resp.StatusCode, body)
	}

	// A closed request keeps its record but offers no edits, and the writer
	// refuses one posted anyway.
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/state", cookie, url.Values{
		"csrf": {sess.CSRF}, "state": {"closed"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("close change: %d\n%s", resp.StatusCode, body)
	}
	_, page = f.browserGet(t, "/"+f.repo+"/changes/"+id, cookie)
	if !strings.Contains(page, "Second linked issue") || strings.Contains(page, `request-unlink`) ||
		strings.Contains(page, `class="request-issue-search"`) {
		t.Fatalf("a closed request does not show the right Issues section:\n%s", page)
	}
	resp, _ = f.htmxPost(t, "/"+f.repo+"/changes/"+id+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "action": {"remove"}, "issue": {second},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a closed request changed its issues: status=%d", resp.StatusCode)
	}
}

func TestRepositoryCanRequireALinkedIssueForNewChanges(t *testing.T) {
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

	m := mustRepo(t, f)
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	a.RequireLinkedIssue = true
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserGet(t, "/"+f.repo+"/changes/new", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "requires a linked issue") ||
		!strings.Contains(body, "required") {
		t.Fatalf("new change page does not explain the rule (%d):\n%s", resp.StatusCode, body)
	}
	noteAt := strings.Index(body, "This repository requires a linked issue")
	editorAt := strings.Index(body, `data-md-editor`)
	if noteAt < 0 || editorAt < 0 || noteAt > editorAt {
		t.Fatalf("linked-issue note is below the editor: note=%d editor=%d\n%s", noteAt, editorAt, body)
	}

	form := url.Values{
		"csrf": {sess.CSRF}, "title": {"Unlinked change"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes", cookie, form)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "requires at least one linked issue") {
		t.Fatalf("an unlinked change was accepted (%d):\n%s", resp.StatusCode, body)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"The linked issue"}, "body": {"body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	issueID := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/issues/")
	if issueID == "" {
		t.Fatalf("no issue id in %q", resp.Header.Get("Location"))
	}

	form.Set("title", "Linked change")
	form.Set("closes", issueID)
	resp, body = f.browserPost(t, "/"+f.repo+"/changes", cookie, form)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("a linked change was rejected (%d):\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")
	got, err := metadata.GetRequest(m.Git(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Closes) != 1 || got.Closes[0] != issueID {
		t.Fatalf("linked issues = %v, want %s", got.Closes, issueID)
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

	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"HTMX issue"}, "body": {"body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/issues/")

	// Labels: the response is the fragment, not a page and not a redirect.
	resp, body = f.htmxPost(t, "/"+f.repo+"/issues/"+id+"/labels", cookie, url.Values{
		"csrf": {sess.CSRF}, "label": {"bug", "ux"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("htmx labels: %d\n%s", resp.StatusCode, body)
	}
	if strings.Contains(body, "<!doctype html>") || !strings.Contains(body, `id="issue-labels"`) ||
		!strings.Contains(body, `value="bug, ux"`) {
		t.Fatalf("labels response is not the expected fragment:\n%s", body)
	}

	// Assignees: the replacement fragment seeds the token input and keeps the
	// token-change trigger.
	resp, body = f.htmxPost(t, "/"+f.repo+"/issues/"+id+"/assignees", cookie, url.Values{
		"csrf": {sess.CSRF}, "assignee": {"wilbur"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="issue-assignees"`) ||
		!strings.Contains(body, `value="wilbur"`) || !strings.Contains(body, `hx-trigger="token-change"`) {
		t.Fatalf("assignees response is not the expected fragment (%d):\n%s", resp.StatusCode, body)
	}

	// Comments: the thread fragment includes the new comment and the composer.
	resp, body = f.htmxPost(t, "/"+f.repo+"/issues/"+id+"/comments", cookie, url.Values{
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
	resp, body := f.browserPost(t, "/"+f.repo+"/changes", ownerCookie, url.Values{
		"csrf": {ownerSess.CSRF}, "title": {"HTMX change"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")

	// A maintainer approves; the data-only regions and the action buttons come
	// back as out-of-band updates, so the Issues section and any open search are
	// left alone.
	writerSess, writerCookie := f.browserSession(t, f.writerID)
	request, err := metadata.GetRequest(mustRepo(t, f).Git(), id)
	if err != nil {
		t.Fatal(err)
	}
	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+id+"/approve", writerCookie, url.Values{
		"csrf": {writerSess.CSRF}, "base": {request.Base}, "head": {request.Head},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `hx-swap-oob="outerHTML"`) ||
		!strings.Contains(body, `id="request-approvals"`) || !strings.Contains(body, "1 of 1 required approval.") ||
		!strings.Contains(body, `id="request-actions"`) || !strings.Contains(body, `id="request-review-status"`) {
		t.Fatalf("approval response is not the expected live update (%d):\n%s", resp.StatusCode, body)
	}
	for _, unwanted := range []string{`id="request-issues"`, `id="request-target"`, `request-issue-search`} {
		if strings.Contains(body, unwanted) {
			t.Fatalf("approval response reset unrelated state %q:\n%s", unwanted, body)
		}
	}

	// The page's poll returns only out-of-band data regions. It has no sidebar
	// wrapper and no form, so it cannot close a search or replace a picker.
	resp, body = f.htmxGet(t, "/"+f.repo+"/changes/"+id+"/live", writerCookie)
	if resp.StatusCode != http.StatusOK || strings.Contains(body, "<!doctype html>") ||
		strings.Contains(body, "<form") || strings.Contains(body, `id="request-aside"`) ||
		strings.Contains(body, `id="request-sidebar"`) || strings.Contains(body, `request-issues`) {
		t.Fatalf("live poll is not the expected data-only fragment (%d):\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{
		`hx-swap-oob="outerHTML"`, `id="request-review-status"`, `id="request-changes"`,
		`id="request-approvals"`, `id="request-checks"`, `id="request-combined"`,
		`id="request-merge-note"`, "Merges into main cleanly", "1 of 1 required approval.",
		`class="help"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("live poll is missing %q (%d):\n%s", want, resp.StatusCode, body)
		}
	}

	// Posting a comment replaces only the discussion fragment.
	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+id+"/comments", ownerCookie, url.Values{
		"csrf": {ownerSess.CSRF}, "body": {"Review note over HTMX.\n"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="request-discussion"`) ||
		!strings.Contains(body, "Review note over HTMX.") {
		t.Fatalf("discussion response is not the expected fragment (%d):\n%s", resp.StatusCode, body)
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

	resp, body := f.htmxGet(t, "/"+f.repo+"/issues?state=closed", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="issue-list"`) ||
		strings.Contains(body, "<!doctype html>") {
		t.Fatalf("issues fragment = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "Closed thing") || strings.Contains(body, "Open thing") {
		t.Fatalf("issues fragment did not apply the state filter:\n%s", body)
	}
	// The list uses the same status shape as the change list, not the state pill
	// the page headers still use.
	if !strings.Contains(body, `class="row-status closed"`) || strings.Contains(body, `class="state closed"`) {
		t.Fatalf("the closed issue does not use the list status style:\n%s", body)
	}
	if !strings.Contains(body, `hx-target="#issue-list"`) {
		t.Fatal("issues fragment lost its HTMX target")
	}

	resp, body = f.htmxGet(t, "/"+f.repo+"/changes?state=all", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="change-list"`) ||
		strings.Contains(body, "<!doctype html>") {
		t.Fatalf("changes fragment = %d:\n%s", resp.StatusCode, body)
	}
	if !strings.Contains(body, `hx-target="#change-list"`) {
		t.Fatal("changes fragment lost its HTMX target")
	}
}

// TestRequestFilesListsEveryChangedFile: the changed-file tree and the count come
// from the change's inventory, so a file larger than a page can render does not
// hide the files named after it. The patch the tab shows is still one file's.
func TestRequestFilesListsEveryChangedFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	// a-big.txt sorts first and is larger than the 512 KiB that used to bound the
	// patch the tree was parsed from, so the files after it were never listed.
	files := map[string]string{"a-big.txt": strings.Repeat("x", 600<<10) + "\n"}
	for _, name := range []string{"b.txt", "docs/c.txt", "z.txt"} {
		files[name] = name + "\n"
	}
	feature, _ := f.cloneWithChange(t, files, "a big change")
	// A deletion rides along: it has one path and no new one, which is the shape
	// that used to make the page fail when it was opened.
	if _, errs, err := runGit(t, feature, "rm", "-q", "readme.md"); err != nil {
		t.Fatalf("rm: %s", errs)
	}
	if _, errs, err := runGit(t, feature, "commit", "-qm", "drop the readme"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Every file"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")

	filesURL := "/" + f.repo + "/changes/" + id + "/files"
	_, page := f.browserGet(t, filesURL, cookie)
	if !strings.Contains(page, "5 changed") {
		t.Errorf("the tree does not count every file:\n%.2000s", page)
	}
	for _, name := range []string{"a-big.txt", "b.txt", "docs/c.txt", "readme.md", "z.txt"} {
		if !strings.Contains(page, filesURL+"/"+name) {
			t.Errorf("the tree is missing %s:\n%.2000s", name, page)
		}
	}
	// The open file is one file's patch, and it is whole.
	_, page = f.browserGet(t, filesURL+"/z.txt", cookie)
	if !strings.Contains(page, `<span class="path">z.txt</span>`) ||
		!strings.Contains(page, `data-highlight-side="new">z.txt<`) {
		t.Fatalf("the selected file has no patch:\n%.2000s", page)
	}
	// The deletion opens too: one path, no new one, and its removed lines.
	resp, page = f.browserGet(t, filesURL+"/readme.md", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("deleted file = %d:\n%.2000s", resp.StatusCode, page)
	}
	if !strings.Contains(page, `data-highlight-side="old">v1<`) {
		t.Fatalf("the deleted file has no patch:\n%.2000s", page)
	}
}

// TestRequestCommitsTabPaginatesTheBranch: the Commits tab lists every commit a
// change carries in review order, one page at a time. A branch longer than a
// page keeps its tail instead of being cut at a fixed count, and a page step
// returns the list fragment rather than reloading the review.
func TestRequestCommitsTabPaginatesTheBranch(t *testing.T) {
	t.Parallel()
	// The handler's requestCommitPageSize; a test in this package cannot see it,
	// and the branch is built to cross one page and then some.
	const commitPageSize = 50
	f := newFixture(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v0\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, head := f.cloneWithChange(t, map[string]string{"readme.md": "v1\n"}, "commit 1")
	commits := []string{head}
	for i := 2; i <= 55; i++ {
		if err := os.WriteFile(filepath.Join(feature, "readme.md"), []byte("v"+strconv.Itoa(i)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, errs, err := runGit(t, feature, "add", "-A"); err != nil {
			t.Fatalf("add commit %d: %v: %s", i, err, errs)
		}
		if _, errs, err := runGit(t, feature, "commit", "-qm", "commit "+strconv.Itoa(i)); err != nil {
			t.Fatalf("commit %d: %v: %s", i, err, errs)
		}
		out, _, _ := runGit(t, feature, "rev-parse", "HEAD")
		commits = append(commits, strings.TrimSpace(out))
	}
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"The whole branch"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")
	commitsURL := "/" + f.repo + "/changes/" + id + "/commits"

	// The conversation page carries the tab, so a reviewer can find the list.
	_, page := f.browserGet(t, "/"+f.repo+"/changes/"+id, cookie)
	if !strings.Contains(page, `href="`+commitsURL+`"`) {
		t.Fatalf("the request tabs do not link to the commits tab:\n%s", page)
	}

	// Page one is the first 50 commits, oldest first, with links to each commit.
	resp, page = f.browserGet(t, commitsURL, cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("commits tab = %d\n%s", resp.StatusCode, page)
	}
	if got := strings.Count(page, `<td class="sha"><a href="/`+f.repo+`/commit/`); got != commitPageSize {
		t.Fatalf("page one lists %d commits, want %d:\n%.3000s", got, commitPageSize, page)
	}
	for _, sha := range []string{commits[0], commits[commitPageSize-1]} {
		if !strings.Contains(page, "/"+f.repo+"/commit/"+sha) {
			t.Errorf("page one is missing commit %s", sha)
		}
	}
	if strings.Contains(page, "/"+f.repo+"/commit/"+commits[commitPageSize]) {
		t.Errorf("page one includes commit %s, which belongs on page two", commits[commitPageSize])
	}
	if i, j := strings.Index(page, commits[0]), strings.Index(page, commits[commitPageSize-1]); i < 0 || j < 0 || i > j {
		t.Errorf("page one is not oldest first")
	}
	if !strings.Contains(page, "page 1 of 2") || !strings.Contains(page, "of 55") {
		t.Errorf("page one has no pager for the whole branch:\n%.3000s", page)
	}

	// Page two is the tail, not a truncation: the last commit is still reachable.
	resp, page = f.browserGet(t, commitsURL+"?page=2", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("commits page two = %d\n%s", resp.StatusCode, page)
	}
	if got := strings.Count(page, `<td class="sha"><a href="/`+f.repo+`/commit/`); got != 5 {
		t.Fatalf("page two lists %d commits, want 5:\n%.3000s", got, page)
	}
	if !strings.Contains(page, "/"+f.repo+"/commit/"+commits[54]) {
		t.Errorf("page two is missing the last commit %s", commits[54])
	}
	if !strings.Contains(page, "page 2 of 2") {
		t.Errorf("page two has no pager:\n%.3000s", page)
	}
	if strings.Contains(page, "/"+f.repo+"/commit/"+commits[49]) {
		t.Errorf("page two repeats commit %s from page one", commits[49])
	}

	// A page step swaps the list only, so the review around it stays put.
	resp, piece := f.htmxGet(t, commitsURL+"?page=2", cookie)
	if resp.StatusCode != http.StatusOK || strings.Contains(piece, "<!doctype html>") ||
		!strings.Contains(piece, `id="request-commits"`) || !strings.Contains(piece, `hx-target="#request-commits"`) {
		t.Fatalf("commits fragment = %d:\n%s", resp.StatusCode, piece)
	}
	if !strings.Contains(piece, "/"+f.repo+"/commit/"+commits[54]) {
		t.Errorf("the fragment is missing the last commit")
	}

	// Once landed, the range still names the commits the request carried rather
	// than emptying out against the branch that now contains them.
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/merge", cookie,
		url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("merge: %d\n%s", resp.StatusCode, body)
	}
	resp, page = f.browserGet(t, commitsURL, cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "of 55") ||
		!strings.Contains(page, "/"+f.repo+"/commit/"+commits[0]) {
		t.Fatalf("a landed change lost its commits: %d\n%.3000s", resp.StatusCode, page)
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
	resp, body := f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Line comments"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")

	// The Files tab brings the changed file and its per-line comment button.
	filesURL := "/" + f.repo + "/changes/" + id + "/files"
	_, page := f.browserGet(t, filesURL, cookie)
	if !strings.Contains(page, `id="review-tree"`) || !strings.Contains(page, `data-status="M"`) ||
		!strings.Contains(page, filesURL+"/readme.md") {
		t.Fatalf("files tab has no changed-file tree:\n%s", page)
	}
	if !strings.Contains(page, "path=readme.md") || !strings.Contains(page, "line=2") ||
		!strings.Contains(page, "/comment-form?path=readme.md") {
		t.Fatalf("diff has no line comment control:\n%s", page)
	}

	// A tree click returns only the review pane.
	resp, piece := f.htmxGet(t, filesURL+"/readme.md", cookie)
	if resp.StatusCode != http.StatusOK || strings.Contains(piece, "<!doctype html>") ||
		!strings.Contains(piece, `id="review-main"`) || !strings.Contains(piece, "readme.md") {
		t.Fatalf("review fragment = %d:\n%s", resp.StatusCode, piece)
	}

	// HTMX inserts the composer under the line, with the anchor already filled in.
	resp, form := f.htmxGet(t, "/"+f.repo+"/changes/"+id+"/comment-form?path=readme.md&line=2&side=new", cookie)
	if resp.StatusCode != http.StatusOK || strings.Contains(form, "<!doctype html>") ||
		!strings.Contains(form, `class="inline-comment"`) ||
		!strings.Contains(form, `name="path" value="readme.md"`) ||
		!strings.Contains(form, `name="line" value="2"`) ||
		!strings.Contains(form, `enctype="multipart/form-data"`) ||
		!strings.Contains(form, `data-md-editor`) ||
		!strings.Contains(form, `name="attachments"`) ||
		!strings.Contains(form, "data-inline-comment-cancel") {
		t.Fatalf("inline composer = %d:\n%s", resp.StatusCode, form)
	}

	// The old full-page fallback still opens the composer with the anchor filled in.
	_, page = f.browserGet(t, "/"+f.repo+"/changes/"+id+"?path=readme.md&line=2&side=new", cookie)
	if !strings.Contains(page, "Commenting on") || !strings.Contains(page, `name="path" value="readme.md"`) ||
		!strings.Contains(page, `name="line" value="2"`) {
		t.Fatalf("anchored composer is not pre-filled:\n%s", page)
	}

	// A rejected anchored comment re-renders the discussion with the anchor still
	// chosen, so the reader keeps the line they picked instead of being sent back to
	// the Files tab to choose it again.
	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+id+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {""},
		"path": {"readme.md"}, "line": {"2"}, "side": {"new"},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "Commenting on") ||
		!strings.Contains(body, `name="line" value="2"`) ||
		!strings.Contains(body, "a comment needs a body") {
		t.Fatalf("rejected anchored comment = %d:\n%s", resp.StatusCode, body)
	}

	// Posting it through HTMX stores the anchor and returns the discussion.
	resp, body = f.htmxPost(t, "/"+f.repo+"/changes/"+id+"/comments", cookie, url.Values{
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

	// The Files full page puts the comment beneath the line it belongs to.
	_, page = f.browserGet(t, filesURL+"/readme.md", cookie)
	if !strings.Contains(page, `id="inline-c-`+req.Comments[0].ID+`"`) ||
		!strings.Contains(page, "This line needs a second look.") {
		t.Fatalf("anchored comment is not rendered inline:\n%s", page)
	}

	// A normal form post from the Files tab returns to that file's line note.
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+id+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Another line note."},
		"path": {"readme.md"}, "line": {"2"}, "side": {"new"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("inline comment post = %d:\n%s", resp.StatusCode, body)
	}
	if loc := resp.Header.Get("Location"); !strings.HasPrefix(loc, filesURL+"/readme.md#inline-c-") {
		t.Fatalf("inline comment redirect = %q", loc)
	}
}

func TestIssueAndChangeCommentsThreadOneLevel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	sess, cookie := f.browserSession(t, f.ownerID)
	commentID := func(resp *http.Response) string {
		loc := resp.Header.Get("Location")
		if i := strings.LastIndex(loc, "#c-"); i >= 0 {
			return loc[i+3:]
		}
		return ""
	}

	// Issue: replies are rendered under their root, even when replying to a reply.
	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Threaded issue"}, "body": {"body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	issueID := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/issues/")
	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+issueID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Root comment."},
	})
	rootID := commentID(resp)
	if resp.StatusCode != http.StatusSeeOther || rootID == "" {
		t.Fatalf("issue root comment: %d %q\n%s", resp.StatusCode, rootID, body)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+issueID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Issue reply."}, "reply_to": {rootID},
	})
	replyID := commentID(resp)
	if resp.StatusCode != http.StatusSeeOther || replyID == "" {
		t.Fatalf("issue reply: %d %q\n%s", resp.StatusCode, replyID, body)
	}
	_, page := f.browserGet(t, "/"+f.repo+"/issues/"+issueID, cookie)
	if !strings.Contains(page, `class="comment-replies"`) || !strings.Contains(page, `id="c-`+replyID+`"`) ||
		!strings.Contains(page, "Issue reply.") || !strings.Contains(page, "data-comment-menu") ||
		!strings.Contains(page, `data-reply-to="`+replyID+`"`) ||
		!strings.Contains(page, `class="reply-context"`) || !strings.Contains(page, `href="#c-`+rootID+`"`) {
		t.Fatalf("issue reply is not nested:\n%s", page)
	}
	if !strings.Contains(page, `<div id="issue-thread">`) ||
		!strings.Contains(page, `class="thread-replies"`) ||
		strings.Contains(page, `class="discussion-panel"`) || strings.Contains(page, `class="comment-scroll"`) ||
		strings.Count(page, `discussion-composer`) != 1 ||
		!strings.Contains(page, "data-reply-input") || !strings.Contains(page, "Cancel reply") {
		t.Fatalf("issue discussion is not a full thread with one composer:\n%s", page)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+issueID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Reply to a reply."}, "reply_to": {replyID},
	})
	deeperID := commentID(resp)
	if resp.StatusCode != http.StatusSeeOther || deeperID == "" {
		t.Fatalf("reply to a reply: %d %q\n%s", resp.StatusCode, deeperID, body)
	}
	_, page = f.browserGet(t, "/"+f.repo+"/issues/"+issueID, cookie)
	if !strings.Contains(page, `class="comment-replies"`) || !strings.Contains(page, `id="c-`+deeperID+`"`) ||
		!strings.Contains(page, "Reply to a reply.") || !strings.Contains(page, `data-reply-to="`+deeperID+`"`) ||
		!strings.Contains(page, `href="#c-`+replyID+`"`) {
		t.Fatalf("a reply to a reply was not flattened under its root:\n%s", page)
	}

	// Change: the same flattening rule applies to the review discussion.
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Threaded change"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	requestID := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+requestID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Change root."},
	})
	rootID = commentID(resp)
	if resp.StatusCode != http.StatusSeeOther || rootID == "" {
		t.Fatalf("change root comment: %d %q\n%s", resp.StatusCode, rootID, body)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+requestID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Change reply."}, "reply_to": {rootID},
	})
	replyID = commentID(resp)
	if resp.StatusCode != http.StatusSeeOther || replyID == "" {
		t.Fatalf("change reply: %d %q\n%s", resp.StatusCode, replyID, body)
	}
	_, page = f.browserGet(t, "/"+f.repo+"/changes/"+requestID, cookie)
	if !strings.Contains(page, `class="comment-replies"`) || !strings.Contains(page, `id="c-`+replyID+`"`) ||
		!strings.Contains(page, "Change reply.") || !strings.Contains(page, `data-reply-to="`+replyID+`"`) ||
		!strings.Contains(page, `class="reply-context"`) || !strings.Contains(page, `href="#c-`+rootID+`"`) ||
		!strings.Contains(page, `<div id="request-discussion">`) ||
		!strings.Contains(page, `class="thread-replies"`) ||
		strings.Count(page, `discussion-composer`) != 1 {
		t.Fatalf("change reply is not nested:\n%s", page)
	}
}

func TestCommentEditAndDeleteFromTheWeb(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	f.addWriter(t)
	sess, cookie := f.browserSession(t, f.ownerID)
	commentID := func(resp *http.Response) string {
		loc := resp.Header.Get("Location")
		if i := strings.LastIndex(loc, "#c-"); i >= 0 {
			return loc[i+3:]
		}
		return ""
	}

	resp, body := f.browserPost(t, "/"+f.repo+"/issues", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Editable issue"}, "body": {"body\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue: %d\n%s", resp.StatusCode, body)
	}
	issueID := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/issues/")
	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+issueID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Original root."},
	})
	rootID := commentID(resp)
	if resp.StatusCode != http.StatusSeeOther || rootID == "" {
		t.Fatalf("root comment: %d %q\n%s", resp.StatusCode, rootID, body)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+issueID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"A surviving reply."}, "reply_to": {rootID},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("reply: %d\n%s", resp.StatusCode, body)
	}

	_, page := f.browserGet(t, "/"+f.repo+"/issues/"+issueID, cookie)
	for _, want := range []string{"data-comment-menu-toggle", "Copy text", "Copy link", "data-comment-edit", "Delete"} {
		if !strings.Contains(page, want) {
			t.Fatalf("comment menu is missing %q:\n%s", want, page)
		}
	}

	// A maintainer who is not the author cannot rewrite or remove the comment.
	writerSess, writerCookie := f.browserSession(t, f.writerID)
	resp, _ = f.browserPost(t, "/"+f.repo+"/issues/"+issueID+"/comments/"+rootID+"/edit", writerCookie, url.Values{
		"csrf": {writerSess.CSRF}, "body": {"Not mine."},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign edit = %d, want 403", resp.StatusCode)
	}

	resp, body = f.htmxPost(t, "/"+f.repo+"/issues/"+issueID+"/comments/"+rootID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Edited root."},
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="issue-thread"`) ||
		!strings.Contains(body, "Edited root.") || strings.Contains(body, "Original root.") {
		t.Fatalf("edit response = %d:\n%s", resp.StatusCode, body)
	}

	resp, body = f.browserPost(t, "/"+f.repo+"/issues/"+issueID+"/comments/"+rootID+"/delete", cookie, url.Values{
		"csrf": {sess.CSRF},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete = %d:\n%s", resp.StatusCode, body)
	}
	_, page = f.browserGet(t, "/"+f.repo+"/issues/"+issueID, cookie)
	if !strings.Contains(page, "Comment deleted") || !strings.Contains(page, "A surviving reply.") {
		t.Fatalf("deleted root did not become a tombstone:\n%s", page)
	}

	// The same routes work for a change discussion.
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Editable change"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	requestID := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")
	resp, _ = f.browserPost(t, "/"+f.repo+"/changes/"+requestID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Original change root."},
	})
	rootID = commentID(resp)
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+requestID+"/comments", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Change reply survives."}, "reply_to": {rootID},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("change reply: %d\n%s", resp.StatusCode, body)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+requestID+"/comments/"+rootID+"/edit", cookie, url.Values{
		"csrf": {sess.CSRF}, "body": {"Edited change root."},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("change edit: %d\n%s", resp.StatusCode, body)
	}
	_, page = f.browserGet(t, "/"+f.repo+"/changes/"+requestID, cookie)
	if !strings.Contains(page, "Edited change root.") || strings.Contains(page, "Original change root.") {
		t.Fatalf("change edit did not replace the comment:\n%s", page)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+requestID+"/comments/"+rootID+"/delete", cookie, url.Values{
		"csrf": {sess.CSRF},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("change delete: %d\n%s", resp.StatusCode, body)
	}
	_, page = f.browserGet(t, "/"+f.repo+"/changes/"+requestID, cookie)
	if !strings.Contains(page, "Comment deleted") || !strings.Contains(page, "Change reply survives.") {
		t.Fatalf("deleted change root did not become a tombstone:\n%s", page)
	}
}

// Landing redirects to the request page, which now reads as merged. The redirect
// carries no flag: the page shows the merged state from the request itself.
func TestLandingRedirectsToTheRequestPage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial main: %s", errs)
	}
	feature, head := f.cloneWithChange(t, map[string]string{"readme.md": "v2\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reqID + "/change.md": requestMeta("main", head, "wilbur"),
	}, "request"); err != nil {
		t.Fatalf("request: %v", err)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/"+f.repo+"/changes/"+reqID+"/merge", cookie,
		url.Values{"csrf": {sess.CSRF}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("merge = %d, want 303:\n%s", resp.StatusCode, body)
	}
	want := "/" + f.repo + "/changes/" + reqID
	if got := resp.Header.Get("Location"); got != want {
		t.Fatalf("merge redirect = %q, want %q", got, want)
	}

	// The page it points at is the ordinary merged view, not a special case.
	resp, page := f.browserGet(t, want, cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("landing page = %d", resp.StatusCode)
	}
	if !strings.Contains(page, "merged into") {
		t.Fatalf("landing page does not show the merged state:\n%s", page)
	}
}

// TestIssueListShowsActivityColumnsAndSortsByUpdated: the list is read for what
// moved, so the row carries the opening under the title, labels in their own
// column, people as people, and the time of the last edit or comment.
func TestIssueListShowsActivityColumnsAndSortsByUpdated(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	f.addWriter(t) // wilbur, so an assignee is a real profile link
	const olderID = "01M5JR2JK29KKMAA1T9MDNTPC1"
	const newerID = "01M5JR2JK29KKMAA1T9MDNTPC2"
	files := map[string]string{
		"issues/" + olderID + "/issue.md":                               issueFile("Older issue", "keenan", "open", "2026-10-20T10:00:00Z", []string{"bug"}, "body\n", "wilbur"),
		"issues/" + olderID + "/comments/01M5JR2JK29KKMAA1T9MDNTPK1.md": commentFile("keenan", "2026-10-21T10:00:00Z", "a note\n"),
		"issues/" + newerID + "/issue.md":                               issueFile("Newer issue", "keenan", "open", "2026-10-22T10:00:00Z", nil, "body\n"),
	}
	work := f.issuesRepo(t, files)
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push issues: %v\n%s", err, errs)
	}

	// Edit the older issue in a commit of its own, dated after the first push.
	// Creation order and the ULID both put the newer issue first, so only sorting
	// by activity can move the edited one to the top.
	edited := issueFile("Older issue, edited", "keenan", "open", "2026-10-20T10:00:00Z", []string{"bug"}, "body\n", "wilbur")
	if err := os.WriteFile(filepath.Join(work, "issues", olderID, "issue.md"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "add", "-A"); err != nil {
		t.Fatalf("add the edit: %v: %s", err, errs)
	}
	later := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	if _, errs, err := f.git(work, "commit", "-qm", "edit the older issue", "--date", later); err != nil {
		t.Fatalf("commit the edit: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "HEAD:refs/heads/vole"); err != nil {
		t.Fatalf("push the edit: %v\n%s", err, errs)
	}

	code, body := f.get("/" + f.repo + "/issues")
	if code != http.StatusOK {
		t.Fatalf("issue list: %d\n%s", code, body)
	}
	for _, want := range []string{
		"<th>Status</th><th>Issue</th><th>Labels</th><th>Assignees</th><th>Updated</th>",
		`<span class="row-status open">`,
		`>Open</span>`,
		`<span>1 comment</span>`,
		`<span class="label">bug</span>`,
		`opened by <a class="user" href="/-/u/keenan">keenan</a>`,
		`<a class="user" href="/-/u/wilbur">wilbur</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("issue list is missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<th>Age</th>") || strings.Contains(body, "<th>Author</th>") ||
		strings.Contains(body, "<th>Replies</th>") {
		t.Fatalf("issue list still has the replaced columns:\n%s", body)
	}
	editedAt, otherAt := strings.Index(body, "Older issue, edited"), strings.Index(body, "Newer issue")
	if editedAt < 0 || otherAt < 0 || editedAt > otherAt {
		t.Fatalf("issue list is not ordered by updated: edited at %d, other at %d\n%s", editedAt, otherAt, body)
	}
}

// TestChangeListShowsOneStatus: the list answers "where is this change?" in one
// column, from the approvals and checks the repository already has, and carries
// the author and opening under the title like the issue list does.
func TestChangeListShowsOneStatus(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addWriter(t) // wilbur, so the approved change is not approved by its author
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %v\n%s", err, errs)
	}
	m := mustRepo(t, f)
	a, _ := m.ACL()
	a.Protected = []string{"refs/heads/main"}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	first, firstHead := f.cloneWithChange(t, map[string]string{"a.txt": "1\n"}, "change one")
	if _, errs, err := f.git(first, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature-one"); err != nil {
		t.Fatalf("feature one push: %v\n%s", err, errs)
	}
	second, secondHead := f.cloneWithChange(t, map[string]string{"b.txt": "1\n"}, "change two")
	if _, errs, err := f.git(second, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature-two"); err != nil {
		t.Fatalf("feature two push: %v\n%s", err, errs)
	}

	const reviewID = "01M5JR2JK29KKMAA1T9MDNTR02"
	const approvedID = "01M5JR2JK29KKMAA1T9MDNTR03"
	const mergedID = "01M5JR2JK29KKMAA1T9MDNTR04"
	const closedID = "01M5JR2JK29KKMAA1T9MDNTR05"
	const followingID = "01M5JR2JK29KKMAA1T9MDNTR06"
	meta := f.newMetaRepo(t)
	if err := meta.apply(map[string]string{
		"changes/" + reviewID + "/change.md":                                      requestFileTitled("Needs a review", "main", firstHead, "keenan", "body\n"),
		"changes/" + approvedID + "/change.md":                                    requestFileTitled("Approved change", "main", secondHead, "wilbur", "body\n"),
		"changes/" + approvedID + "/approvals/" + f.accountName("keenan") + ".md": approvalFile("main", secondHead),
		"changes/" + mergedID + "/change.md":                                      requestFileMerged("Landed change", "main", secondHead, "wilbur", "keenan", nil),
		"changes/" + closedID + "/change.md":                                      requestFileState("Dropped change", "main", firstHead, "wilbur", "closed", "body\n"),
		"changes/" + followingID + "/change.md":                                   requestFileFollowing("Follows a branch", "main", firstHead, "feature-one", "keenan", "body\n"),
	}, "changes"); err != nil {
		t.Fatalf("changes push: %v", err)
	}

	code, body := f.get("/" + f.repo + "/changes?state=all")
	if code != http.StatusOK {
		t.Fatalf("change list: %d\n%s", code, body)
	}
	for _, want := range []string{
		"<th>Status</th><th>Change</th><th>Base</th><th>Head</th><th>Updated</th>",
		`<code>main</code>`,
		`pinned to</span> <span class="sha"`,
		`title="the branch this request follows">feature-one</code>`,
		`class="row-status review"`,
		`title="0 of 1 required approvals."`,
		"Waiting for review",
		`class="row-status ready"`,
		"Ready to merge",
		`class="row-status merged"`,
		"Merged",
		`class="row-status closed"`,
		"Closed",
		`opened by <a class="user" href="/-/u/keenan">keenan</a>`,
		`opened by <a class="user" href="/-/u/wilbur">wilbur</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("change list is missing %q:\n%s", want, body)
		}
	}
	for _, gone := range []string{"<th>Author</th>", "<th>Approvals</th>", "<th>Age</th>", "<th>Replies</th>"} {
		if strings.Contains(body, gone) {
			t.Fatalf("change list still has %s:\n%s", gone, body)
		}
	}
}

package server_test

// Browser coverage for the shared markdown editor and its preview route. The
// editor is progressive enhancement: the rendered page must carry the textarea,
// preview endpoint, formatting toolbar and attachment input, and the preview
// route must use the same sanitiser and attachment base as the published page.

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestMarkdownEditorMarkupAndPreview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	sess, cookie := f.browserSession(t, f.ownerID)

	// The new-issue form has one editor with the attachment controls inside the
	// frame instead of a separate raw file input.
	resp, page := f.browserGet(t, "/"+f.repo+"/issues/new", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("new issue page = %d", resp.StatusCode)
	}
	for _, want := range []string{
		`data-md-editor`, `data-md-tab="write"`, `data-md-tab="preview"`,
		`data-md-format="bold"`, `data-md-format="link"`, `data-md-attach`,
		`data-md-format="heading-1"`, `data-md-format="heading-2"`, `data-md-format="heading-3"`,
		`data-md-help-open`, `aria-controls="issue-new-body-help"`,
		`class="md-help-dialog"`, `id="issue-new-body-help"`,
		`aria-labelledby="issue-new-body-help-title"`, `class="md-help-list"`,
		`name="attachments"`, `data-md-file`, `data-md-preview-url="/` + f.repo + `/markdown/preview"`,
		`Markdown help`, `@name`, `#123`, `attachments/name.png`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("new issue editor is missing %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, `<label>Attachments`) {
		t.Fatalf("new issue still renders the old separate attachment field:\n%s", page)
	}
	if strings.Contains(page, `class="md-editor-help"`) {
		t.Fatalf("new issue still renders the old inline markdown help:\n%s", page)
	}
	code, script := f.get("/-/static/app.js")
	if code != 200 || !strings.Contains(script, "data-md-help-dialog") ||
		!strings.Contains(script, "data-md-help-open") ||
		!strings.Contains(script, "case 'heading-3'") {
		t.Fatalf("app.js does not drive the markdown help dialog or heading controls: code=%d", code)
	}

	// Release notes and channel descriptions use the same editor without an
	// attachment input, because they have no attachment namespace.
	resp, page = f.browserGet(t, "/"+f.repo+"/releases/new", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, `id="release-notes"`) ||
		!strings.Contains(page, `data-md-preview-url="/`+f.repo+`/markdown/preview"`) ||
		!strings.Contains(page, `data-md-help-dialog`) ||
		strings.Contains(page, `name="attachments"`) ||
		strings.Contains(page, `attachments/name.png`) {
		t.Fatalf("release notes editor = %d:\n%s", resp.StatusCode, page)
	}
	work := workRepo(t, map[string]string{"readme.md": "hello\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %v\n%s", err, errs)
	}
	if resp, body := f.browserPost(t, "/"+f.repo+"/releases", cookie, url.Values{
		"csrf": {sess.CSRF}, "tag": {"v1.0.0"}, "target": {"main"}, "notes": {"First release.\n"},
	}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create release = %d:\n%s", resp.StatusCode, body)
	}
	resp, page = f.browserGet(t, "/"+f.repo+"/releases/channels/new", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, `id="channel-description"`) ||
		strings.Contains(page, `name="attachments"`) {
		t.Fatalf("channel description editor = %d:\n%s", resp.StatusCode, page)
	}

	// File an issue with an attachment so the preview can resolve a relative
	// attachments/ image against that issue's real route.
	resp, body := uploadIssueForm(t, f, "/"+f.repo+"/issues", cookie, sess.CSRF, map[string]string{
		"title": "Editor preview target",
		"body":  "See ![shot](attachments/screenshot.png)\n",
	}, map[string]string{"screenshot.png": "\x89PNG\r\n\x1a\n"})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue = %d:\n%s", resp.StatusCode, body)
	}
	loc := resp.Header.Get("Location")
	issueID := strings.TrimPrefix(loc, "/"+f.repo+"/issues/")

	// The edit page wires the attachment base for preview; opening the same
	// preview through the route resolves the relative image and sanitises HTML.
	resp, edit := f.browserGet(t, loc+"/edit", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(edit, `data-md-preview-base="/`+f.repo+`/issues/`+issueID+`/attachments"`) {
		t.Fatalf("issue edit preview base = %d:\n%s", resp.StatusCode, edit)
	}
	resp, preview := f.browserPost(t, "/"+f.repo+"/markdown/preview", cookie, url.Values{
		"csrf": {sess.CSRF},
		"base": {"/" + f.repo + "/issues/" + issueID + "/attachments"},
		"body": {"**bold** and ![shot](attachments/screenshot.png)\n\n<script>alert(1)</script>\n"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("preview = %d:\n%s", resp.StatusCode, preview)
	}
	wantImage := "/" + f.repo + "/issues/" + issueID + "/attachments/screenshot.png"
	if !strings.Contains(preview, "<strong>bold</strong>") || !strings.Contains(preview, `src="`+wantImage+`"`) {
		t.Fatalf("preview did not render markdown with the attachment base:\n%s", preview)
	}
	if strings.Contains(preview, "<script>") || strings.Contains(preview, "alert(1)") {
		t.Fatalf("preview leaked a script:\n%s", preview)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("preview Content-Type = %q", ct)
	}

	// An off-repository base is ignored rather than turning attachment links into
	// another origin.
	resp, preview = f.browserPost(t, "/"+f.repo+"/markdown/preview", cookie, url.Values{
		"csrf": {sess.CSRF}, "base": {"https://evil.test/"}, "body": {"![x](attachments/x.png)"},
	})
	if resp.StatusCode != http.StatusOK || strings.Contains(preview, "evil.test") || strings.Contains(preview, `src="https://`) {
		t.Fatalf("preview trusted a foreign base = %d:\n%s", resp.StatusCode, preview)
	}

	// Preview is a logged-in, same-origin, CSRF-checked endpoint like any write.
	resp, _ = f.browserPost(t, "/"+f.repo+"/markdown/preview", cookie, url.Values{
		"body": {"**no csrf**"},
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("preview without CSRF = %d, want 403", resp.StatusCode)
	}
	req, err := http.NewRequest("POST", f.http.URL+"/"+f.repo+"/markdown/preview", strings.NewReader(url.Values{
		"csrf": {sess.CSRF}, "body": {"**foreign**"},
	}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Origin", "https://evil.test")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("preview from a foreign origin = %d, want 403", resp.StatusCode)
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/markdown/preview", "", url.Values{
		"body": {"**anonymous**"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("anonymous preview = %d, want login redirect", resp.StatusCode)
	}
}

func TestInlineReviewCommentCarriesAnAttachment(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"readme.md": "v1\n"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %v\n%s", err, errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"readme.md": "v1\nfeature\n"}, "feature")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %v\n%s", err, errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Inline attachment"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change = %d:\n%s", resp.StatusCode, body)
	}
	changeID := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")

	resp, body = uploadIssueForm(t, f, "/"+f.repo+"/changes/"+changeID+"/draft/comments", cookie, sess.CSRF, map[string]string{
		"body": "See this line", "path": "readme.md", "line": "2", "side": "new",
	}, map[string]string{"inline.txt": "the inline evidence\n"})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("stage inline comment = %d:\n%s", resp.StatusCode, body)
	}
	resp, body = f.browserPost(t, "/"+f.repo+"/changes/"+changeID+"/review", cookie, url.Values{
		"csrf": {sess.CSRF}, "draft": {"1"}, "state": {"commented"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("submit inline review = %d:\n%s", resp.StatusCode, body)
	}
	loc := resp.Header.Get("Location")
	pageURL := strings.SplitN(loc, "#", 2)[0]
	resp, page := f.browserGet(t, pageURL, cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "c-") ||
		!strings.Contains(page, "inline.txt") || !strings.Contains(page, "/attachments/inline.txt") {
		t.Fatalf("inline note does not show its attachment = %d:\n%s", resp.StatusCode, page)
	}
}

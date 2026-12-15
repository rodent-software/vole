package server_test

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
)

func uploadIssueForm(t *testing.T, f *fixture, path, cookie, csrf string, fields map[string]string, files map[string]string) (*http.Response, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("csrf", csrf); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		w, err := mw.CreateFormFile("attachments", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest("POST", f.http.URL+path, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := noRedirectAuth.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(body)
}

func TestIssueAndCommentAttachmentsFromTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	sess, cookie := f.browserSession(t, f.ownerID)

	const png = "\x89PNG\r\n\x1a\nnot-really-a-png"
	resp, body := uploadIssueForm(t, f, "/"+f.repo+"/issues", cookie, sess.CSRF, map[string]string{
		"title": "Crash with screenshot",
		"body":  "See ![shot](attachments/screenshot.png)\n",
	}, map[string]string{"screenshot.png": png})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create issue = %d:\n%s", resp.StatusCode, body)
	}
	loc := resp.Header.Get("Location")
	issueID := strings.TrimPrefix(loc, "/"+f.repo+"/issues/")
	if issueID == "" || issueID == loc {
		t.Fatalf("issue location = %q", loc)
	}

	// The page renders the attachment link through the forge route, and lists it.
	page := waitForPage(t, f, cookie, loc, "screenshot.png")
	wantURL := "/" + f.repo + "/issues/" + issueID + "/attachments/screenshot.png"
	for _, want := range []string{wantURL, `src="` + wantURL + `"`, `class="attachments"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("issue page does not contain %q:\n%s", want, page)
		}
	}
	resp, got := f.browserGet(t, wantURL, cookie)
	if resp.StatusCode != http.StatusOK || got != png {
		t.Fatalf("download = %d %q", resp.StatusCode, got)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "inline;") {
		t.Fatalf("Content-Disposition = %q, want inline image", cd)
	}

	// A comment carries its own attachment namespace.
	resp, body = uploadIssueForm(t, f, "/"+f.repo+"/issues/"+issueID+"/comments", cookie, sess.CSRF, map[string]string{
		"body": "Here is the log.\n",
	}, map[string]string{"run.log": "line one\nline two\n"})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("add comment = %d:\n%s", resp.StatusCode, body)
	}
	page = waitForPage(t, f, cookie, loc, "run.log")
	if !strings.Contains(page, "/comments/") || !strings.Contains(page, "/attachments/run.log") {
		t.Fatalf("comment attachment not linked:\n%s", page)
	}
	// Find the comment attachment URL from the page.
	idx := strings.Index(page, "/attachments/run.log")
	if idx < 0 {
		t.Fatal("missing comment attachment link")
	}
	start := strings.LastIndex(page[:idx], `href="`) + len(`href="`)
	commentURL := page[start:idx] + "/attachments/run.log"
	resp, got = f.browserGet(t, commentURL, cookie)
	if resp.StatusCode != http.StatusOK || got != "line one\nline two\n" {
		t.Fatalf("comment download = %d %q", resp.StatusCode, got)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
		t.Fatalf("text Content-Disposition = %q, want attachment", cd)
	}
}

func TestChangeRequestAttachmentFromTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push main: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(work, "checkout", "-qb", "idea"); err != nil {
		t.Fatalf("branch: %v\n%s", err, errs)
	}
	if err := os.WriteFile(work+"/a.txt", []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := f.git(work, "commit", "-qam", "change a"); err != nil {
		t.Fatalf("commit: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "idea:refs/heads/idea"); err != nil {
		t.Fatalf("push idea: %v\n%s", err, errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := uploadIssueForm(t, f, "/"+f.repo+"/changes", cookie, sess.CSRF, map[string]string{
		"title": "Change with evidence",
		"base":  "main",
		"head":  "idea",
		"body":  "See [notes](attachments/notes.txt).\n",
	}, map[string]string{"notes.txt": "the notes\n"})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change = %d:\n%s", resp.StatusCode, body)
	}
	loc := resp.Header.Get("Location")
	changeID := strings.TrimPrefix(loc, "/"+f.repo+"/changes/")
	page := waitForPage(t, f, cookie, loc, "notes.txt")
	wantURL := "/" + f.repo + "/changes/" + changeID + "/attachments/notes.txt"
	for _, want := range []string{wantURL, `href="` + wantURL + `"`, `class="attachments"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("change page does not contain %q:\n%s", want, page)
		}
	}
	resp, got := f.browserGet(t, wantURL, cookie)
	if resp.StatusCode != http.StatusOK || got != "the notes\n" {
		t.Fatalf("change attachment download = %d %q", resp.StatusCode, got)
	}
}

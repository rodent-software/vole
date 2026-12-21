package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestReleaseAttachUsesDropZoneAndUploadProgress(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/"+f.repo+"/releases", cookie, url.Values{
		"csrf": {sess.CSRF}, "tag": {"v1.0.0"}, "target": {"main"}, "notes": {"release notes\n"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create release = %d:\n%s", resp.StatusCode, body)
	}
	resp, page := f.browserGet(t, "/"+f.repo+"/releases/v1.0.0/attach", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("attach page = %d:\n%s", resp.StatusCode, page)
	}
	for _, want := range []string{
		`data-upload-form`, `data-upload-drop`, `data-upload-input`,
		`data-upload-files`, `data-upload-hint`, `enctype="multipart/form-data"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("attach page is missing %q:\n%s", want, page)
		}
	}
	code, script := f.get("/-/static/app.js")
	if code != 200 {
		t.Fatalf("app.js = %d", code)
	}
	for _, want := range []string{
		"data-upload-drop", "data-upload-input", "FormData(form)",
		"XMLHttpRequest", "xhr.upload.addEventListener('progress'", "data-upload-progress",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("app.js is missing upload behavior %q", want)
		}
	}
}

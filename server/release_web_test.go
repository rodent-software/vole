package server_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestReleaseCreateAndEditFromTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "hello\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, body := f.browserGet(t, "/"+f.repo+"/releases/new", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "New release") {
		t.Fatalf("new release page = %d:\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{`<select name="target"`, `<optgroup label="Branches"`, `value="main" selected`} {
		if !strings.Contains(body, want) {
			t.Fatalf("new release target picker does not show %q:\n%s", want, body)
		}
	}
	form := url.Values{
		"csrf": {sess.CSRF}, "tag": {"v1.0.0"}, "target": {"main"},
		"notes": {"## v1.0.0\n\nFirst release.\n"},
	}
	resp, _ = f.browserPost(t, "/"+f.repo+"/releases", cookie, form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/"+f.repo+"/releases/v1.0.0" {
		t.Fatalf("create release = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	m, err := f.srv.Repos.Open(f.repo)
	if err != nil {
		t.Fatal(err)
	}
	tag, err := m.Git().Tag("v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !tag.Annotated || !strings.Contains(tag.Message, "First release.") || tag.Tagger != "keenan" {
		t.Fatalf("created tag = %+v", tag)
	}
	// A tag is a valid target too, and the picker groups it separately from branches.
	resp, body = f.browserGet(t, "/"+f.repo+"/releases/new", cookie)
	for _, want := range []string{`<optgroup label="Tags"`, `value="v1.0.0"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("new release target picker does not show %q:\n%s", want, body)
		}
	}

	resp, body = f.browserGet(t, "/"+f.repo+"/releases/v1.0.0", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "First release") || !strings.Contains(body, "Edit release") {
		t.Fatalf("release page = %d:\n%s", resp.StatusCode, body)
	}

	resp, body = f.browserGet(t, "/"+f.repo+"/releases/edit?tag=v1.0.0", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, "First release") {
		t.Fatalf("edit release page = %d:\n%s", resp.StatusCode, body)
	}
	form.Set("notes", "## v1.0.0\n\nRevised notes.\n")
	resp, _ = f.browserPost(t, "/"+f.repo+"/releases/edit", cookie, form)
	if resp.StatusCode != 303 {
		t.Fatalf("edit release = %d", resp.StatusCode)
	}
	tag, err = m.Git().Tag("v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tag.Message, "Revised notes.") || strings.Contains(tag.Message, "First release.") {
		t.Fatalf("edited tag message = %q", tag.Message)
	}

	form.Set("tag", "v1.0.0")
	form.Set("notes", "duplicate")
	if resp, body := f.browserPost(t, "/"+f.repo+"/releases", cookie, form); resp.StatusCode != 400 || !strings.Contains(body, "already exists") {
		t.Fatalf("duplicate release = %d:\n%s", resp.StatusCode, body)
	}
	form.Set("tag", "bad tag")
	if resp, _ := f.browserPost(t, "/"+f.repo+"/releases", cookie, form); resp.StatusCode != 400 {
		t.Fatalf("invalid tag = %d, want 400", resp.StatusCode)
	}
	form.Set("tag", "v1.1.0")
	form.Set("notes", "  ")
	if resp, body := f.browserPost(t, "/"+f.repo+"/releases", cookie, form); resp.StatusCode != 400 || !strings.Contains(body, "needs notes") {
		t.Fatalf("empty notes = %d:\n%s", resp.StatusCode, body)
	}

	commit, _ := m.Git().RevParse("main")
	if err := m.Git().UpdateRef("refs/tags/light", commit); err != nil {
		t.Fatal(err)
	}
	if resp, body := f.browserGet(t, "/"+f.repo+"/releases/edit?tag=light", cookie); resp.StatusCode != 200 || !strings.Contains(body, "Lightweight tags have no notes") {
		t.Fatalf("lightweight edit page = %d:\n%s", resp.StatusCode, body)
	}
	form.Set("tag", "light")
	form.Set("notes", "cannot")
	if resp, _ := f.browserPost(t, "/"+f.repo+"/releases/edit", cookie, form); resp.StatusCode != 400 {
		t.Fatalf("lightweight edit = %d, want 400", resp.StatusCode)
	}
}

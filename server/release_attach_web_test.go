package server_test

// Browser parity for release files: the same attach the CLI performs, the same
// pointer it writes, and the same rule — a release a channel names does not
// change.

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/metadata"
)

// uploadRelease posts the attach form the way a browser does: one multipart body
// carrying the CSRF field, an optional path prefix, and one part per file.
func uploadRelease(t *testing.T, f *fixture, cookie, tag, csrf, prefix string, files map[string]string) (*http.Response, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("csrf", csrf); err != nil {
		t.Fatal(err)
	}
	if prefix != "" {
		if err := mw.WriteField("path", prefix); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		w, err := mw.CreateFormFile("files", name)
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
	req, err := http.NewRequest("POST", f.http.URL+"/"+f.repo+"/releases/"+tag+"/attach", &buf)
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

// waitForPage polls a page until it shows what a write just published. A browser
// write wakes the metadata loop rather than waiting for it, so the read model is
// allowed to lag by that one tick.
func waitForPage(t *testing.T, f *fixture, cookie, path, want string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var body string
	for {
		resp, got := f.browserGet(t, path, cookie)
		body = got
		if resp.StatusCode == http.StatusOK && strings.Contains(got, want) {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s does not show %q:\n%s", path, want, body)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestAttachFromTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "notes\n"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	// The release page links to the attach page to a maintainer, and to nobody
	// else; the multipart form itself lives on its own page.
	_, page := f.browserGet(t, "/"+f.repo+"/releases/v1.0.0", cookie)
	if strings.Contains(page, `enctype="multipart/form-data"`) {
		t.Fatalf("release page still embeds the attach form:\n%s", page)
	}
	if !strings.Contains(page, "/releases/v1.0.0/attach") || !strings.Contains(page, "Attach files") {
		t.Fatalf("release page has no attach link:\n%s", page)
	}
	resp, page := f.browserGet(t, "/"+f.repo+"/releases/v1.0.0/attach", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, `enctype="multipart/form-data"`) || !strings.Contains(page, "Attach files") {
		t.Fatalf("attach page = %d:\n%s", resp.StatusCode, page)
	}

	// A flat file keeps its base name.
	resp, body := uploadRelease(t, f, cookie, "v1.0.0", sess.CSRF, "", map[string]string{"tool": "the released bytes"})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/"+f.repo+"/releases/v1.0.0" {
		t.Fatalf("attach = %d %q:\n%s", resp.StatusCode, resp.Header.Get("Location"), body)
	}
	// A directory upload keeps its paths under the named prefix.
	resp, body = uploadRelease(t, f, cookie, "v1.0.0", sess.CSRF, "apt", map[string]string{"Packages": "Package: vole\n"})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("attach under a path = %d:\n%s", resp.StatusCode, body)
	}

	// The pointer is the whole record, exactly as `vole release attach` writes it.
	m := mustRepo(t, f)
	arts, err := metadata.ListReleaseArtifacts(m.Git(), "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 2 || arts[0].Name != "apt/Packages" || arts[1].Name != "tool" {
		t.Fatalf("attached artifacts = %+v", arts)
	}
	if arts[1].Size != int64(len("the released bytes")) {
		t.Fatalf("tool size = %d", arts[1].Size)
	}
	if !f.srv.LFS.Has(f.repo, arts[1].OID) {
		t.Fatal("the bytes were not stored")
	}

	page = waitForPage(t, f, cookie, "/"+f.repo+"/releases/v1.0.0", "/artifacts/tool")
	for _, want := range []string{"/artifacts/apt/Packages", "Attach files"} {
		if !strings.Contains(page, want) {
			t.Fatalf("release page does not show %q:\n%s", want, page)
		}
	}
	resp, body = f.browserGet(t, "/"+f.repo+"/releases/v1.0.0/artifacts/tool", cookie)
	if resp.StatusCode != http.StatusOK || body != "the released bytes" {
		t.Fatalf("download = %d %q", resp.StatusCode, body)
	}
}

func TestMoveAndDeleteFilesFromTheBrowser(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	attachArtifact(t, f, "v1.0.0", "tool", []byte("the released bytes"))
	attachArtifact(t, f, "v1.0.0", "apt/Packages", []byte("Package: vole\n"))
	sess, cookie := f.browserSession(t, f.ownerID)

	// The release page links each attached file to the edit page.
	_, page := f.browserGet(t, "/"+f.repo+"/releases/v1.0.0", cookie)
	for _, want := range []string{"/files/edit?path=tool", "/files/edit?path=apt%2FPackages"} {
		if !strings.Contains(page, want) {
			t.Fatalf("release page has no edit link %q:\n%s", want, page)
		}
	}
	resp, page := f.browserGet(t, "/"+f.repo+"/releases/v1.0.0/files/edit?path=tool", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, `name="newpath" value="tool"`) {
		t.Fatalf("file edit page = %d:\n%s", resp.StatusCode, page)
	}

	// Rename and move are the same write: the path changes, the pointer does not.
	form := url.Values{"csrf": {sess.CSRF}, "path": {"tool"}, "newpath": {"bin/tool"}}
	resp, body := f.browserPost(t, "/"+f.repo+"/releases/v1.0.0/files/edit", cookie, form)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("move file = %d:\n%s", resp.StatusCode, body)
	}
	m := mustRepo(t, f)
	arts, err := metadata.ListReleaseArtifacts(m.Git(), "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) != 2 || arts[0].Name != "apt/Packages" || arts[1].Name != "bin/tool" {
		t.Fatalf("artifacts after move = %+v", arts)
	}

	// A destination that is already attached is refused, and the tree is untouched.
	form = url.Values{"csrf": {sess.CSRF}, "path": {"bin/tool"}, "newpath": {"apt/Packages"}}
	if resp, body := f.browserPost(t, "/"+f.repo+"/releases/v1.0.0/files/edit", cookie, form); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "already attached") {
		t.Fatalf("move onto an existing file = %d:\n%s", resp.StatusCode, body)
	}

	// Delete removes the pointer, not the other file.
	form = url.Values{"csrf": {sess.CSRF}, "path": {"bin/tool"}}
	resp, body = f.browserPost(t, "/"+f.repo+"/releases/v1.0.0/files/delete", cookie, form)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete file = %d:\n%s", resp.StatusCode, body)
	}
	if arts, err := metadata.ListReleaseArtifacts(m.Git(), "v1.0.0"); err != nil || len(arts) != 1 || arts[0].Name != "apt/Packages" {
		t.Fatalf("artifacts after delete = %+v %v", arts, err)
	}

	// The file is gone from the page and the download, and a second delete is
	// refused rather than silently doing nothing.
	page = waitForPage(t, f, cookie, "/"+f.repo+"/releases/v1.0.0", "apt/Packages")
	if strings.Contains(page, "/artifacts/bin/tool") {
		t.Fatalf("release page still names the deleted file:\n%s", page)
	}
	if resp, _ := f.browserGet(t, "/"+f.repo+"/releases/v1.0.0/artifacts/bin/tool", cookie); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted download = %d, want 404", resp.StatusCode)
	}
	if resp, body := f.browserPost(t, "/"+f.repo+"/releases/v1.0.0/files/delete", cookie, form); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "no longer attached") {
		t.Fatalf("second delete = %d:\n%s", resp.StatusCode, body)
	}
}

func TestAttachRefusalsFromTheBrowser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "notes\n"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	m := mustRepo(t, f)
	commit, _ := m.Git().RevParse("main")
	if err := m.Git().UpdateRef("refs/tags/light", commit); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)

	// A token in the body still has to be this session's token.
	if resp, body := uploadRelease(t, f, cookie, "v1.0.0", "not-a-token", "", map[string]string{"tool": "x"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bad csrf = %d:\n%s", resp.StatusCode, body)
	}
	// A path that climbs out of the release is refused before anything is stored.
	if resp, body := uploadRelease(t, f, cookie, "v1.0.0", sess.CSRF, "../env", map[string]string{"tool": "x"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("path traversal = %d:\n%s", resp.StatusCode, body)
	}
	// A lightweight tag has no release to attach to.
	if resp, body := uploadRelease(t, f, cookie, "light", sess.CSRF, "", map[string]string{"tool": "x"}); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "lightweight") {
		t.Fatalf("lightweight attach = %d:\n%s", resp.StatusCode, body)
	}
	if resp, body := f.browserGet(t, "/"+f.repo+"/releases/light/attach", cookie); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Lightweight") {
		t.Fatalf("lightweight attach page = %d:\n%s", resp.StatusCode, body)
	}
	// An anonymous visitor gets the login page, not the form.
	if resp, _ := uploadRelease(t, f, "", "v1.0.0", sess.CSRF, "", map[string]string{"tool": "x"}); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/-/login") {
		t.Fatalf("anonymous attach = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp, _ := f.browserGet(t, "/"+f.repo+"/releases/v1.0.0/attach", ""); resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/-/login") {
		t.Fatalf("anonymous attach page = %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
}

// TestEditNotesAfterAttachingFiles is the change this rule set exists for: an
// attached file no longer freezes the notes, but a channel still does.
func TestEditNotesAfterAttachingFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"a.txt": "one\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "tag", "-a", "v1.0.0", "-m", "First release.\n"); err != nil {
		t.Fatalf("tag: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "refs/tags/v1.0.0:refs/tags/v1.0.0"); err != nil {
		t.Fatalf("push tag: %s", errs)
	}
	attachArtifact(t, f, "v1.0.0", "tool", []byte("bytes"))
	sess, cookie := f.browserSession(t, f.ownerID)

	resp, page := f.browserGet(t, "/"+f.repo+"/releases/edit?tag=v1.0.0", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Save notes") {
		t.Fatalf("edit page locks an attached release = %d:\n%s", resp.StatusCode, page)
	}
	form := url.Values{"csrf": {sess.CSRF}, "tag": {"v1.0.0"}, "notes": {"Corrected notes.\n"}}
	resp, body := f.browserPost(t, "/"+f.repo+"/releases/edit", cookie, form)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("editing after an attach = %d:\n%s", resp.StatusCode, body)
	}
	m := mustRepo(t, f)
	if tag, err := m.Git().Tag("v1.0.0"); err != nil || !strings.Contains(tag.Message, "Corrected notes.") {
		t.Fatalf("edited notes = %+v %v", tag, err)
	}
	// The attachment survives the re-tag: the pointers name paths, not the tag object.
	if arts, err := metadata.ListReleaseArtifacts(m.Git(), "v1.0.0"); err != nil || len(arts) != 1 || arts[0].Name != "tool" {
		t.Fatalf("artifacts after a notes edit = %+v %v", arts, err)
	}
}

func TestChanneledReleaseIsLockedInTheBrowser(t *testing.T) {
	t.Parallel()
	f := releaseFixture(t)
	attachArtifact(t, f, "v1.0.0", "tool", []byte("bytes"))
	setChannel(t, f, "stable", "v1.0.0")
	sess, cookie := f.browserSession(t, f.ownerID)

	_, page := f.browserGet(t, "/"+f.repo+"/releases/v1.0.0", cookie)
	if !strings.Contains(page, "A channel targets this release") {
		t.Fatalf("release page does not explain the lock:\n%s", page)
	}
	for _, unwanted := range []string{"Edit release", `enctype="multipart/form-data"`,
		"/releases/v1.0.0/attach", "/releases/v1.0.0/files/edit"} {
		if strings.Contains(page, unwanted) {
			t.Fatalf("release page still offers %q:\n%s", unwanted, page)
		}
	}
	for _, path := range []string{"/releases/v1.0.0/attach", "/releases/v1.0.0/files/edit?path=tool"} {
		resp, body := f.browserGet(t, "/"+f.repo+path, cookie)
		if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "Channel stable targets this release") {
			t.Fatalf("channeled %s = %d:\n%s", path, resp.StatusCode, body)
		}
	}
	move := url.Values{"csrf": {sess.CSRF}, "path": {"tool"}, "newpath": {"bin/tool"}}
	if resp, body := f.browserPost(t, "/"+f.repo+"/releases/v1.0.0/files/edit", cookie, move); resp.StatusCode != http.StatusConflict || !strings.Contains(body, "Channel stable") {
		t.Fatalf("moving a file of a channeled release = %d:\n%s", resp.StatusCode, body)
	}
	remove := url.Values{"csrf": {sess.CSRF}, "path": {"tool"}}
	if resp, body := f.browserPost(t, "/"+f.repo+"/releases/v1.0.0/files/delete", cookie, remove); resp.StatusCode != http.StatusConflict || !strings.Contains(body, "Channel stable") {
		t.Fatalf("removing a file of a channeled release = %d:\n%s", resp.StatusCode, body)
	}

	resp, page := f.browserGet(t, "/"+f.repo+"/releases/edit?tag=v1.0.0", cookie)
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "Channel stable targets this release") {
		t.Fatalf("edit page = %d:\n%s", resp.StatusCode, page)
	}
	if strings.Contains(page, "Save notes") {
		t.Fatalf("edit page offers a submit button it would refuse:\n%s", page)
	}
	form := url.Values{"csrf": {sess.CSRF}, "tag": {"v1.0.0"}, "notes": {"sneaky\n"}}
	if resp, body := f.browserPost(t, "/"+f.repo+"/releases/edit", cookie, form); resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "Channel stable") {
		t.Fatalf("editing a channeled release = %d:\n%s", resp.StatusCode, body)
	}
	if resp, body := uploadRelease(t, f, cookie, "v1.0.0", sess.CSRF, "", map[string]string{"tool": "x"}); resp.StatusCode != http.StatusConflict || !strings.Contains(body, "Channel stable") {
		t.Fatalf("attaching to a channeled release = %d:\n%s", resp.StatusCode, body)
	}

	// The list does not link to a form that cannot save.
	_, list := f.browserGet(t, "/"+f.repo+"/releases", cookie)
	if strings.Contains(list, "/releases/edit?tag=v1.0.0") {
		t.Fatalf("the release list still offers to edit a channeled release:\n%s", list)
	}
	// Moving the channel re-opens the form.
	setChannel(t, f, "stable", "v0.9.0")
	if _, page := f.browserGet(t, "/"+f.repo+"/releases/v1.0.0", cookie); !strings.Contains(page, "Edit release") {
		t.Fatalf("release page did not re-open after the channel moved:\n%s", page)
	}
}

package server_test

// A file tracked by Git LFS is a pointer in the tree. The code browser has to
// resolve it, or an <img> in a README and the preview page both show a 130-byte
// stub where a texture belongs.

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func lfsPointer(oid string, size int) string {
	return fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, size)
}

// lfsWebRepo stores data as an LFS object in the fixture repository, commits a
// pointer at path, and pushes. The store is what makes the push pass the hook's
// "pointer with no object" rule.
func lfsWebRepo(t *testing.T, f *fixture, path string, data []byte) (oid string) {
	t.Helper()
	oid, err := f.srv.LFS.PutBytes(f.repo, data)
	if err != nil {
		t.Fatal(err)
	}
	work := workRepo(t, map[string]string{
		".gitattributes": "*.png filter=lfs diff=lfs merge=lfs -text\n*.unity filter=lfs diff=lfs merge=lfs -text\n",
		path:             lfsPointer(oid, len(data)),
		"readme.md":      "x\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	return oid
}

func TestRawServesAnLFSObjectInsteadOfItsPointer(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	asset := []byte(png)
	oid := lfsWebRepo(t, f, "art/hero.png", asset)

	url := f.http.URL + "/" + f.repo + "/raw/main/art/hero.png"
	resp, body := getWithHeaders(t, url)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("raw = %d: %s", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", got)
	}
	if body != string(asset) {
		t.Fatalf("raw body = %q, want the stored object", body)
	}
	if got := resp.Header.Get("ETag"); got != `"`+oid+`"` {
		t.Fatalf("ETag = %q, want the object id", got)
	}

	// A byte range applies to the object, not to the pointer that names it.
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=1-4")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	part, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || string(part) != string(asset[1:5]) {
		t.Fatalf("range = %d %q, want 206 %q", resp.StatusCode, part, asset[1:5])
	}
}

func TestBlobPreviewsAnLFSObject(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	lfsWebRepo(t, f, "art/hero.png", []byte(png))

	code, page := f.get("/" + f.repo + "/blob/main/art/hero.png")
	if code != http.StatusOK {
		t.Fatalf("blob = %d", code)
	}
	if !strings.Contains(page, `class="media-preview"`) ||
		!strings.Contains(page, `src="/demo/raw/main/art/hero.png"`) {
		t.Fatalf("blob page does not preview the stored image:\n%s", page)
	}
	if strings.Contains(page, "git-lfs.github.com") {
		t.Fatalf("blob page still shows the pointer:\n%s", page)
	}
}

// A Unity scene or a Godot resource may be textual and still tracked in LFS.
// The page should read the object, not the pointer.
func TestBlobShowsTheSourceOfATextLFSObject(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	scene := []byte("%YAML 1.1\n--- !u!1 &1\nGameObject:\n  m_Name: Hero\n")
	lfsWebRepo(t, f, "Assets/Scenes/Hero.unity", scene)

	code, page := f.get("/" + f.repo + "/blob/main/Assets/Scenes/Hero.unity")
	if code != http.StatusOK {
		t.Fatalf("blob = %d", code)
	}
	if !strings.Contains(page, "m_Name: Hero") {
		t.Fatalf("blob page does not show the object's source:\n%s", page)
	}
	if strings.Contains(page, "git-lfs.github.com") {
		t.Fatalf("blob page still shows the pointer:\n%s", page)
	}
}

func TestAMissingLFSObjectSaysSo(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	oid := lfsWebRepo(t, f, "art/hero.png", []byte(png))

	// Remove this repository's view of the object, as a store that lost bytes
	// would look to a reader. The pool still holds them for another repository.
	if err := f.srv.LFS.Unlink(f.repo, oid); err != nil {
		t.Fatal(err)
	}

	if code, body := f.get("/" + f.repo + "/raw/main/art/hero.png"); code != http.StatusNotFound ||
		!strings.Contains(body, "LFS object") {
		t.Fatalf("raw with a missing object = %d %q", code, body)
	}
	code, page := f.get("/" + f.repo + "/blob/main/art/hero.png")
	if code != http.StatusOK {
		t.Fatalf("blob with a missing object = %d", code)
	}
	if !strings.Contains(page, "not\nstored on this instance") {
		t.Fatalf("blob page does not say the object is missing:\n%s", page)
	}
}

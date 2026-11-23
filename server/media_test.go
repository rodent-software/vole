package server_test

// Media previews: a blob that is a picture is served as one, shown by the source
// view, and compared on both sides of a change. The bytes are untrusted, so the
// tests also hold the boundary: an HTML blob stays text and an SVG is inert when
// it is opened as a document.

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// png stands in for an image. Nothing decodes it on the server, which is the
// point: the type comes from the name and the bytes are the browser's problem.
// The NUL is the part that matters to git: without one it calls these bytes text,
// prints a ---/+++ pair, and never exercises the case a real PNG hits, where the
// diff names the file only in its `diff --git` header.
const png = "\x89PNG\r\n\x1a\n\x00payload"

func getWithHeaders(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func TestRawServesImagesAsImages(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"img/shot.png": png,
		"logo.svg":     `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`,
		"page.html":    `<script>alert(1)</script>`,
		"notes.txt":    "plain\n",
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	cases := []struct {
		name     string
		wantType string
		wantCSP  bool
		body     string
	}{
		{name: "img/shot.png", wantType: "image/png", body: png},
		{name: "logo.svg", wantType: "image/svg+xml", wantCSP: true,
			body: `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`},
		{name: "page.html", wantType: "text/plain; charset=utf-8", body: `<script>alert(1)</script>`},
		{name: "notes.txt", wantType: "text/plain; charset=utf-8", body: "plain\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := getWithHeaders(t, f.http.URL+"/"+f.repo+"/raw/main/"+tc.name)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s = %d", tc.name, resp.StatusCode)
			}
			if got := resp.Header.Get("Content-Type"); got != tc.wantType {
				t.Fatalf("%s Content-Type = %q, want %q", tc.name, got, tc.wantType)
			}
			if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("%s nosniff = %q", tc.name, got)
			}
			if got := strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'none'"); got != tc.wantCSP {
				t.Fatalf("%s CSP = %q, want an inert document: %v", tc.name, resp.Header.Get("Content-Security-Policy"), tc.wantCSP)
			}
			if body != tc.body {
				t.Fatalf("%s body = %q, want %q", tc.name, body, tc.body)
			}
		})
	}
}

// TestBlobShowsAPictureInsteadOfABinaryNote: a raster image has no source worth
// reading, so the picture is the file. An SVG is text, so it keeps its source
// view and previews only when asked, the same way a markdown file does.
func TestBlobShowsAPictureInsteadOfABinaryNote(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"img/shot.png": png,
		// A GIF begins with ASCII, so its bytes are valid UTF-8; it is still a
		// picture and must not be mistaken for a source file.
		"img/tiny.gif": "GIF89a-payload",
		"logo.svg":     `<svg xmlns="http://www.w3.org/2000/svg"></svg>`,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	code, page := f.get("/" + f.repo + "/blob/main/img/tiny.gif")
	if code != http.StatusOK {
		t.Fatalf("gif blob = %d", code)
	}
	if !strings.Contains(page, `class="media-preview"`) {
		t.Fatalf("a GIF that is valid UTF-8 was treated as source:\n%s", page)
	}

	code, page = f.get("/" + f.repo + "/blob/main/img/shot.png")
	if code != http.StatusOK {
		t.Fatalf("png blob = %d", code)
	}
	if !strings.Contains(page, `class="media-preview"`) ||
		!strings.Contains(page, `src="/demo/raw/main/img/shot.png"`) {
		t.Fatalf("png blob does not show the picture:\n%s", page)
	}
	if strings.Contains(page, "Binary file") {
		t.Fatalf("png blob still says it is a binary file:\n%s", page)
	}

	code, page = f.get("/" + f.repo + "/blob/main/logo.svg")
	if code != http.StatusOK {
		t.Fatalf("svg blob = %d", code)
	}
	if !strings.Contains(page, `href="/demo/blob/main/logo.svg?preview=1"`) {
		t.Fatalf("svg source view has no preview toggle:\n%s", page)
	}
	if strings.Contains(page, `class="media-preview"`) {
		t.Fatalf("svg source view rendered the picture by default:\n%s", page)
	}

	code, page = f.get("/" + f.repo + "/blob/main/logo.svg?preview=1")
	if code != http.StatusOK {
		t.Fatalf("svg preview = %d", code)
	}
	if !strings.Contains(page, `class="media-preview"`) ||
		!strings.Contains(page, `src="/demo/raw/main/logo.svg"`) {
		t.Fatalf("svg preview does not show the picture:\n%s", page)
	}
}

// TestCommitDiffShowsBothSidesOfAnImage: git calls a changed PNG binary and
// prints no hunks, but both blobs still exist at the parent and the commit, so
// the diff can show what changed instead of saying "use git show".
func TestCommitDiffShowsBothSidesOfAnImage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"img/shot.png": png + "one"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	old := revParse(t, work, "HEAD")

	if err := os.WriteFile(filepath.Join(work, "img/shot.png"), []byte(png+"two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "commit", "-qam", "change the picture"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	newCommit := revParse(t, work, "HEAD")

	code, page := f.get("/" + f.repo + "/commit/" + newCommit + "/img/shot.png")
	if code != http.StatusOK {
		t.Fatalf("commit page = %d", code)
	}
	if !strings.Contains(page, `class="media-diff"`) {
		t.Fatalf("the diff has no picture panes:\n%s", page)
	}
	for _, want := range []string{
		`src="/demo/raw/` + old + `/img/shot.png"`,
		`src="/demo/raw/` + newCommit + `/img/shot.png"`,
		">before<",
		">after<",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the diff is missing %s:\n%s", want, page)
		}
	}
	if strings.Contains(page, "Binary file: no line diff to show") {
		t.Fatalf("the diff still calls the picture a binary file:\n%s", page)
	}
}

// TestCompareShowsBothSidesOfAnImage: a three-dot compare diffs from the merge
// base, so that is the commit the old picture has to be read at.
func TestCompareShowsBothSidesOfAnImage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"img/shot.png": png + "one"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	old := revParse(t, work, "HEAD")

	if _, errs, err := runGit(t, work, "checkout", "-qb", "feature"); err != nil {
		t.Fatalf("checkout: %s", errs)
	}
	if err := os.WriteFile(filepath.Join(work, "img/shot.png"), []byte(png+"two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "commit", "-qam", "change the picture"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "feature:refs/heads/feature"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	head := revParse(t, work, "HEAD")

	code, page := f.get("/" + f.repo + "/compare?base=main&head=feature")
	if code != http.StatusOK {
		t.Fatalf("compare = %d", code)
	}
	for _, want := range []string{
		`src="/demo/raw/` + old + `/img/shot.png"`,
		`src="/demo/raw/` + head + `/img/shot.png"`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the compare is missing %s:\n%s", want, page)
		}
	}
}

// TestRequestFilesShowsBothSidesOfAnImage: an open request's range is resolved
// to the commits behind it, so the Files tab can show the picture the branch
// changes.
func TestRequestFilesShowsBothSidesOfAnImage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	base := workRepo(t, map[string]string{"img/shot.png": png + "one"})
	if _, errs, err := f.git(base, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	feature, _ := f.cloneWithChange(t, map[string]string{"img/shot.png": png + "two"}, "change the picture")
	if _, errs, err := f.git(feature, "push", f.sshURL(f.repo), "HEAD:refs/heads/feature"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	sess, cookie := f.browserSession(t, f.ownerID)
	resp, body := f.browserPost(t, "/"+f.repo+"/changes", cookie, url.Values{
		"csrf": {sess.CSRF}, "title": {"Change the picture"}, "body": {"body\n"},
		"base": {"main"}, "head": {"feature"},
	})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create change: %d\n%s", resp.StatusCode, body)
	}
	id := strings.TrimPrefix(resp.Header.Get("Location"), "/"+f.repo+"/changes/")

	resp, page := f.browserGet(t, "/"+f.repo+"/changes/"+id+"/files/img/shot.png", cookie)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("files tab = %d", resp.StatusCode)
	}
	if !strings.Contains(page, `class="media-diff"`) {
		t.Fatalf("the request diff has no picture panes:\n%s", page)
	}
	if strings.Count(page, `src="/demo/raw/`) != 2 {
		t.Fatalf("the request diff does not show both sides:\n%s", page)
	}
	for _, want := range []string{">before<", ">after<"} {
		if !strings.Contains(page, want) {
			t.Fatalf("the request diff is missing %s:\n%s", want, page)
		}
	}
}

func revParse(t *testing.T, dir, rev string) string {
	t.Helper()
	out, errs, err := runGit(t, dir, "rev-parse", rev)
	if err != nil {
		t.Fatalf("rev-parse %s: %v: %s", rev, err, errs)
	}
	return strings.TrimSpace(out)
}

// binaryModel is not valid UTF-8, which is what the server reads to decide that
// a model has no source view. Nothing decodes it.
const binaryModel = "\xff\x00\x01binary model"

func TestRawServesModelsWithTheirType(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"parts/part.stl":  binaryModel,
		"parts/part.obj":  "# a text model\nv 0 0 0\n",
		"parts/scene.glb": binaryModel,
		"parts/part.3mf":  binaryModel,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	cases := []struct{ name, wantType string }{
		{"parts/part.stl", "model/stl"},
		{"parts/part.obj", "model/obj"},
		{"parts/scene.glb", "model/gltf-binary"},
		{"parts/part.3mf", "model/3mf"},
	}
	for _, tc := range cases {
		resp, _ := getWithHeaders(t, f.http.URL+"/"+f.repo+"/raw/main/"+tc.name)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d", tc.name, resp.StatusCode)
		}
		if got := resp.Header.Get("Content-Type"); got != tc.wantType {
			t.Fatalf("%s Content-Type = %q, want %q", tc.name, got, tc.wantType)
		}
		if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s nosniff = %q", tc.name, got)
		}
	}
}

// TestBlobShowsAModelPreview: a binary model is the mesh, like a raster image is
// the picture. A text model (OBJ, glTF, ASCII STL) keeps its source view and
// previews only when asked, the same way markdown does.
func TestBlobShowsAModelPreview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{
		"parts/bracket.stl": binaryModel,
		"parts/part.obj":    "# a text model\nv 0 0 0\n",
		"parts/scene.glb":   binaryModel,
	})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}

	for _, tc := range []struct{ name, format string }{
		{"parts/bracket.stl", "stl"},
		{"parts/scene.glb", "glb"},
	} {
		code, page := f.get("/" + f.repo + "/blob/main/" + tc.name)
		if code != http.StatusOK {
			t.Fatalf("%s blob = %d", tc.name, code)
		}
		if !strings.Contains(page, `class="model-viewer"`) ||
			!strings.Contains(page, `data-format="`+tc.format+`"`) ||
			!strings.Contains(page, `data-model="/demo/raw/main/`+tc.name+`"`) {
			t.Fatalf("%s blob does not mount the viewer:\n%s", tc.name, page)
		}
		if !strings.Contains(page, "Download") {
			t.Fatalf("%s blob has no fallback download:\n%s", tc.name, page)
		}
		if strings.Contains(page, "Binary file") {
			t.Fatalf("%s blob still says it is a binary file:\n%s", tc.name, page)
		}
	}

	code, page := f.get("/" + f.repo + "/blob/main/parts/part.obj")
	if code != http.StatusOK {
		t.Fatalf("obj blob = %d", code)
	}
	if !strings.Contains(page, `href="/demo/blob/main/parts/part.obj?preview=1"`) {
		t.Fatalf("a text model has no preview toggle:\n%s", page)
	}
	if strings.Contains(page, `class="model-viewer"`) {
		t.Fatalf("a text model rendered the viewer by default:\n%s", page)
	}

	code, page = f.get("/" + f.repo + "/blob/main/parts/part.obj?preview=1")
	if code != http.StatusOK {
		t.Fatalf("obj preview = %d", code)
	}
	if !strings.Contains(page, `class="model-viewer"`) ||
		!strings.Contains(page, `data-format="obj"`) ||
		!strings.Contains(page, `data-model="/demo/raw/main/parts/part.obj"`) {
		t.Fatalf("the obj preview does not mount the viewer:\n%s", page)
	}
}

func TestCommitDiffShowsBothSidesOfAModel(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"parts/bracket.stl": binaryModel + "one"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	old := revParse(t, work, "HEAD")

	if err := os.WriteFile(filepath.Join(work, "parts/bracket.stl"), []byte(binaryModel+"two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "commit", "-qam", "change the model"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	newCommit := revParse(t, work, "HEAD")

	code, page := f.get("/" + f.repo + "/commit/" + newCommit + "/parts/bracket.stl")
	if code != http.StatusOK {
		t.Fatalf("commit page = %d", code)
	}
	for _, want := range []string{
		`class="media-diff"`,
		`data-model="/demo/raw/` + old + `/parts/bracket.stl"`,
		`data-model="/demo/raw/` + newCommit + `/parts/bracket.stl"`,
		`data-format="stl"`,
		">before<",
		">after<",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("the diff is missing %s:\n%s", want, page)
		}
	}
	if strings.Contains(page, "Binary file: no line diff to show") {
		t.Fatalf("the diff still calls the model a binary file:\n%s", page)
	}
}

// The viewer and its vendor bundle are embedded static assets, so the module
// import in app.js has somewhere to land.
func TestModelViewerAssetsAreServed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	for _, tc := range []struct{ path, want string }{
		{"/-/static/models/model-viewer.js", "export const upgrade"},
		{"/-/static/models/three.bundle.js", "three.js"},
	} {
		resp, body := getWithHeaders(t, f.http.URL+tc.path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d", tc.path, resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "javascript") {
			t.Fatalf("%s Content-Type = %q, want JavaScript", tc.path, ct)
		}
		if !strings.Contains(body, tc.want) {
			t.Fatalf("%s does not look like the asset it names", tc.path)
		}
	}
}

package web

import "testing"

// The type decides whether a browser treats a blob as a document, so only the
// image extensions are named and everything else stays text or a model type no
// browser renders.
func TestRawContentTypeAllowsOnlyMedia(t *testing.T) {
	t.Parallel()
	cases := []struct{ path, want string }{
		{"shot.png", "image/png"},
		{"SHOT.PNG", "image/png"},
		{"photo.jpeg", "image/jpeg"},
		{"photo.jpg", "image/jpeg"},
		{"anim.gif", "image/gif"},
		{"shot.webp", "image/webp"},
		{"shot.avif", "image/avif"},
		{"shot.bmp", "image/bmp"},
		{"favicon.ico", "image/x-icon"},
		{"logo.svg", "image/svg+xml"},
		{"part.stl", "model/stl"},
		{"part.obj", "model/obj"},
		{"scene.gltf", "model/gltf+json"},
		{"scene.glb", "model/gltf-binary"},
		{"part.3mf", "model/3mf"},
		{"page.html", "text/plain; charset=utf-8"},
		{"notes.txt", "text/plain; charset=utf-8"},
		{"README", "text/plain; charset=utf-8"},
		{"script.js", "text/plain; charset=utf-8"},
	}
	for _, tc := range cases {
		if got := rawContentType(tc.path); got != tc.want {
			t.Errorf("rawContentType(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

// The viewer has a loader for each format it claims, and the server names the
// one the browser must use.
func TestModelFormats(t *testing.T) {
	t.Parallel()
	cases := []struct{ path, format string }{
		{"part.stl", "stl"},
		{"PART.STL", "stl"},
		{"part.obj", "obj"},
		{"scene.gltf", "gltf"},
		{"scene.glb", "glb"},
		{"part.3mf", "3mf"},
	}
	for _, tc := range cases {
		if !isModel(tc.path) {
			t.Errorf("isModel(%q) = false", tc.path)
		}
		if got := modelFormat(tc.path); got != tc.format {
			t.Errorf("modelFormat(%q) = %q, want %q", tc.path, got, tc.format)
		}
	}
	for _, path := range []string{"shot.png", "page.html", "notes.txt"} {
		if isModel(path) {
			t.Errorf("isModel(%q) = true", path)
		}
	}
}

// A diff file names a commit for each side, not a range: the raw route resolves
// one revision. A side that does not exist, or has nothing to show, has no URL.
func TestDiffFileMedia(t *testing.T) {
	t.Parallel()
	modified := diffFile{
		Repo: "demo", OldRef: "abc", NewRef: "def",
		OldPath: "img/before.png", NewPath: "img/after.png",
	}
	if got, want := modified.OldMedia().Src, "/demo/raw/abc/img/before.png"; got != want {
		t.Fatalf("old src = %q, want %q", got, want)
	}
	if got, want := modified.NewMedia().Src, "/demo/raw/def/img/after.png"; got != want {
		t.Fatalf("new src = %q, want %q", got, want)
	}
	if modified.OldMedia().Model {
		t.Fatal("a picture was reported as a model")
	}

	models := diffFile{
		Repo: "demo", OldRef: "abc", NewRef: "def",
		OldPath: "parts/bracket.stl", NewPath: "parts/bracket.3mf",
	}
	if old := models.OldMedia(); old.Src != "/demo/raw/abc/parts/bracket.stl" ||
		!old.Model || old.Format != "stl" {
		t.Fatalf("old model = %+v", old)
	}
	if next := models.NewMedia(); next.Src != "/demo/raw/def/parts/bracket.3mf" ||
		!next.Model || next.Format != "3mf" {
		t.Fatalf("new model = %+v", next)
	}

	deleted := diffFile{Repo: "demo", OldRef: "abc", NewRef: "def", OldPath: "img/shot.png"}
	if got := deleted.NewMedia().Src; got != "" {
		t.Fatalf("new src of a deletion = %q, want none", got)
	}
	if got, want := deleted.OldMedia().Src, "/demo/raw/abc/img/shot.png"; got != want {
		t.Fatalf("deleted src = %q, want %q", got, want)
	}

	text := diffFile{Repo: "demo", OldRef: "abc", NewRef: "def", OldPath: "a.txt", NewPath: "a.txt"}
	if got := text.OldMedia().Src; got != "" {
		t.Fatalf("text file src = %q, want none", got)
	}

	unknown := diffFile{Repo: "demo", OldPath: "img/shot.png", NewPath: "img/shot.png"}
	if got := unknown.OldMedia().Src; got != "" {
		t.Fatalf("src without a commit = %q, want none", got)
	}
}

// A branch name with a slash is one URL segment, like every other link the code
// browser builds.
func TestDiffFileMediaEscapesTheRef(t *testing.T) {
	t.Parallel()
	f := diffFile{Repo: "demo", OldRef: "feat/tree", OldPath: "parts/bracket.stl"}
	if got, want := f.OldMedia().Src, "/demo/raw/feat%2Ftree/parts/bracket.stl"; got != want {
		t.Fatalf("src = %q, want %q", got, want)
	}
}

func TestDiffHasMedia(t *testing.T) {
	t.Parallel()
	if !diffHasMedia([]diffFile{{NewPath: "a.txt"}, {OldPath: "b.png"}}) {
		t.Fatal("a changed picture was not noticed")
	}
	if !diffHasMedia([]diffFile{{NewPath: "a.txt"}, {NewPath: "b.stl"}}) {
		t.Fatal("a changed model was not noticed")
	}
	if diffHasMedia([]diffFile{{NewPath: "a.txt"}, {NewPath: "b.md"}}) {
		t.Fatal("text files were reported as media")
	}
}

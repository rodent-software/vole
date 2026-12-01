package web

import (
	"strings"
	"testing"
)

// A relative link in a file has to be resolved the way a reader expects: against
// the directory the file lives in, not against the URL the page happens to be
// served from. The overview page and the code browser serve the same README from
// different addresses, so getting this wrong breaks both.
func TestDocHrefResolvesAgainstTheDocument(t *testing.T) {
	t.Parallel()
	root := treeDoc{Repo: "demo", Ref: "main", Path: "README.md"}
	guide := treeDoc{Repo: "demo", Ref: "main", Path: "docs/guide.md"}
	feature := treeDoc{Repo: "demo", Ref: "feat/tree", Path: "README.md"}
	loose := treeDoc{Repo: "demo"}

	cases := []struct {
		name  string
		doc   treeDoc
		dest  string
		image bool
		want  string
		ok    bool
	}{
		{
			name: "markdown opens rendered", doc: root, dest: "docs/guide.md",
			want: "/demo/blob/main/docs/guide.md?preview=1", ok: true,
		},
		{
			name: "fragment follows the preview flag", doc: root, dest: "docs/guide.md#using-it",
			want: "/demo/blob/main/docs/guide.md?preview=1#using-it", ok: true,
		},
		{
			name: "other files open as source", doc: root, dest: "LICENSE",
			want: "/demo/blob/main/LICENSE", ok: true,
		},
		{
			name: "nested non-markdown", doc: root, dest: ".vole/workflows/verify.yaml",
			want: "/demo/blob/main/.vole/workflows/verify.yaml", ok: true,
		},
		{
			name: "a directory opens the tree", doc: root, dest: "docs/",
			want: "/demo/tree/main/docs", ok: true,
		},
		{
			name: "the document's own directory", doc: guide, dest: "./",
			want: "/demo/tree/main/docs", ok: true,
		},
		{
			name: "the repository root", doc: root, dest: "./",
			want: "/demo/source?ref=main", ok: true,
		},
		{
			name: "parent climbs one level", doc: guide, dest: "../LICENSE",
			want: "/demo/blob/main/LICENSE", ok: true,
		},
		{
			name: "climbing stops at the root", doc: guide, dest: "../../../LICENSE",
			want: "/demo/blob/main/LICENSE", ok: true,
		},
		{
			name: "a sibling from a subdirectory", doc: guide, dest: "sibling.md",
			want: "/demo/blob/main/docs/sibling.md?preview=1", ok: true,
		},
		{
			name: "images point at raw", doc: root, dest: "img/shot.png", image: true,
			want: "/demo/raw/main/img/shot.png", ok: true,
		},
		{
			name: "images resolve against their own file", doc: guide, dest: "shot.png", image: true,
			want: "/demo/raw/main/docs/shot.png", ok: true,
		},
		{
			name: "a ref with a slash stays one segment", doc: feature, dest: "LICENSE",
			want: "/demo/blob/feat%2Ftree/LICENSE", ok: true,
		},

		// Everything below already names somewhere, so the document does not get
		// to reinterpret it.
		{name: "scheme", doc: root, dest: "https://example.com/x"},
		{name: "mailto", doc: root, dest: "mailto:someone@example.com"},
		{name: "protocol relative", doc: root, dest: "//example.com/x"},
		{name: "site absolute", doc: root, dest: "/demo/issues/01M5JR2JK29KKMAA1T9MDNTPE1"},
		{name: "same document anchor", doc: root, dest: "#why-vole"},
		{name: "same document query", doc: root, dest: "?preview=1"},
		{name: "empty", doc: root, dest: ""},
		{name: "not in a tree", doc: loose, dest: "docs/guide.md"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := docHref(tc.doc, tc.dest, tc.image)
			if ok != tc.ok {
				t.Fatalf("docHref(%q) ok = %v, want %v", tc.dest, ok, tc.ok)
			}
			if got != tc.want {
				t.Fatalf("docHref(%q) = %q, want %q", tc.dest, got, tc.want)
			}
		})
	}
}

// The instance introduction lives in the instance repository, but the only
// files that repository serves are the assets. A relative destination that names
// one has to come out as the URL the asset route answers, or a picture in the
// landing page is a broken image.
func TestInstanceIntroResolvesAssets(t *testing.T) {
	t.Parallel()
	w := newTestWeb(t)
	got := string(w.renderInstanceMarkdown("![logo](assets/logo.png)\n\n" +
		"![climb](../assets/dark/logo.png)\n\n" +
		"[style](assets/site.css?v=2#top)\n\n" +
		"[readme](../README.md)\n\n" +
		"![remote](https://example.com/logo.png)\n"))
	for _, want := range []string{
		`src="/-/static/custom/assets/logo.png"`,
		`src="/-/static/custom/assets/dark/logo.png"`,
		`href="/-/static/custom/assets/site.css?v=2#top"`,
		`href="../README.md"`,
		`src="https://example.com/logo.png"`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("intro is missing %q:\n%s", want, got)
		}
	}
}

// A body may name an entity by its durable ULID or by its `#42` alias. Both link,
// and the alias goes to the kind-agnostic route because only the server can say
// whether a number names an issue or a change request.
func TestCrossReferencesLinkBothForms(t *testing.T) {
	t.Parallel()
	const id = "01M5JR2JK29KKMAA1T9MDNTPBP"
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "ulid",
			in:   "fixed in #" + id + "\n",
			want: "fixed in [#" + id + "](/demo/issues/" + id + ")\n",
		},
		{
			name: "number",
			in:   "see #42 for the reason\n",
			want: "see [#42](/demo/n/42) for the reason\n",
		},
		{
			name: "number at end of line",
			in:   "closes #7",
			want: "closes [#7](/demo/n/7)",
		},
		{
			name: "inside a fence is literal",
			in:   "```\n#42\n```\n",
			want: "```\n#42\n```\n",
		},
		{
			name: "a heading is not a reference",
			in:   "# 42 things\n",
			want: "# 42 things\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := linkCrossReferences("demo", tc.in); got != tc.want {
				t.Fatalf("linkCrossReferences(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// The instance introduction has no repository, so a `#42` in it must stay the
// text it was written as. Linking it would produce //n/42, which is a page
// that cannot exist, and it is the kind of broken link only a reader notices.
func TestInstanceIntroIsNotLinkedIntoARepository(t *testing.T) {
	t.Parallel()
	w := newTestWeb(t)
	got := string(w.renderInstanceMarkdown("# Welcome\n\nSee #42 and @keenan.\n\n<script>alert(1)</script>\n"))
	for _, want := range []string{"<h1>Welcome</h1>", "#42", "@keenan"} {
		if !strings.Contains(got, want) {
			t.Fatalf("intro is missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"<script", "//"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("intro contains %q:\n%s", unwanted, got)
		}
	}
}

// A README that names a 3D model is showing the model, not asking for an image.
// The bytes are a mesh, so an <img> is a broken image; the path becomes the same
// viewer host the code browser writes, with the download link a reader without
// JavaScript keeps.
func TestMarkdownRendersAModelAsAPreview(t *testing.T) {
	t.Parallel()
	w := &Web{}
	doc := treeDoc{Repo: "demo", Ref: "main", Path: "README.md"}
	got := string(w.renderTreeMarkdown(doc, "# Rack\n\n"+
		"![An assembled rack](assets/example-rack.stl)\n\n"+
		"Inline ![a wall](parts/wall.obj?raw=1) here.\n\n"+
		"![shot](img/shot.png)\n"))
	for _, want := range []string{
		`<span class="model-viewer" data-model="/demo/raw/main/assets/example-rack.stl" data-format="stl" data-title="An assembled rack">`,
		`<span class="model-fallback"><a href="/demo/raw/main/assets/example-rack.stl"`,
		"Download example-rack.stl</a>",
		`data-model="/demo/raw/main/parts/wall.obj?raw=1" data-format="obj" data-title="a wall"`,
		`<img src="/demo/raw/main/img/shot.png" alt="shot">`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("markdown is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "example-rack.stl\" alt=") {
		t.Fatalf("a model was rendered as an image:\n%s", got)
	}
}

// A body with no place in a tree has no raw route to fetch, so a model path in it
// stays the image it was written as rather than becoming a viewer that cannot
// load. The same is true of the instance introduction, whose assets are not
// served with a model's type.
func TestMarkdownKeepsAModelImageWithoutATree(t *testing.T) {
	t.Parallel()
	w := newTestWeb(t)
	for _, got := range []string{
		string(w.renderTreeMarkdown(treeDoc{Repo: "demo"}, "![rack](assets/rack.stl)\n")),
		string(w.renderInstanceMarkdown("![rack](assets/rack.stl)\n")),
	} {
		if !strings.Contains(got, "<img ") {
			t.Fatalf("a document without a tree lost its image:\n%s", got)
		}
		if strings.Contains(got, "model-viewer") {
			t.Fatalf("a document without a tree rendered a viewer:\n%s", got)
		}
	}
}

// The viewer host is the one classed element the renderer writes, so the policy
// has to admit it. It admits the shape and nothing else: a reader's own class is
// still stripped, and a viewer cannot be pointed off the instance. goldmark
// drops raw HTML before this runs, so this is the second line of defence.
func TestViewerPolicyAdmitsOnlyItsOwnShape(t *testing.T) {
	t.Parallel()
	got := sanitizer.Sanitize(`<div class="topnav">mine</div>` +
		`<span class="model-viewer" data-model="//evil.invalid/rack.stl" data-format="exe">bad</span>` +
		`<span class="model-viewer" data-model="/demo/raw/main/rack.stl" data-format="stl">fine</span>`)
	if strings.Contains(got, `class="topnav"`) {
		t.Fatalf("a class other than the viewer's survived:\n%s", got)
	}
	for _, unwanted := range []string{"evil.invalid", `data-format="exe"`} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("the policy admitted %q:\n%s", unwanted, got)
		}
	}
	if !strings.Contains(got, `data-model="/demo/raw/main/rack.stl" data-format="stl"`) {
		t.Fatalf("the viewer host was dropped:\n%s", got)
	}
}

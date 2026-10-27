package web

import "testing"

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
			want: "/r/demo/blob/main/docs/guide.md?preview=1", ok: true,
		},
		{
			name: "fragment follows the preview flag", doc: root, dest: "docs/guide.md#using-it",
			want: "/r/demo/blob/main/docs/guide.md?preview=1#using-it", ok: true,
		},
		{
			name: "other files open as source", doc: root, dest: "LICENSE",
			want: "/r/demo/blob/main/LICENSE", ok: true,
		},
		{
			name: "nested non-markdown", doc: root, dest: ".vole/workflows/verify.yaml",
			want: "/r/demo/blob/main/.vole/workflows/verify.yaml", ok: true,
		},
		{
			name: "a directory opens the tree", doc: root, dest: "docs/",
			want: "/r/demo/tree/main/docs", ok: true,
		},
		{
			name: "the document's own directory", doc: guide, dest: "./",
			want: "/r/demo/tree/main/docs", ok: true,
		},
		{
			name: "the repository root", doc: root, dest: "./",
			want: "/r/demo/code?ref=main", ok: true,
		},
		{
			name: "parent climbs one level", doc: guide, dest: "../LICENSE",
			want: "/r/demo/blob/main/LICENSE", ok: true,
		},
		{
			name: "climbing stops at the root", doc: guide, dest: "../../../LICENSE",
			want: "/r/demo/blob/main/LICENSE", ok: true,
		},
		{
			name: "a sibling from a subdirectory", doc: guide, dest: "sibling.md",
			want: "/r/demo/blob/main/docs/sibling.md?preview=1", ok: true,
		},
		{
			name: "images point at raw", doc: root, dest: "img/shot.png", image: true,
			want: "/r/demo/raw/main/img/shot.png", ok: true,
		},
		{
			name: "images resolve against their own file", doc: guide, dest: "shot.png", image: true,
			want: "/r/demo/raw/main/docs/shot.png", ok: true,
		},
		{
			name: "a ref with a slash stays one segment", doc: feature, dest: "LICENSE",
			want: "/r/demo/blob/feat%2Ftree/LICENSE", ok: true,
		},

		// Everything below already names somewhere, so the document does not get
		// to reinterpret it.
		{name: "scheme", doc: root, dest: "https://example.com/x"},
		{name: "mailto", doc: root, dest: "mailto:someone@example.com"},
		{name: "protocol relative", doc: root, dest: "//example.com/x"},
		{name: "site absolute", doc: root, dest: "/r/demo/issues/01M5JR2JK29KKMAA1T9MDNTPE1"},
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

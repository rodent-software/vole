package instancerepo

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rodent-software/vole/core/git"
)

func seed(t *testing.T, files map[string][]byte) (*git.Repo, string) {
	t.Helper()
	dir := t.TempDir()
	if err := git.InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(dir)
	tree, err := git.WriteFlatTree(g, files)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTreeAs(tree, "", "seed", "test")
	if err != nil {
		t.Fatal(err)
	}
	return g, commit
}

func TestLoadPicksOnlyTheFixedPaths(t *testing.T) {
	t.Parallel()
	g, commit := seed(t, map[string][]byte{
		"profile/README.md":         []byte("# Public"),
		"profile/private/README.md": []byte("# Private"),
		"profile/custom.css":        []byte("body {}"),
		"profile/favicon.svg":       []byte("<svg/>"),
		"profile/notes.md":          []byte("ignored"),
		"assets/logo.png":           []byte("PNG"),
		"assets/readme.txt":         []byte("not an asset"),
		"README.md":                 []byte("notes"),
	})
	snap, err := load(g, commit)
	if err != nil {
		t.Fatal(err)
	}
	if string(snap.Readme) != "# Public" || string(snap.PrivateReadme) != "# Private" {
		t.Fatalf("readmes = %q / %q", snap.Readme, snap.PrivateReadme)
	}
	if string(snap.CSS) != "body {}" || string(snap.Favicon) != "<svg/>" {
		t.Fatalf("css/favicon = %q / %q", snap.CSS, snap.Favicon)
	}
	if len(snap.Assets) != 1 || string(snap.Assets["logo.png"].Body) != "PNG" {
		t.Fatalf("assets = %+v", snap.Assets)
	}
}

func TestLoadReadsThemesInManifestOrder(t *testing.T) {
	t.Parallel()
	g, commit := seed(t, map[string][]byte{
		"profile/custom.css": []byte(":root[data-theme] { --radius: 2px; }"),
		"profile/themes/index.json": []byte(`{"themes":[
			{"id":"acme-ocean","name":"Acme Ocean"},
			{"id":"acme-paper","name":"Acme Paper"}
		]}`),
		"profile/themes/acme-ocean.css": []byte(`:root[data-theme="acme-ocean"] { color-scheme: dark; }`),
		"profile/themes/acme-paper.css": []byte(`:root[data-theme="acme-paper"] { color-scheme: light; }`),
		"profile/themes/unlisted.css":   []byte("ignored"),
	})
	snap, err := load(g, commit)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Themes) != 2 {
		t.Fatalf("themes = %+v, want two", snap.Themes)
	}
	if snap.Themes[0].ID != "acme-ocean" || snap.Themes[0].Name != "Acme Ocean" ||
		!strings.Contains(string(snap.Themes[0].CSS), `data-theme="acme-ocean"`) {
		t.Fatalf("first theme = %+v", snap.Themes[0])
	}
	if snap.Themes[1].ID != "acme-paper" || snap.Themes[1].Name != "Acme Paper" {
		t.Fatalf("second theme = %+v", snap.Themes[1])
	}
	if string(snap.CSS) != ":root[data-theme] { --radius: 2px; }" {
		t.Fatalf("custom.css = %q", snap.CSS)
	}
}

func TestLoadRejectsABadThemeManifest(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string][]byte{
		"invalid json": {
			"profile/themes/index.json": []byte(`{"themes":[}`),
		},
		"duplicate id": {
			"profile/themes/index.json": []byte(`{"themes":[{"id":"acme","name":"A"},{"id":"acme","name":"B"}]}`),
			"profile/themes/acme.css":   []byte("body {}"),
		},
		"reserved id": {
			"profile/themes/index.json":          []byte(`{"themes":[{"id":"everforest-dark","name":"Not Everforest"}]}`),
			"profile/themes/everforest-dark.css": []byte("body {}"),
		},
		"missing stylesheet": {
			"profile/themes/index.json": []byte(`{"themes":[{"id":"acme","name":"Acme"}]}`),
		},
		"invalid id": {
			"profile/themes/index.json":     []byte(`{"themes":[{"id":"Acme Ocean","name":"Acme"}]}`),
			"profile/themes/Acme Ocean.css": []byte("body {}"),
		},
		"empty name": {
			"profile/themes/index.json": []byte(`{"themes":[{"id":"acme","name":"  "}]}`),
			"profile/themes/acme.css":   []byte("body {}"),
		},
	}
	for name, files := range cases {
		name, files := name, files
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g, commit := seed(t, files)
			if _, err := load(g, commit); err == nil {
				t.Fatal("load accepted a bad theme manifest")
			}
		})
	}
}

func TestLoadRejectsAnOversizedFile(t *testing.T) {
	t.Parallel()
	g, commit := seed(t, map[string][]byte{
		"assets/big.png": bytes.Repeat([]byte("x"), maxFileBytes+1),
	})
	if _, err := load(g, commit); err == nil || !strings.Contains(err.Error(), "over the") {
		t.Fatalf("oversized asset = %v", err)
	}
}

func TestAllowedAsset(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"assets/logo.png": true, "assets/logo.PNG": true, "assets/font.woff2": true,
		"assets/icon.svg": true, "assets/site.css": true,
		"assets/app.js": false, "assets/page.html": false, "assets/x.mjs": false,
		"assets/notes.txt": false, "assets/archive.zip": false,
	}
	for name, want := range cases {
		if got := allowedAsset(name); got != want {
			t.Fatalf("allowedAsset(%q) = %v, want %v", name, got, want)
		}
	}
}

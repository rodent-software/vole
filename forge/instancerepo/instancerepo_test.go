package instancerepo

import (
	"bytes"
	"strings"
	"testing"

	"rodent.software/vole/core/git"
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
		"profile/themes/acme.css":   []byte(":root {}"),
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

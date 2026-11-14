package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func siteWithFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestCollectArtifactFiles covers the expansion a job's declaration goes through in
// the checkout: one segment at a time, .git excluded, and a pattern that matches
// nothing is an error rather than an empty artifact list.
func TestCollectArtifactFiles(t *testing.T) {
	root := siteWithFiles(t, map[string]string{
		"dist/tool-linux":  "binary\n",
		"dist/NOTES.txt":   "notes\n",
		"dist/sub/deep.md": "deep\n",
		"other/tool-linux": "a different binary\n",
		".git/config":      "[core]\n",
	})

	files, err := collectArtifactFiles(root, []string{"dist/*"})
	if err != nil {
		t.Fatalf("dist/*: %v", err)
	}
	// One segment: dist/sub is a directory, so it is not published as a file.
	if len(files) != 2 || files[0].Name != "NOTES.txt" || files[1].Name != "tool-linux" {
		t.Fatalf("dist/* matched %+v", files)
	}
	if files[1].Path != "dist/tool-linux" {
		t.Fatalf("path = %q, want dist/tool-linux", files[1].Path)
	}

	// A pattern that matches nothing is the failure a declaration exists to catch.
	if _, err := collectArtifactFiles(root, []string{"build/*"}); err == nil {
		t.Fatal("a pattern matching nothing was accepted")
	} else if !strings.Contains(err.Error(), "build/*") {
		t.Fatalf("the error does not name the pattern: %v", err)
	}

	// The checkout's own repository is not an output.
	if _, err := collectArtifactFiles(root, []string{".git/*"}); err == nil {
		t.Fatal(".git was treated as an artifact directory")
	}

	// Two files with one base name would collide as downloads; say so instead of
	// publishing whichever the walk reached first. A nested pattern is the way to
	// keep both.
	if _, err := collectArtifactFiles(root, []string{"dist/tool-linux", "other/tool-linux"}); err == nil {
		t.Fatal("two files were published under one name")
	} else if !strings.Contains(err.Error(), "tool-linux") {
		t.Fatalf("the error does not name the collision: %v", err)
	}
}

func TestCollectArtifactFilesDirectory(t *testing.T) {
	root := siteWithFiles(t, map[string]string{
		"dist/apt/Packages":            "packages\n",
		"dist/yum/repodata/repomd.xml": "repomd\n",
		"dist/vole-linux-amd64":        "binary\n",
	})

	// A directory declaration publishes its tree relative to the directory.
	files, err := collectArtifactFiles(root, []string{"dist"})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(files))
	for i, f := range files {
		got[i] = f.Name
	}
	want := []string{"apt/Packages", "vole-linux-amd64", "yum/repodata/repomd.xml"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("dist = %v, want %v", got, want)
	}

	// The directory named on the command line is the root, so dist/apt is flat.
	files, err = collectArtifactFiles(root, []string{"dist/apt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name != "Packages" {
		t.Fatalf("dist/apt = %+v", files)
	}

	// A directory with no regular files is the same failure as a glob that
	// matches nothing.
	empty := t.TempDir()
	if err := os.Mkdir(filepath.Join(empty, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := collectArtifactFiles(empty, []string{"dist"}); err == nil {
		t.Fatal("an empty directory was accepted")
	}
}

func TestCollectArtifactFilesKeepsATree(t *testing.T) {
	root := siteWithFiles(t, map[string]string{
		"dist/apt/Packages":            "packages\n",
		"dist/apt/Packages.gz":         "gz\n",
		"dist/yum/repodata/repomd.xml": "repomd\n",
		"dist/apt/vole.deb":            "deb\n",
	})

	// The static prefix is the segments before the first glob: dist/*/* keeps
	// one directory level, so apt and yum stay distinct.
	files, err := collectArtifactFiles(root, []string{"dist/*/*"})
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(files))
	for i, f := range files {
		got[i] = f.Name
	}
	want := []string{"apt/Packages", "apt/Packages.gz", "apt/vole.deb"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("dist/*/* = %v, want %v", got, want)
	}

	// A deeper pattern describes a deeper tree.
	files, err = collectArtifactFiles(root, []string{"dist/*/*/*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].Name != "yum/repodata/repomd.xml" {
		t.Fatalf("dist/*/*/* = %+v", files)
	}

	// A pattern rooted in one directory keeps that directory out of the target.
	files, err = collectArtifactFiles(root, []string{"dist/apt/*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 || files[0].Name != "Packages" {
		t.Fatalf("dist/apt/* = %+v", files)
	}
}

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
	// publishing whichever the walk reached first.
	if _, err := collectArtifactFiles(root, []string{"dist/tool-linux", "other/tool-linux"}); err == nil {
		t.Fatal("two files were published under one name")
	} else if !strings.Contains(err.Error(), "tool-linux") {
		t.Fatalf("the error does not name the collision: %v", err)
	}
}

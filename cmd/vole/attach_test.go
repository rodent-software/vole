package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func attachTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func targets(files []attachFile) []string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.target
	}
	return out
}

func TestCollectAttachFiles(t *testing.T) {
	t.Parallel()
	root := attachTree(t, map[string]string{
		"dist/vole.deb":                "deb\n",
		"dist/apt/Packages":            "packages\n",
		"dist/yum/repodata/repomd.xml": "repomd\n",
		".git/config":                  "[core]\n",
	})

	files, err := collectAttachFiles([]string{filepath.Join(root, "dist")})
	if err != nil {
		t.Fatal(err)
	}
	got := targets(files)
	want := []string{"apt/Packages", "vole.deb", "yum/repodata/repomd.xml"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("directory targets = %v, want %v", got, want)
	}

	// A file keeps its base name; a directory keeps only the paths under the
	// directory that was named.
	files, err = collectAttachFiles([]string{filepath.Join(root, "dist", "vole.deb")})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].target != "vole.deb" {
		t.Fatalf("file targets = %v, want vole.deb", targets(files))
	}
	files, err = collectAttachFiles([]string{filepath.Join(root, "dist", "apt")})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].target != "Packages" {
		t.Fatalf("subdirectory targets = %v, want Packages", targets(files))
	}
}

func TestCollectAttachFilesRefuses(t *testing.T) {
	t.Parallel()
	root := attachTree(t, map[string]string{"one/Packages": "a\n", "two/Packages": "b\n"})
	_, err := collectAttachFiles([]string{filepath.Join(root, "one"), filepath.Join(root, "two")})
	if err == nil || !strings.Contains(err.Error(), "Packages") {
		t.Fatalf("two files under one target = %v, want a collision", err)
	}

	conflict := attachTree(t, map[string]string{"one/a": "file\n", "two/a/b": "nested\n"})
	_, err = collectAttachFiles([]string{filepath.Join(conflict, "one"), filepath.Join(conflict, "two")})
	if err == nil || !strings.Contains(err.Error(), "cannot be a file and a directory") {
		t.Fatalf("file and prefix = %v, want a conflict", err)
	}

	empty := t.TempDir()
	if _, err := collectAttachFiles([]string{empty}); err == nil || !strings.Contains(err.Error(), "nothing to attach") {
		t.Fatalf("empty directory = %v, want a refusal", err)
	}

	linkDir := attachTree(t, map[string]string{"real": "bytes\n"})
	if err := os.Symlink(filepath.Join(linkDir, "real"), filepath.Join(linkDir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := collectAttachFiles([]string{linkDir}); err == nil || !strings.Contains(err.Error(), "regular files") {
		t.Fatalf("symlink = %v, want a refusal", err)
	}
}

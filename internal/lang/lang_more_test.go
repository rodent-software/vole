package lang

import (
	"reflect"
	"testing"

	"rodent.software/vole/core/git"
)

func TestForKnownExtensions(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"main.GO":         "Go",
		"app.mjs":         "JavaScript",
		"view.tsx":        "TypeScript",
		"script.PY":       "Python",
		"src/lib.rs":      "Rust",
		"README.md":       "Markdown",
		"page.htm":        "HTML",
		"style.scss":      "CSS",
		"model.glb":       "3D model",
		"config.yaml":     "YAML",
		"messaging.proto": "Protocol Buffers",
		"shader.wgsl":     "Shader",
		"scene.tscn":      "Godot",
		"tool.zig":        "Zig",
		"notes.unknown":   "Other",
		"noextension":     "Other",
	}
	for name, want := range cases {
		if got := For(name); got != want {
			t.Errorf("For(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestClassByExtensionAndName(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"main.go":     "lang-go",
		"main.rs":     "lang-rust",
		"main.js":     "lang-js",
		"main.jsx":    "lang-js",
		"main.ts":     "lang-ts",
		"main.py":     "lang-py",
		"main.rb":     "lang-rb",
		"Main.java":   "lang-jvm",
		"main.kt":     "lang-jvm",
		"main.c":      "lang-c",
		"main.h":      "lang-c",
		"main.cpp":    "lang-cpp",
		"main.cs":     "lang-cs",
		"main.php":    "lang-php",
		"run.sh":      "lang-sh",
		"index.html":  "lang-html",
		"style.css":   "lang-css",
		"model.stl":   "lang-model",
		"player.gd":   "lang-gd",
		"level.tscn":  "lang-gd",
		"config.toml": "lang-config",
		"README.md":   "lang-text",
		"query.sql":   "lang-sql",
		"image.png":   "lang-image",
		"poetry.lock": "lang-lock",
		"Dockerfile":  "lang-build",
		"Makefile":    "lang-build",
		"go.mod":      "lang-go",
		"unknown.bin": "",
	}
	for name, want := range cases {
		if got := Class(name); got != want {
			t.Errorf("Class(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestBreakdownGroupsAndSortsByBytes(t *testing.T) {
	t.Parallel()
	tree := []git.EntrySize{
		{Entry: git.Entry{Type: "blob", Name: "main.go"}, Size: 100},
		{Entry: git.Entry{Type: "blob", Name: "other.go"}, Size: 50},
		{Entry: git.Entry{Type: "blob", Name: "README.md"}, Size: 150},
		{Entry: git.Entry{Type: "blob", Name: "LICENSE"}, Size: 10},
		{Entry: git.Entry{Type: "tree", Name: "vendor"}, Size: 9999},
	}
	got := Breakdown(tree)
	want := []Share{
		{Name: "Go", Bytes: 150},
		{Name: "Markdown", Bytes: 150},
		{Name: "Other", Bytes: 10},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Breakdown = %+v, want %+v", got, want)
	}
	if empty := Breakdown(nil); len(empty) != 0 {
		t.Fatalf("Breakdown(nil) = %+v", empty)
	}
}

func TestTopSizesAndTieBreaking(t *testing.T) {
	t.Parallel()
	sized := []git.EntrySize{
		{Entry: git.Entry{Type: "blob", Name: "a.go"}, Size: 1000},
		{Entry: git.Entry{Type: "blob", Name: "b.md"}, Size: 10},
		{Entry: git.Entry{Type: "blob", Name: "c.md"}, Size: 10},
	}
	if name, class := TopSizes(sized); name != "Markdown" || class != "lang-text" {
		t.Fatalf("TopSizes = %q (%q)", name, class)
	}
	tie := []git.Entry{
		{Type: "blob", Name: "a.go"},
		{Type: "blob", Name: "b.py"},
	}
	if name, class := Top(tie); name != "Go" || class != "lang-go" {
		t.Fatalf("Top tie = %q (%q), want lexical winner Go", name, class)
	}
	if name, class := Top(nil); name != "" || class != "" {
		t.Fatalf("Top(nil) = %q (%q)", name, class)
	}
}

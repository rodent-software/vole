package lang

import (
	"testing"

	"rodent.software/vole/core/git"
)

func TestTopCountsFilesNotBytes(t *testing.T) {
	tree := []git.Entry{
		{Type: "blob", Name: "main.go"},
		{Type: "blob", Name: "server/server.go"},
		{Type: "blob", Name: "README.md"},
		{Type: "blob", Name: "big.bin"},
		{Type: "tree", Name: "vendor"},
	}
	name, class := Top(tree)
	if name != "Go" || class != "lang-go" {
		t.Fatalf("top language = %q (%q), want Go (lang-go)", name, class)
	}
}

func TestGameEngineFilesHaveLanguages(t *testing.T) {
	t.Parallel()
	for name, want := range map[string][2]string{
		"player.gd":       {"GDScript", "lang-gd"},
		"water.gdshader":  {"Shader", "lang-shader"},
		"shadow.hlsl":     {"Shader", "lang-shader"},
		"lighting.usf":    {"Shader", "lang-shader"},
		"level.tscn":      {"Godot", "lang-gd"},
		"boss.tres":       {"Godot", "lang-gd"},
		"project.godot":   {"Godot", "lang-gd"},
		"MyGame.uproject": {"JSON", "lang-config"},
		"Plugin.uplugin":  {"JSON", "lang-config"},
	} {
		if got := For(name); got != want[0] {
			t.Errorf("For(%q) = %q, want %q", name, got, want[0])
		}
		if got := Class(name); got != want[1] {
			t.Errorf("Class(%q) = %q, want %q", name, got, want[1])
		}
	}
}

func TestTopIgnoresUnknownWhenAnythingIsKnown(t *testing.T) {
	tree := []git.Entry{
		{Type: "blob", Name: "a.bin"},
		{Type: "blob", Name: "b.bin"},
		{Type: "blob", Name: "notes.md"},
	}
	if name, _ := Top(tree); name != "Markdown" {
		t.Fatalf("top language = %q, want Markdown", name)
	}
	if name, class := Top([]git.Entry{{Type: "blob", Name: "a.bin"}}); name != "" || class != "" {
		t.Fatalf("unknown-only tree = %q (%q), want empty", name, class)
	}
}

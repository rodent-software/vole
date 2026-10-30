package lang

import (
	"testing"

	"github.com/rodent-software/vole/core/git"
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

package web

import (
	"os"
	"strings"
	"testing"
)

func TestPrismLanguageNamesKnownFiles(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"main.go":              "go",
		"internal/run.go":      "go",
		"web/app.tsx":          "typescript",
		"script.mjs":           "javascript",
		"style.scss":           "scss",
		"deploy/nginx.conf":    "nginx",
		"app.conf":             "ini",
		"Makefile":             "makefile",
		"cmake/CMakeLists.txt": "cmake",
		"Dockerfile":           "docker",
		"Containerfile":        "docker",
		".editorconfig":        "editorconfig",
		"README.MD":            "markdown",
		"terraform/main.tf":    "hcl",
		// A file the highlighter does not claim stays plain: a wrong grammar is
		// worse than no grammar.
		"go.sum":         "go-module",
		"app.py":         "python",
		"lib.rs":         "rust",
		"main.js":        "javascript",
		"component.tsx":  "typescript",
		"deploy.tf":      "hcl",
		"schema.graphql": "graphql",
		"queries.sql":    "sql",
		"notes.rst":      "rest",
		"LICENSE":        "",
		"notes.txt":      "",
		"image.webp":     "",
	} {
		if got := prismLanguage(name); got != want {
			t.Errorf("prismLanguage(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestPrismLanguagesAreVendored holds the server's table to the worker's bundle.
// A name here with no grammar there colours nothing, and nothing fails at build
// time; the blob just quietly stays plain.
func TestPrismLanguagesAreVendored(t *testing.T) {
	t.Parallel()
	var sources []string
	for _, path := range []string{"static/prism.min.js", "static/prism-languages.min.js"} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("vendored Prism is missing: %v", err)
		}
		sources = append(sources, string(data))
	}
	defined := func(lang string) bool {
		for _, src := range sources {
			// Prism registers a language as `languages.name=` or, for a name with
			// punctuation in it, `languages["name"]=`.
			if strings.Contains(src, "languages."+lang+"=") ||
				strings.Contains(src, `languages["`+lang+`"]=`) {
				return true
			}
		}
		return false
	}
	for name, lang := range prismLanguages {
		if !defined(lang) {
			t.Errorf("%q is mapped to %q, which static/prism-languages.min.js does not define", name, lang)
		}
	}
}

package web

import (
	"encoding/json"
	"os"
	"path/filepath"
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
		"go.sum":          "go-module",
		"app.py":          "python",
		"lib.rs":          "rust",
		"main.js":         "javascript",
		"component.tsx":   "typescript",
		"deploy.tf":       "hcl",
		"schema.graphql":  "graphql",
		"queries.sql":     "sql",
		"notes.rst":       "rest",
		"player.gd":       "gdscript",
		"water.gdshader":  "glsl",
		"lighting.usf":    "hlsl",
		"level.tscn":      "ini",
		"Level.unity":     "yaml",
		"MyGame.uproject": "json",
		"LICENSE":         "",
		"notes.txt":       "",
		"image.webp":      "",
	} {
		if got := prismLanguage(name); got != want {
			t.Errorf("prismLanguage(%q) = %q, want %q", name, got, want)
		}
	}
}

// The worker installs its own message handler and posts structured objects. Prism
// installs one too when it finds a WorkerGlobalScope, and that one expects a JSON
// string, so leaving it on throws JSON.parse on every job before the worker's
// handler runs.
func TestPrismWorkerDisablesPrismOwnMessageHandler(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("static/prism-worker.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), "disableWorkerMessageHandler: true") {
		t.Fatal("prism-worker.js lets Prism parse the worker's structured messages as JSON")
	}
}

// The worker is a static asset, so app.js must name it under /-/static/. A bare
// /static/ URL is not a route: the catch-all answers with the HTML 404 page, and
// the browser refuses that worker for its MIME type, leaving every blob plain
// with nothing else failing.
func TestPrismWorkerUsesTheStaticAssetRoute(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), "new Worker('/-/static/prism-worker.js')") {
		t.Fatal("app.js does not load the Prism worker from /-/static/prism-worker.js")
	}
}

// A worker that goes back to importing every grammar up front still colours
// correctly, so nothing else fails: the page just pays 565 KB and a few hundred
// milliseconds again. This is the assertion that notices.
func TestPrismWorkerLoadsGrammarsOnDemand(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("static/prism-worker.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"importScripts('prism.min.js', 'prism-manifest.js')",
		"'prism-languages/' + name + '.js'",
	} {
		if !strings.Contains(string(source), want) {
			t.Errorf("prism-worker.js no longer contains %q", want)
		}
	}
}

// readPrismManifest parses static/prism-manifest.js. The generator writes one
// assignment whose value is a JSON object, so decoding stops at the end of that
// object and the trailing semicolon is never read.
func readPrismManifest(t *testing.T) map[string][]string {
	t.Helper()
	source, err := os.ReadFile("static/prism-manifest.js")
	if err != nil {
		t.Fatalf("the Prism manifest is missing: %v", err)
	}
	const assignment = "self.PRISM_LANGUAGES = "
	at := strings.Index(string(source), assignment)
	if at < 0 {
		t.Fatal("static/prism-manifest.js does not assign self.PRISM_LANGUAGES")
	}
	var languages map[string][]string
	rest := strings.NewReader(string(source[at+len(assignment):]))
	if err := json.NewDecoder(rest).Decode(&languages); err != nil {
		t.Fatalf("static/prism-manifest.js is not a JSON object: %v", err)
	}
	return languages
}

// TestPrismLanguagesAreVendored holds the server's table to what the worker can
// load. A name here that neither the core nor the manifest defines colours
// nothing, and nothing fails at build time; the blob just quietly stays plain.
//
// The core covers the languages every Prism page starts with — markup, css,
// clike, javascript — and their aliases, so those have no files to import unless
// a component modifies them.
func TestPrismLanguagesAreVendored(t *testing.T) {
	t.Parallel()
	core, err := os.ReadFile("static/prism.min.js")
	if err != nil {
		t.Fatalf("vendored Prism is missing: %v", err)
	}
	inCore := func(lang string) bool {
		// Prism registers a language as `languages.name=` or, for a name with
		// punctuation in it, `languages["name"]=`.
		return strings.Contains(string(core), "languages."+lang+"=") ||
			strings.Contains(string(core), `languages["`+lang+`"]=`)
	}
	languages := readPrismManifest(t)
	for name, lang := range prismLanguages {
		if inCore(lang) {
			continue
		}
		if _, ok := languages[lang]; !ok {
			t.Errorf("%q is mapped to %q, which neither static/prism.min.js nor static/prism-manifest.js defines", name, lang)
		}
	}
}

// TestPrismGrammarsMatchTheManifest keeps the manifest and the vendored files in
// step in both directions: a file it names but nobody wrote only fails in a
// browser, as an unhighlighted blob, and a file nobody names is left behind when
// Prism drops a language. scripts/vendor-prism.py --check says the same thing
// after a network round trip; this is the answer without one.
func TestPrismGrammarsMatchTheManifest(t *testing.T) {
	t.Parallel()
	languages := readPrismManifest(t)
	named := map[string]bool{}
	for lang, files := range languages {
		if len(files) == 0 {
			t.Errorf("%q is in the manifest with no files to import", lang)
		}
		for _, file := range files {
			named[file] = true
			if _, err := os.Stat(filepath.Join("static", "prism-languages", file+".js")); err != nil {
				t.Errorf("%q imports %s, which is not vendored: %v", lang, file, err)
			}
		}
	}
	entries, err := os.ReadDir(filepath.Join("static", "prism-languages"))
	if err != nil {
		t.Fatalf("the Prism grammars are missing: %v", err)
	}
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".js")
		if !ok || entry.IsDir() {
			t.Errorf("static/prism-languages/%s is not a vendored grammar", entry.Name())
			continue
		}
		if !named[name] {
			t.Errorf("static/prism-languages/%s is in no manifest entry", entry.Name())
		}
	}
}

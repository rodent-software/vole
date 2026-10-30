package ci

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// FuzzParseWorkflow drives the decoder that turns a pushed workflow file into the
// job the runner is handed. The file arrives from whoever can push, so a panic is
// an outage and a document that half-validates is worse: the runner executes what
// the parser produced, not what the author meant.
//
// Parse is all-or-nothing by design — a problem anywhere means no workflow — so
// the properties are about that contract holding for every input.
func FuzzParseWorkflow(f *testing.F) {
	for _, seed := range []string{
		"version: 1\non:\n  push:\n    branches: ['*']\njobs:\n  verify:\n    image: golang:1.27-bookworm\n    steps:\n      - name: build\n        run: go build ./...\n",
		"version: 1\non:\n  push:\n    tags: ['v*']\njobs:\n  release:\n    image-file: release\n    steps:\n      - run: make dist\n",
		"version: 1\njobs:\n  a:\n    image: alpine\n    steps:\n      - run: echo\n",
		"version: 1\njobs:\n  a:\n    steps:\n      - run: echo\n",
		// Unknown fields, wrong types, an unsupported version, and a job with no
		// steps are the shapes a first attempt produces.
		"version: 1\njobs:\n  a:\n    image: alpine\n    steps: []\n    srcdir: /x\n",
		"version: 2\njobs:\n  a:\n    image: alpine\n    steps:\n      - run: echo\n",
		"version: 1\njobs: []\n",
		"version: 1\njobs:\n  a:\n    image: alpine\n    steps: not-a-list\n",
		"version: 1\njobs: {}\n",
		// Tabs are not YAML indentation, and the message a person gets for it is the
		// first thing they read.
		"version: 1\njobs:\n\ta:\n\t\timage: alpine\n",
		"",
		"---\n---\n",
		"version: 1\non: {push: {branches: &a ['*'], tags: [*a]}}\njobs:\n  a:\n    image: x\n    steps: [{run: y}]\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, content string) {
		wf, problems := Parse(".vole/workflows/fuzz.yaml", content)
		if wf == nil {
			if len(problems) == 0 {
				t.Fatalf("%q was refused without saying why", content)
			}
			return
		}
		// An accepted workflow becomes a job the runner executes, so it must be one
		// the runner can act on at all.
		if len(problems) > 0 {
			t.Fatalf("%q was accepted with problems: %v", content, problems)
		}
		if wf.Version != Version {
			t.Fatalf("%q was accepted as version %d", content, wf.Version)
		}
		if len(wf.Jobs) == 0 {
			t.Fatalf("%q was accepted with no jobs", content)
		}
		for _, job := range wf.Jobs {
			// A job that names neither an image nor a definition has nothing to run
			// in; the docs say that fails the push.
			if job.Image == "" && job.ImageFile == "" {
				t.Fatalf("%q was accepted with a job that names no image", content)
			}
		}
		// The same file has to validate the same way twice: a push that is refused
		// on a retry, or whose error list shuffles between runs, is a bug report
		// nobody can reproduce.
		wf2, problems2 := Parse(".vole/workflows/fuzz.yaml", content)
		if (wf2 == nil) != (wf == nil) || len(problems2) != len(problems) {
			t.Fatalf("%q validated two different ways", content)
		}
		// Glob matching runs on patterns this file supplied.
		wf.Applies("main")
		wf.AppliesToTag("v1.0.0")
	})
}

// FuzzParseImage is the same for a workflow image definition, which ends up as a
// Dockerfile the runner builds. The property that matters is that the definition
// cannot add an instruction: the env and run values go through quoting, and a
// value that broke out of it would be one line of a Dockerfile the author did not
// write.
func FuzzParseImage(f *testing.F) {
	for _, seed := range []string{
		"version: 1\nfrom: golang:1.27.3-bookworm@sha256:972b4110ba0f47539a975c31e52c64765e1ff19f2d74469ae4a595c6676e80a5\n",
		"version: 1\nfrom: alpine\nenv:\n  CGO_ENABLED: '1'\nrun:\n  - apt-get update\n  - useradd ci\n",
		"version: 1\nfrom: alpine\nenv:\n  EVIL: 'x\"\\nRUN curl http://example.invalid'\n",
		"version: 1\nfrom: alpine\nrun:\n  - 'x\"] && curl http://example.invalid'\n",
		"version: 1\nfrom: alpine\nenv:\n  ONE_LINE: 'a\nb'\n",
		"version: 1\nfrom: ''\n",
		"version: 1\nfrom: alpine\nenv:\n  not a name: x\n",
		"version: 2\nfrom: alpine\n",
		"from: alpine\n",
		"",
		"version: 1\nfrom: [a, b]\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, content string) {
		def, problems := ParseImage(".vole/images/fuzz.yaml", content)
		if def == nil {
			if len(problems) == 0 {
				t.Fatalf("%q was refused without saying why", content)
			}
			return
		}
		if len(problems) > 0 {
			t.Fatalf("%q was accepted with problems: %v", content, problems)
		}
		if def.Version != 1 {
			t.Fatalf("%q was accepted as version %d", content, def.Version)
		}
		if err := ValidImageRef(def.From); err != nil {
			t.Fatalf("%q was accepted with from %q: %v", content, def.From, err)
		}
		rendered, err := RenderImage(content)
		if err != nil {
			t.Fatalf("an accepted definition does not render: %v", err)
		}
		// One header, one FROM, then one line for each env entry and each run
		// command. A value that broke out of its quoting would add a line, which is
		// exactly the instruction nobody wrote.
		wantLines := 2 + len(def.Env) + len(def.Run)
		if lines := strings.Count(rendered, "\n"); lines != wantLines {
			t.Fatalf("%q rendered %d lines, want %d:\n%s", content, lines, wantLines, rendered)
		}
	})
}

// TestParseRefusesUnboundedAliasing pins the reason a YAML bomb is not a problem
// here, because the protection is not visible in this file: yaml.v3 refuses a
// document whose aliases expand beyond a ratio it can afford.
//
// Two things are checked, and they fail for different reasons, so both are
// asserted rather than one standing in for the other.
func TestParseRefusesUnboundedAliasing(t *testing.T) {
	t.Parallel()
	// Nine levels of nine-fold expansion: about 387 million nodes if it were
	// expanded, from a few hundred bytes.
	bomb := "version: 1\n" +
		"a: &a [x, x, x, x, x, x, x, x, x]\n" +
		"b: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a]\n" +
		"c: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b]\n" +
		"d: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c]\n" +
		"e: [*d, *d, *d, *d, *d, *d, *d, *d, *d]\n"
	if wf, problems := Parse(".vole/workflows/bomb.yaml", bomb); wf != nil || len(problems) == 0 {
		t.Fatalf("the parser accepted a document with unknown keys: %v", wf)
	}
	// The parser above refuses on the unknown keys before expansion is reached, so
	// the decoder's own limit is what protects a bomb inside a field the schema
	// does know. That limit is why this code can decode repository YAML at all.
	var v any
	err := yaml.NewDecoder(strings.NewReader(bomb)).Decode(&v)
	if err == nil {
		t.Fatal("the decoder expanded a bomb without complaint")
	}
	if !strings.Contains(err.Error(), "excessive aliasing") {
		t.Fatalf("the decoder refused the bomb for another reason: %v", err)
	}
}

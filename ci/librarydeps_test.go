package ci

import (
	"strings"
	"testing"
)

func TestParseDependenciesAcceptsScopedPaths(t *testing.T) {
	src := `version: 1
libraries:
  - repo: lemming
    paths:
      - .vole/workflows/agent.yaml
      - .vole/workflows/agent.yaml
      - .vole/images/agent.yaml
  - repo: factory
    paths:
      - .vole/jobs/review.yaml
`
	deps, problems := ParseDependencies(DependenciesPath, src)
	if len(problems) > 0 {
		t.Fatalf("ParseDependencies: %v", problems)
	}
	if !deps.Allows("lemming", ".vole/workflows/agent.yaml") ||
		!deps.Allows("lemming", ".vole/images/agent.yaml") ||
		!deps.Allows("factory", ".vole/jobs/review.yaml") {
		t.Fatalf("declared paths not allowed: %+v", deps)
	}
	if deps.Allows("lemming", ".vole/workflows/other.yaml") ||
		deps.Allows("other", ".vole/workflows/agent.yaml") {
		t.Fatalf("undeclared path or library allowed: %+v", deps)
	}
	if got := deps.PathsFor("lemming"); len(got) != 2 || got[0] != ".vole/workflows/agent.yaml" {
		t.Fatalf("PathsFor = %v", got)
	}
}

func TestParseDependenciesRejectsBadDeclarations(t *testing.T) {
	cases := map[string]string{
		"empty":           "",
		"missing version": `libraries: []`,
		"bad version":     "version: 2\nlibraries: []\n",
		"unknown key":     "version: 1\nlibraries: []\nextra: true\n",
		"bad repo":        "version: 1\nlibraries:\n  - repo: ../evil\n    paths: [.vole/workflows/a.yaml]\n",
		"no paths":        "version: 1\nlibraries:\n  - repo: lemming\n    paths: []\n",
		"outside vole":    "version: 1\nlibraries:\n  - repo: lemming\n    paths: [README.md]\n",
		"glob path":       "version: 1\nlibraries:\n  - repo: lemming\n    paths: ['.vole/workflows/*.yaml']\n",
		"duplicate lib":   "version: 1\nlibraries:\n  - repo: lemming\n    paths: [.vole/workflows/a.yaml]\n  - repo: lemming\n    paths: [.vole/workflows/b.yaml]\n",
		"unknown field":   "version: 1\nlibraries:\n  - repo: lemming\n    path: [.vole/workflows/a.yaml]\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if _, problems := ParseDependencies(DependenciesPath, src); len(problems) == 0 {
				t.Fatalf("ParseDependencies accepted %q", src)
			}
		})
	}
}

func TestUpdateLibraryJobPinsReplacesOnlyThatLibrary(t *testing.T) {
	old := "0123456789abcdef0123456789abcdef01234567"
	next := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	src := "version: 1\njobs:\n" +
		"  agent:\n" +
		"    uses: lemming/.vole/jobs/agent.yaml@" + old + "\n" +
		"  other:\n" +
		"    uses: factory/.vole/jobs/agent.yaml@" + old + "\n"
	updated, paths, oldRefs, changed, err := UpdateLibraryJobPins("lemming", next, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if !changed || len(paths) != 1 || paths[0] != ".vole/jobs/agent.yaml" || len(oldRefs) != 1 || oldRefs[0] != old {
		t.Fatalf("update = changed %v paths %v old %v", changed, paths, oldRefs)
	}
	if got := string(updated); got != "version: 1\njobs:\n  agent:\n    uses: lemming/.vole/jobs/agent.yaml@"+next+"\n  other:\n    uses: factory/.vole/jobs/agent.yaml@"+old+"\n" {
		t.Fatalf("updated content:\n%s", got)
	}
	// Two uses pins in one file are both replaced, not only the first.
	two := "version: 1\njobs:\n" +
		"  a:\n    uses: lemming/.vole/jobs/a.yaml@" + old + "\n" +
		"  b:\n    uses: lemming/.vole/jobs/b.yaml@" + old + "\n"
	got, paths, _, changed, err := UpdateLibraryJobPins("lemming", next, []byte(two))
	if err != nil || !changed || len(paths) != 2 || strings.Count(string(got), next) != 2 {
		t.Fatalf("two pins = %q paths %v changed %v err %v", got, paths, changed, err)
	}
	// Re-applying the same target is a no-op.
	_, _, _, changed, err = UpdateLibraryJobPins("lemming", next, updated)
	if err != nil || changed {
		t.Fatalf("idempotent update = changed %v err %v", changed, err)
	}
	// A file with no pin for the library is not silently accepted.
	noPin := "version: 1\njobs:\n  other:\n    uses: factory/.vole/jobs/agent.yaml@" + old + "\n"
	if _, _, _, _, err := UpdateLibraryJobPins("lemming", next, []byte(noPin)); err == nil {
		t.Fatal("missing pin was accepted")
	}
	// A sibling repository name that only ends in the library name is not matched.
	sibling := "version: 1\njobs:\n  agent:\n    uses: otherlemming/.vole/jobs/agent.yaml@" + old + "\n"
	if _, _, _, _, err := UpdateLibraryJobPins("lemming", next, []byte(sibling)); err == nil {
		t.Fatal("a different repository name was treated as the library")
	}
}

func TestUpdateLibraryJobPinsHandlesValidDefinitionNamesAndPreservesOtherText(t *testing.T) {
	old := "0123456789abcdef0123456789abcdef01234567"
	next := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	src := "version: 1\n" +
		"# uses: lemming/.vole/jobs/agent.yaml@" + old + "\n" +
		"jobs:\n" +
		"  note:\n" +
		"    uses: lemming/.vole/jobs/_agent.yaml@" + old + "\n" +
		"    with:\n" +
		"      uses: lemming/.vole/jobs/agent.yaml@" + old + "\n" +
		"  quoted:\n" +
		"    uses: 'lemming/.vole/jobs/.hidden.yaml@" + old + "'\n" +
		"  script:\n" +
		"    image-file: agent\n" +
		"    steps:\n" +
		"      - run: echo lemming/.vole/jobs/agent.yaml@" + old + "\n"
	updated, paths, oldRefs, changed, err := UpdateLibraryJobPins("lemming", next, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if !changed || len(oldRefs) != 1 || oldRefs[0] != old || len(paths) != 2 {
		t.Fatalf("update = changed %v paths %v old %v", changed, paths, oldRefs)
	}
	got := string(updated)
	for _, want := range []string{
		"uses: lemming/.vole/jobs/_agent.yaml@" + next,
		"uses: 'lemming/.vole/jobs/.hidden.yaml@" + next + "'",
		"# uses: lemming/.vole/jobs/agent.yaml@" + old,
		"      uses: lemming/.vole/jobs/agent.yaml@" + old,
		"- run: echo lemming/.vole/jobs/agent.yaml@" + old,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("updated content missing %q:\n%s", want, got)
		}
	}
	// A pin that only appears in a comment or script is not a uses field.
	onlyComment := "version: 1\n# uses: lemming/.vole/jobs/agent.yaml@" + old + "\njobs:\n  a:\n    image-file: agent\n"
	if _, _, _, _, err := UpdateLibraryJobPins("lemming", next, []byte(onlyComment)); err == nil {
		t.Fatal("a pin outside jobs uses was accepted")
	}
}

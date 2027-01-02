package ci

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

const validCI = `version: 1
name: Verify main
description: Build, test and lint every push to main.
on:
  push:
    branches: [main, "release/*"]
jobs:
  test:
    name: Unit tests
    description: Runs the test suite.
    image-file: verify
    guest: linux-amd64
    steps:
      - name: build
        run: go build ./...
      - run: go test ./...
        timeout: 20m
`

func TestValidWorkflowParses(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/ci.yaml", validCI)
	if len(problems) > 0 {
		t.Fatalf("valid workflow rejected: %v", problems)
	}
	if len(wf.Jobs) != 1 || wf.Jobs[0].ID != "test" {
		t.Fatalf("jobs = %+v", wf.Jobs)
	}
	if wf.Name != "Verify main" || wf.Description != "Build, test and lint every push to main." {
		t.Fatalf("workflow metadata = %q / %q", wf.Name, wf.Description)
	}
	if wf.Jobs[0].Name != "Unit tests" || wf.Jobs[0].Description != "Runs the test suite." {
		t.Fatalf("job metadata = %q / %q", wf.Jobs[0].Name, wf.Jobs[0].Description)
	}
	if got := len(wf.Jobs[0].Steps); got != 2 {
		t.Fatalf("steps = %d, want 2", got)
	}
	// A step that declares no timeout keeps no number of its own: what it gets is
	// decided when it runs, from the job's budget or DefaultTimeout.
	if wf.Jobs[0].Steps[0].Timeout != 0 {
		t.Fatalf("an undeclared step timeout = %s, want zero", wf.Jobs[0].Steps[0].Timeout)
	}
	if got := StepLimit(-1, wf.Jobs[0].Steps[0].Timeout); got != DefaultTimeout {
		t.Fatalf("an undeclared step runs for %s, want %s", got, DefaultTimeout)
	}
	if wf.Jobs[0].Steps[1].Timeout != 20*time.Minute {
		t.Fatalf("explicit timeout = %s", wf.Jobs[0].Steps[1].Timeout)
	}
	// A step with no run text of its own gets a readable label from the command.
	if !strings.Contains(wf.Jobs[0].Steps[1].Name, "go test") {
		t.Fatalf("step name = %q", wf.Jobs[0].Steps[1].Name)
	}
	if !wf.Applies("main") || !wf.Applies("release/1.2") {
		t.Fatal("branch filters not applied")
	}
	if wf.Applies("feature/x") {
		t.Fatal("branches filter matched an excluded branch")
	}
}

func TestNamesDefaultToTheFileAndJobID(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/verify.yaml",
		"version: 1\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo hi\n")
	if len(problems) > 0 {
		t.Fatalf("rejected: %v", problems)
	}
	if wf.Name != "verify" {
		t.Fatalf("default workflow name = %q, want the file base name", wf.Name)
	}
	if wf.Description != "" || wf.Jobs[0].Description != "" {
		t.Fatalf("an absent description became %q / %q", wf.Description, wf.Jobs[0].Description)
	}
	if wf.Jobs[0].Name != "test" {
		t.Fatalf("default job name = %q, want the job ID", wf.Jobs[0].Name)
	}
}

func TestBranchesDefaultToAll(t *testing.T) {
	t.Parallel()
	wf, problems := Parse("w.yaml", "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo hi\n")
	if len(problems) > 0 {
		t.Fatalf("rejected: %v", problems)
	}
	if !wf.Applies("anything") {
		t.Fatal("a workflow without branch filters should run everywhere")
	}
	if !wf.Applies("contrib/01ACCOUNT/fix") {
		t.Fatal("the all-branches default must include contributor branches")
	}
}

func TestInvalidWorkflowsRejected(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"no version", "jobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo\n", "version is required"},
		{"bad version", "version: 2\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo\n", "not supported"},
		{"no jobs", "version: 1\njobs: {}\n", "at least one job"},
		{"no steps", "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps: []\n", "at least one step"},
		{"no run", "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - name: x\n", "run is required"},
		{"bad job id", "version: 1\njobs:\n  Bad Job:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo\n", "job names are"},
		{"bad timeout", "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo\n        timeout: soon\n", "not a duration"},
		{"huge timeout", "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo\n        timeout: 5h\n", "exceeds"},
		{"typo key", "version: 1\njobs:\n  j:\n    run-on: x\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo\n", "is not a known key"},
		{"empty", "", "empty"},
		{"bad glob", "version: 1\non:\n  push:\n    branches: [\"a b\"]\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo\n", "not a branch pattern"},
		{"multiline description", "version: 1\ndescription: \"one\\ntwo\"\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: echo\n", "must be one line"},
		{"long job description", "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    description: \"" + strings.Repeat("x", MaxDescriptionBytes+1) + "\"\n    steps:\n      - run: echo\n", "limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse(".vole/workflows/x.yaml", tc.src)
			if len(problems) == 0 {
				t.Fatalf("accepted invalid workflow:\n%s", tc.src)
			}
			joined := strings.Join(problems, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("problems do not mention %q:\n%s", tc.want, joined)
			}
			if !strings.Contains(joined, ".vole/workflows/x.yaml") {
				t.Fatalf("problem does not name the file:\n%s", joined)
			}
		})
	}
}

func TestCheckRejectsLayoutMistakes(t *testing.T) {
	t.Parallel()
	_, problems := Check(map[string]string{
		".vole/workflows/nested/deep.yaml": "version: 1\n",
		".vole/workflows/notes.txt":        "hello\n",
	})
	joined := strings.Join(problems, "\n")
	if !strings.Contains(joined, "not in subdirectories") {
		t.Fatalf("subdirectory accepted:\n%s", joined)
	}
	if !strings.Contains(joined, "must end in .yaml or .yml") {
		t.Fatalf("non-yaml file accepted:\n%s", joined)
	}
}

// TestEveryProblemIsReported: one rejection should list everything wrong, so a
// person fixes the file once instead of one error per push.
func TestEveryProblemIsReported(t *testing.T) {
	t.Parallel()
	_, problems := Parse(".vole/workflows/x.yaml", `version: 2
jobs:
  A:
    image-file: verify
    guest: linux-amd64
    steps:
      - name: no command
      - run: echo
        timeout: 9h
`)
	if len(problems) < 4 {
		t.Fatalf("%d problems reported, want 4+:\n%s", len(problems), strings.Join(problems, "\n"))
	}
}

// TestArtifactsAreValidatedAtPush is the reason artifacts are declared rather than
// run as a shell command: a bad path fails the push that introduced it, not a job
// hours later.
func TestArtifactsAreValidatedAtPush(t *testing.T) {
	t.Parallel()
	ok := `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: make dist
    artifacts:
      - path: dist/*
      - path: bin/tool-*
`
	wf, problems := Parse("ci.yaml", ok)
	if len(problems) > 0 {
		t.Fatalf("a valid declaration was refused: %v", problems)
	}
	if got := wf.Jobs[0].Artifacts; len(got) != 2 || got[0].Path != "dist/*" || got[1].Path != "bin/tool-*" {
		t.Fatalf("artifacts = %+v", got)
	}

	bad := []string{
		"      - path: \"\"\n",         // empty
		"      - path: /etc/passwd\n",  // absolute
		"      - path: ../outside/*\n", // climbs out
		"      - path: dist/\n",        // a directory
		"      - path: dist/**\n",      // a glob people expect to recurse
		"      - path: dist/[\n",       // not a glob
		"      - pathx: dist/*\n",      // unknown key
	}
	for _, decl := range bad {
		body := "version: 1\njobs:\n  build:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n    artifacts:\n" + decl
		if _, problems := Parse("ci.yaml", body); len(problems) == 0 {
			t.Errorf("declaration %q was accepted", strings.TrimSpace(decl))
		}
	}
}

// TestCoverageDeclarationIsValidated pins the coverage declaration: one literal file
// and a format the server can parse, checked before the job is queued.
func TestCoverageDeclarationIsValidated(t *testing.T) {
	t.Parallel()
	ok := `version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: go test -coverprofile=coverage.out ./...
    coverage:
      path: coverage.out
      format: go-coverprofile
`
	wf, problems := Parse("ci.yaml", ok)
	if len(problems) > 0 {
		t.Fatalf("a valid coverage declaration was refused: %v", problems)
	}
	if wf.Jobs[0].Coverage == nil || wf.Jobs[0].Coverage.Path != "coverage.out" ||
		wf.Jobs[0].Coverage.Format != "go-coverprofile" {
		t.Fatalf("coverage = %+v", wf.Jobs[0].Coverage)
	}

	for _, tc := range []struct{ name, body string }{
		{"empty path", "    coverage:\n      path: \"\"\n      format: lcov\n"},
		{"absolute path", "    coverage:\n      path: /tmp/coverage.out\n      format: lcov\n"},
		{"climbs out", "    coverage:\n      path: ../coverage.out\n      format: lcov\n"},
		{"glob", "    coverage:\n      path: coverage/*\n      format: lcov\n"},
		{"unknown format", "    coverage:\n      path: coverage.out\n      format: codecov\n"},
		{"missing format", "    coverage:\n      path: coverage.out\n"},
		{"unknown key", "    coverage:\n      path: coverage.out\n      format: lcov\n      minimum: 80\n"},
	} {
		body := "version: 1\njobs:\n  test:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n" + tc.body
		if _, problems := Parse("ci.yaml", body); len(problems) == 0 {
			t.Errorf("%s was accepted", tc.name)
		}
	}
}

// TestPagesDeclarationIsValidated covers the site deploy declaration: one directory,
// one job per workflow, and nothing that would make "which tree is the site" a
// question.
func TestPagesDeclarationIsValidated(t *testing.T) {
	t.Parallel()
	ok := `version: 1
jobs:
  site:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: make site
    pages:
      path: dist/site/
`
	wf, problems := Parse("ci.yaml", ok)
	if len(problems) > 0 {
		t.Fatalf("a valid pages declaration was refused: %v", problems)
	}
	if wf.Jobs[0].Pages == nil || wf.Jobs[0].Pages.Path != "dist/site" {
		t.Fatalf("pages = %+v, want dist/site without the trailing slash", wf.Jobs[0].Pages)
	}

	bad := []string{
		"      path: \"\"\n",       // empty
		"      path: /var/www\n",   // absolute
		"      path: ../outside\n", // climbs out
		"      path: dist/*\n",     // a glob: a site is one tree
		"      pathx: dist\n",      // unknown key
	}
	for _, decl := range bad {
		body := "version: 1\njobs:\n  site:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n    pages:\n" + decl
		if _, problems := Parse("ci.yaml", body); len(problems) == 0 {
			t.Errorf("pages declaration %q was accepted", strings.TrimSpace(decl))
		}
	}

	// Two publishers would race: the winner would be whichever runner finished last.
	two := `version: 1
jobs:
  a:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
    pages:
      path: site
  b:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
    pages:
      path: other
`
	if _, problems := Parse("ci.yaml", two); len(problems) == 0 {
		t.Fatal("two jobs publishing the site were accepted")
	}
}

// TestTagTriggers are the rules a release build depends on: tags have no default,
// and saying "tags:" means you said what the workflow triggers on.
func TestTagTriggers(t *testing.T) {
	t.Parallel()
	// Tag-only: no branch triggers, because the workflow said what it runs on.
	tagOnly, problems := Parse("ci.yaml", `version: 1
on:
  push:
    tags: ['v*']
jobs:
  release:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: make dist
    artifacts:
      - path: dist/*
        release: true
`)
	if len(problems) > 0 {
		t.Fatalf("a tag-only workflow was refused: %v", problems)
	}
	wf := tagOnly
	if len(wf.Branches) != 0 {
		t.Fatalf("tag-only workflow also runs on branches: %v", wf.Branches)
	}
	if !wf.AppliesToTag("v1.0.0") || wf.AppliesToTag("nightly") {
		t.Fatalf("tag matching is wrong for %v", wf.Tags)
	}
	if !wf.Jobs[0].Artifacts[0].Release {
		t.Fatal("the release flag did not survive parsing")
	}

	// Neither list says nothing, so the default is every branch — unchanged behaviour.
	plain, problems := Parse("ci.yaml", `version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
`)
	if len(problems) > 0 || len(plain.Branches) != 1 || plain.Branches[0] != "*" {
		t.Fatalf("a workflow with no triggers = %+v %v", plain, problems)
	}

	// Release artifacts on a branch workflow have no tag to attach to.
	if _, problems := Parse("ci.yaml", `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
    artifacts:
      - path: dist/*
        release: true
`); len(problems) == 0 {
		t.Fatal("release artifacts were accepted without a tag trigger")
	}

	// An explicit empty branch list means branches too, alongside tags.
	both, problems := Parse("ci.yaml", `version: 1
on:
  push:
    branches: []
    tags: ['v*']
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
`)
	if len(problems) > 0 || len(both.Branches) != 0 || len(both.Tags) != 1 {
		t.Fatalf("branches: [] with tags = %+v %v", both, problems)
	}

	// A tag pattern that is not a pattern is refused like a branch one.
	if _, problems := Parse("ci.yaml", `version: 1
on:
  push:
    tags: ['../x']
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
`); len(problems) == 0 {
		t.Fatal("a tag pattern with .. was accepted")
	}
}

// runs-on names the machine a job needs. Both spellings are accepted, the labels are
// normalised, and a label no runner could ever carry fails the push rather than
// leaving the job queued forever behind an error nobody sees.
func TestRunsOnLabelsAreParsedAndValidated(t *testing.T) {
	t.Parallel()
	// A job that says nothing keeps the pre-targeting behaviour: any agent.
	wf, problems := Parse("ci.yaml", `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
`)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if len(wf.Jobs[0].Labels) != 0 {
		t.Fatalf("labels = %v, want none", wf.Jobs[0].Labels)
	}

	// One label as a scalar, several as a list. A label is a machine or a pool, not
	// guest selection is its own field now.
	for _, src := range []string{
		"version: 1\njobs:\n  build:\n    runs-on: gpu\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n",
		"version: 1\njobs:\n  build:\n    runs-on: [gpu]\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n",
	} {
		wf, problems := Parse("ci.yaml", src)
		if len(problems) > 0 {
			t.Fatalf("problems for %q: %v", src, problems)
		}
		if len(wf.Jobs[0].Labels) != 1 || wf.Jobs[0].Labels[0] != "gpu" {
			t.Fatalf("labels = %v, want [gpu]", wf.Jobs[0].Labels)
		}
	}

	wf, problems = Parse("ci.yaml", `version: 1
jobs:
  build:
    runs-on: [gpu, metal, gpu]
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
`)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	// A repeated label is asked for once.
	if got := strings.Join(wf.Jobs[0].Labels, ","); got != "gpu,metal" {
		t.Fatalf("labels = %q, want gpu,metal", got)
	}

	// A guest is not a runner label. Keeping the old spelling would look healthy
	// and leave the job queued behind a label nobody carries, so it fails the push
	// with the field to write instead.
	for _, bad := range []string{"linux", "macos", "darwin", "windows", "amd64", "arm64", "aarch64"} {
		src := "version: 1\njobs:\n  build:\n    runs-on: [" + strconv.Quote(bad) + "]\n" +
			"    image-file: verify\n" +
			"    guest: linux-amd64\n" +
			"    steps:\n      - run: true\n"
		_, problems := Parse("ci.yaml", src)
		if len(problems) == 0 {
			t.Fatalf("platform-shaped label %q was accepted", bad)
		}
		joined := strings.Join(problems, " ")
		if !strings.Contains(joined, "runs-on") || !strings.Contains(joined, "guest") {
			t.Fatalf("the problem for %q does not explain the migration: %v", bad, problems)
		}
	}

	// A label that can never be a runner's label is refused, and the message names the
	// rule rather than only the value.
	for _, bad := range []string{"Linux", "-x", "a b", ""} {
		src := "version: 1\njobs:\n  build:\n    runs-on: [" + strconv.Quote(bad) + "]\n" +
			"    image-file: verify\n" +
			"    guest: linux-amd64\n" +
			"    steps:\n      - run: true\n"
		if _, problems := Parse("ci.yaml", src); len(problems) == 0 {
			t.Fatalf("runs-on label %q was accepted", bad)
		} else if !strings.Contains(strings.Join(problems, " "), "runs-on") {
			t.Fatalf("the problem does not name runs-on: %v", problems)
		}
	}

	// Too many labels is describing a machine, which is what --repos is for.
	many := make([]string, MaxLabels+1)
	for i := range many {
		many[i] = "l" + strconv.Itoa(i)
	}
	src := "version: 1\njobs:\n  build:\n    runs-on: [" + strings.Join(many, ", ") + "]\n" +
		"    steps:\n      - run: true\n"
	if _, problems := Parse("ci.yaml", src); len(problems) == 0 {
		t.Fatal("a job with too many labels was accepted")
	}
}

// network asks for the isolation a job needs. It is one of two values, and a value
// no runner could satisfy fails the push rather than leaving the job queued behind an
// error nobody sees. A job that says nothing keeps the pre-network behaviour.
func TestJobNetworkIsParsedAndValidated(t *testing.T) {
	t.Parallel()
	// Saying nothing is not the same as saying none: the runner's own default applies.
	wf, problems := Parse("ci.yaml", `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
`)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if got := wf.Jobs[0].Network; got != "" {
		t.Fatalf("network = %q, want empty for a job that does not ask", got)
	}

	for _, want := range []string{NetworkNone, NetworkBridge} {
		wf, problems := Parse("ci.yaml", "version: 1\njobs:\n  build:\n    network: "+want+"\n"+
			"    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n")
		if len(problems) > 0 {
			t.Fatalf("network %q: %v", want, problems)
		}
		if got := wf.Jobs[0].Network; got != want {
			t.Fatalf("network = %q, want %q", got, want)
		}
	}

	// Anything else is refused, and the message names the field so a typo is findable.
	for _, bad := range []string{"Bridge", "host", "docker", "on"} {
		src := "version: 1\njobs:\n  build:\n    network: " + bad + "\n" +
			"    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n"
		_, problems := Parse("ci.yaml", src)
		if len(problems) == 0 {
			t.Fatalf("network %s was accepted", bad)
		}
		if !strings.Contains(strings.Join(problems, " "), "network") {
			t.Fatalf("the problem does not name network: %v", problems)
		}
	}
}

// A job's timeout is the clock its steps share. It is optional, bounded, and a step
// that asks for longer than the job can give is a mistake worth naming at push time
// rather than discovering when the budget runs out.
func TestJobTimeoutIsParsedAndValidated(t *testing.T) {
	t.Parallel()
	// Saying nothing keeps the old behaviour: each step is bounded on its own.
	wf, problems := Parse("ci.yaml", `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
`)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if got := wf.Jobs[0].Timeout; got != 0 {
		t.Fatalf("timeout = %s, want none for a job that does not budget one", got)
	}

	wf, problems = Parse("ci.yaml", `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    timeout: 90m
    steps:
      - run: true
        timeout: 20m
`)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if got := wf.Jobs[0].Timeout; got != 90*time.Minute {
		t.Fatalf("timeout = %s, want 1h30m", got)
	}

	// A budget no runner would honour, or one that is not a duration, fails the push.
	for _, bad := range []string{"0", "-5m", "5h", "soon", "1"} {
		src := "version: 1\njobs:\n  build:\n    image-file: verify\n    guest: linux-amd64\n    timeout: " +
			strconv.Quote(bad) + "\n    steps:\n      - run: true\n"
		if _, problems := Parse("ci.yaml", src); len(problems) == 0 {
			t.Fatalf("job timeout %q was accepted", bad)
		} else if !strings.Contains(strings.Join(problems, " "), "timeout") {
			t.Fatalf("the problem does not name the timeout: %v", problems)
		}
	}

	// A step that asks for more time than the job has could never use it.
	src := `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    timeout: 30m
    steps:
      - run: true
        timeout: 45m
`
	_, problems = Parse("ci.yaml", src)
	if len(problems) == 0 {
		t.Fatal("a step budget longer than the job's was accepted")
	}
	if !strings.Contains(strings.Join(problems, " "), "longer than the job's timeout") {
		t.Fatalf("the problem does not explain the budget: %v", problems)
	}
}

// acts-as names the bot account a job acts as. The name is checked at push and the
// account itself when the job is leased, because a roster changes without a push.
func TestJobActsAsIsParsedAndValidated(t *testing.T) {
	t.Parallel()
	wf, problems := Parse("ci.yaml", `version: 1
jobs:
  agent:
    image-file: verify
    guest: linux-amd64
    acts-as: coding-agent
    steps:
      - run: true
`)
	if len(problems) > 0 {
		t.Fatalf("problems: %v", problems)
	}
	if got := wf.Jobs[0].Bot; got != "coding-agent" {
		t.Fatalf("acts-as = %q", got)
	}
	for _, bad := range []string{"Coding-Agent", "a", "not an account", "bot!"} {
		src := "version: 1\njobs:\n  agent:\n    image-file: verify\n    guest: linux-amd64\n    acts-as: " + strconv.Quote(bad) +
			"\n    steps:\n      - run: true\n"
		if _, problems := Parse("ci.yaml", src); len(problems) == 0 {
			t.Fatalf("acts-as %q was accepted", bad)
		} else if !strings.Contains(strings.Join(problems, " "), "acts-as") {
			t.Fatalf("the problem does not name acts-as: %v", problems)
		}
	}
	// The field was named `bot` before the account kind had a label of its own, so
	// the old spelling is rejected rather than quietly accepted: one key, one way.
	if _, problems := Parse("ci.yaml", "version: 1\njobs:\n  agent:\n    image-file: verify\n    guest: linux-amd64\n    bot: coding-agent\n    steps:\n      - run: true\n"); len(problems) == 0 {
		t.Fatal("the old bot key was accepted")
	}
	// A workflow cannot replace the variables that point at the credential.
	src := `version: 1
jobs:
  agent:
    image-file: verify
    guest: linux-amd64
    env:
      VOLE_SSH_COMMAND: ssh -i /tmp/other
    steps:
      - run: true
`
	if _, problems := Parse("ci.yaml", src); len(problems) == 0 {
		t.Fatal("a workflow replaced a credential variable")
	}
}

// StepLimit is the one rule the runner and a local run share, so it is checked on
// its own rather than through either of them.
func TestStepLimit(t *testing.T) {
	t.Parallel()
	// left is -1 when the job has no budget.
	cases := []struct {
		name string
		left string
		own  time.Duration
		want time.Duration
	}{
		{"no job budget, no step timeout", "none", 0, DefaultTimeout},
		{"no job budget, step timeout", "none", 20 * time.Minute, 20 * time.Minute},
		{"budget larger than the step", "2h", 20 * time.Minute, 20 * time.Minute},
		{"step does not declare one", "2h", 0, 2 * time.Hour},
		{"budget smaller than the step", "10m", 20 * time.Minute, 10 * time.Minute},
		{"budget spent", "spent", 20 * time.Minute, 0},
		{"budget spent, no step timeout", "spent", 0, 0},
	}
	for _, c := range cases {
		left := time.Duration(-1)
		switch c.left {
		case "spent":
			left = 0
		case "2h":
			left = 2 * time.Hour
		case "10m":
			left = 10 * time.Minute
		}
		if got := StepLimit(left, c.own); got != c.want {
			t.Fatalf("%s: StepLimit(%s, %s) = %s, want %s", c.name, c.left, c.own, got, c.want)
		}
	}

	// A deadline in the past is spent, not unlimited, and no deadline is -1.
	now := time.Now()
	if got := BudgetLeft(now.Add(-time.Second), now); got != 0 {
		t.Fatalf("a past deadline left %s, want 0", got)
	}
	if got := BudgetLeft(time.Time{}, now); got != -1 {
		t.Fatalf("no deadline left %s, want -1", got)
	}
	if got := BudgetLeft(now.Add(time.Minute), now); got <= 0 || got > time.Minute {
		t.Fatalf("a minute left = %s", got)
	}
}

// TestJobEnvironment: a job's env is how it opts in to things the runner provides
// but does not decide, such as the cache at /cache. It is validated like the image
// definition's env, and it may not replace what the sandbox itself sets.
func TestJobEnvironment(t *testing.T) {
	t.Parallel()
	body := `version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    env:
      GOCACHE: /cache/go-build
      GOFLAGS: "-mod=readonly"
    steps:
      - run: go test ./...
`
	wf, problems := Parse("w.yaml", body)
	if len(problems) > 0 {
		t.Fatalf("rejected: %v", problems)
	}
	env := wf.Jobs[0].Env
	if env["GOCACHE"] != "/cache/go-build" || env["GOFLAGS"] != "-mod=readonly" {
		t.Fatalf("env = %v", env)
	}
}

func TestJobEnvironmentIsValidated(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ env, want string }{
		"bad name":      {"bad-name: x", "is not a variable name"},
		"leading digit": {"1X: x", "is not a variable name"},
		"newline":       {"X: \"one\\ntwo\"", "must be one line"},
		"reserved CI":   {"CI: \"false\"", "set by the runner"},
		"reserved home": {"HOME: \"/home/ci\"", "set by the runner"},
		"reserved tmp":  {"TMPDIR: \"/var/tmp\"", "set by the runner"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    env:\n      " + tc.env +
				"\n    steps:\n      - run: echo hi\n"
			_, problems := Parse("w.yaml", body)
			if len(problems) == 0 {
				t.Fatalf("%s was accepted", tc.env)
			}
			if !strings.Contains(strings.Join(problems, "\n"), tc.want) {
				t.Fatalf("problems = %v; want one mentioning %q", problems, tc.want)
			}
		})
	}

	// A value that is one byte over the limit is refused, not truncated.
	big := strings.Repeat("x", MaxEnvValue+1)
	body := "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    env:\n      BIG: " + big +
		"\n    steps:\n      - run: echo hi\n"
	if _, problems := Parse("w.yaml", body); len(problems) == 0 {
		t.Fatal("an oversized value was accepted")
	}
}

func TestJobSecretsArePinnedByName(t *testing.T) {
	t.Parallel()
	body := `version: 1
jobs:
  deploy:
    image-file: verify
    guest: linux-amd64
    secrets: [DEPLOY_KEY, REGISTRY_TOKEN]
    steps:
      - run: ./deploy.sh
  publish:
    image-file: verify
    guest: linux-amd64
    secrets: DEPLOY_KEY
    steps:
      - run: ./publish.sh
`
	wf, problems := Parse("w.yaml", body)
	if len(problems) > 0 {
		t.Fatalf("rejected: %v", problems)
	}
	byID := map[string]Job{}
	for _, job := range wf.Jobs {
		byID[job.ID] = job
	}
	if got := strings.Join(byID["deploy"].Secrets, ","); got != "DEPLOY_KEY,REGISTRY_TOKEN" {
		t.Fatalf("deploy secrets = %q", got)
	}
	// The one-name spelling is the obvious thing to write when there is one.
	if got := strings.Join(byID["publish"].Secrets, ","); got != "DEPLOY_KEY" {
		t.Fatalf("publish secrets = %q", got)
	}
}

func TestJobSecretsAreValidated(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ secrets, want string }{
		"lower case":    {`[deploy_key]`, "is not a secret name"},
		"leading digit": {`[1KEY]`, "is not a secret name"},
		"dash":          {`[DEPLOY-KEY]`, "is not a secret name"},
		"reserved":      {`[HOME]`, "set by the runner"},
		"repeated":      {`[KEY, KEY]`, "listed twice"},
		"too long":      {`[` + strings.Repeat("A", 65) + `]`, "at most 64"},
		"empty entry":   {`[""]`, "needs a name"},
		// A mapping is the shape someone writes when they put the value in the file.
		// It is refused by the decoder rather than by a rule of ours.
		"a value not a name": {`[{key: value}]`, "cannot unmarshal"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    secrets: " + tc.secrets +
				"\n    steps:\n      - run: echo hi\n"
			_, problems := Parse("w.yaml", body)
			if len(problems) == 0 {
				t.Fatalf("%s was accepted", tc.secrets)
			}
			if !strings.Contains(strings.Join(problems, "\n"), tc.want) {
				t.Fatalf("problems = %v; want one mentioning %q", problems, tc.want)
			}
		})
	}
}

func TestSecretNamesAreEnvironmentVariableNames(t *testing.T) {
	t.Parallel()
	if err := ValidateSecretName("DEPLOY_KEY_2"); err != nil {
		t.Fatalf("a valid name was refused: %v", err)
	}
	for _, bad := range []string{"", "lower", "WITH-DASH", "1LEADING", strings.Repeat("A", 65)} {
		if err := ValidateSecretName(bad); err == nil {
			t.Fatalf("%q was accepted", bad)
		}
	}
	if !ReservedEnvName("HOME") || ReservedEnvName("DEPLOY_KEY") {
		t.Fatal("the runner's own variables are not distinguished")
	}
}

// services was a container-runtime feature. A Paca VM has no sidecar to start one
// in, so the key is refused when the workflow is checked, with the migration named:
// a workflow that still carries it must not queue a run that can only fail setup.
func TestServicesAreRefusedWithTheMigration(t *testing.T) {
	t.Parallel()
	base := `version: 1
jobs:
  test:
    image-file: verify
    guest: linux-amd64
    network: bridge
    services:
      db:
        image-file: verify
    steps:
      - run: echo hi
`
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"one service", base},
		{"an empty declaration", strings.Replace(base, "    services:\n      db:\n        image: paca://forge.example.com/paca/images/postgres:17\n", "    services: {}\n", 1)},
		{"a null declaration", strings.Replace(base, "    services:\n      db:\n        image: paca://forge.example.com/paca/images/postgres:17\n", "    services:\n", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse(".vole/workflows/x.yaml", tc.src)
			if len(problems) == 0 {
				t.Fatalf("accepted a workflow with services:\n%s", tc.src)
			}
			joined := strings.Join(problems, "\n")
			for _, want := range []string{"services are not supported", "run the server in a step", "image"} {
				if !strings.Contains(joined, want) {
					t.Fatalf("the refusal does not mention %q:\n%s", want, joined)
				}
			}
		})
	}
}

func TestArtifactHandoffWorkflowParses(t *testing.T) {
	t.Parallel()
	src := `version: 1
on:
  workflow-run:
    workflows: [build]
    jobs: [build]
    types: [succeeded, failed]
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo build
    artifacts:
      - name: binary
        path: dist/tool
  package:
    needs: [build]
    image-file: verify
    guest: linux-amd64
    inputs:
      - artifact: binary
        from: build
        path: tools/tool
    steps:
      - run: echo package
  publish:
    image-file: verify
    guest: linux-amd64
    inputs:
      - artifact: release
        from: run
        path: release
    steps:
      - run: echo publish
`
	wf, problems := Parse(".vole/workflows/release.yaml", src)
	if len(problems) > 0 {
		t.Fatalf("valid handoff workflow rejected: %v", problems)
	}
	if wf.WorkflowsDone == nil || len(wf.WorkflowsDone.Types) != 2 ||
		wf.WorkflowsDone.Workflows[0] != "build" || wf.WorkflowsDone.Jobs[0] != "build" {
		t.Fatalf("workflow-run trigger = %+v", wf.WorkflowsDone)
	}
	jobs := map[string]Job{}
	for _, job := range wf.Jobs {
		jobs[job.ID] = job
	}
	if got := jobs["build"].Artifacts; len(got) != 1 || got[0].Name != "binary" {
		t.Fatalf("named artifacts = %+v", got)
	}
	if got := jobs["package"].Needs; len(got) != 1 || got[0] != "build" {
		t.Fatalf("needs = %+v", got)
	}
	if got := jobs["package"].Inputs; len(got) != 1 ||
		got[0].Artifact != "binary" || got[0].From != "build" || got[0].Path != "tools/tool" {
		t.Fatalf("package inputs = %+v", got)
	}
	if got := jobs["publish"].Inputs; len(got) != 1 || got[0].From != "run" {
		t.Fatalf("publish inputs = %+v", got)
	}
	ev := EventContext{Kind: "workflow_run", Action: "succeeded", Workflow: ".vole/workflows/build.yaml", WorkflowName: "build", Job: "build"}
	if !wf.AppliesToEvent(ev) {
		t.Fatal("workflow-run trigger did not match its producer")
	}
	ev.Action = "canceled"
	if wf.AppliesToEvent(ev) {
		t.Fatal("workflow-run trigger matched an undeclared result")
	}
	ev.Action = "succeeded"
	ev.Job = "other"
	if wf.AppliesToEvent(ev) {
		t.Fatal("workflow-run trigger ignored its job filter")
	}
}

// A combined-result success is opt-in: the default succeeded trigger is for
// ordinary build handoffs, not every candidate merge. Failed combined results use
// the normal result filters.
func TestCombinedWorkflowRunMatching(t *testing.T) {
	t.Parallel()
	parse := func(trigger string) *Workflow {
		t.Helper()
		src := `version: 1
on:
  workflow-run:
` + trigger + `jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`
		wf, problems := Parse(".vole/workflows/handoff.yaml", src)
		if len(problems) > 0 {
			t.Fatalf("valid workflow rejected: %v", problems)
		}
		return wf
	}
	implicit := parse("    workflows: [build]\n    jobs: [build]\n")
	explicit := parse("    workflows: [build]\n    jobs: [build]\n    types: [succeeded]\n")
	failed := parse("    workflows: [build]\n    jobs: [build]\n    types: [failed]\n")
	succeeded := EventContext{Kind: "workflow_run", Action: "succeeded",
		Workflow: ".vole/workflows/build.yaml", WorkflowName: "build", Job: "build"}
	if !implicit.AppliesToEvent(succeeded) {
		t.Fatal("an ordinary succeeded run did not match the default trigger")
	}
	succeeded.Combined = true
	if implicit.AppliesToEvent(succeeded) {
		t.Fatal("a combined-result success matched the default succeeded trigger")
	}
	if !explicit.AppliesToEvent(succeeded) {
		t.Fatal("a combined-result success did not match an explicit succeeded trigger")
	}
	failedCombined := EventContext{Kind: "workflow_run", Action: "failed",
		Workflow: ".vole/workflows/build.yaml", WorkflowName: "build", Job: "build", Combined: true}
	if !failed.AppliesToEvent(failedCombined) {
		t.Fatal("a failed combined result did not match a failed trigger")
	}
	wrongJob := failedCombined
	wrongJob.Job = "other"
	if failed.AppliesToEvent(wrongJob) {
		t.Fatal("a failed combined result ignored the job filter")
	}
	wrongWorkflow := failedCombined
	wrongWorkflow.Workflow = ".vole/workflows/other.yaml"
	wrongWorkflow.WorkflowName = "other"
	if failed.AppliesToEvent(wrongWorkflow) {
		t.Fatal("a failed combined result ignored the workflow filter")
	}
}

func TestWorkflowRunBranchFilter(t *testing.T) {
	t.Parallel()
	parse := func(trigger string) (*Workflow, []string) {
		t.Helper()
		src := `version: 1
on:
  workflow-run:
` + trigger + `jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`
		return Parse(".vole/workflows/handoff.yaml", src)
	}
	wf, problems := parse("    workflows: [build]\n    jobs: [test]\n    branches: [\"*\", \"!main\"]\n")
	if len(problems) > 0 {
		t.Fatalf("valid branch filter rejected: %v", problems)
	}
	base := EventContext{Kind: "workflow_run", Action: "succeeded",
		Workflow: ".vole/workflows/build.yaml", WorkflowName: "build", Job: "test"}
	feature := base
	feature.Branch = "contrib/alice/fix"
	if !wf.AppliesToEvent(feature) {
		t.Fatal("branch filter did not match a non-main branch")
	}
	main := base
	main.Branch = "main"
	if wf.AppliesToEvent(main) {
		t.Fatal("branch filter matched excluded main")
	}
	tag := base
	tag.Branch = ""
	if wf.AppliesToEvent(tag) {
		t.Fatal("branch filter matched a tag producer with no branch")
	}

	unrestricted, problems := parse("    workflows: [build]\n    jobs: [test]\n")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if !unrestricted.AppliesToEvent(main) || !unrestricted.AppliesToEvent(tag) {
		t.Fatal("omitted branches did not match every producer")
	}

	empty, problems := parse("    workflows: [build]\n    jobs: [test]\n    branches: []\n")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	if empty.AppliesToEvent(feature) || empty.WorkflowsDone == nil || empty.WorkflowsDone.Branches == nil {
		t.Fatal("an explicit empty branches list did not match no branch")
	}

	for _, invalid := range []string{
		"    branches: [\"!\"]\n",
		"    branches: [\"main..x\"]\n",
		"    branches: [\"has space\"]\n",
	} {
		if _, problems := parse(invalid); len(problems) == 0 {
			t.Fatalf("invalid branch filter accepted: %s", invalid)
		}
	}
}

func TestArtifactHandoffValidation(t *testing.T) {
	t.Parallel()
	base := `version: 1
on:
  workflow-run:
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo build
    artifacts:
      - name: binary
        path: dist/tool
  package:
    needs: [build]
    image-file: verify
    guest: linux-amd64
    inputs:
      - artifact: binary
        from: build
        path: tools/tool
    steps:
      - run: echo package
`
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"unknown need", strings.Replace(base, "needs: [build]", "needs: [missing]", 1), "not a job in this workflow"},
		{"self need", strings.Replace(base, "needs: [build]", "needs: [package]", 1), "cannot need itself"},
		{"cycle", strings.Replace(base, "  build:\n    image-file: verify", "  build:\n    needs: [package]\n    image-file: verify", 1), "dependency cycle"},
		{"input job not in needs", strings.Replace(base, "needs: [build]", "needs: []", 1), "must also be listed"},
		{"missing source artifact", strings.Replace(base, "artifact: binary", "artifact: missing", 1), "does not declare named artifact"},
		{"duplicate named artifact", strings.Replace(base, "  package:\n    needs: [build]", "  package:\n    needs: [build]\n    artifacts:\n      - name: binary\n        path: out\n", 1), "already declared"},
		{"bad artifact name", strings.Replace(base, "name: binary", "name: Bad Name", 1), "not an artifact name"},
		{"from run without trigger", strings.Replace(strings.Replace(base, "on:\n  workflow-run:\n", "", 1), "from: build", "from: run", 1), `"run" needs an on.workflow-run trigger`},
		{"bad input path", strings.Replace(base, "path: tools/tool", "path: ../tool", 1), "must not contain"},
		{"bad workflow-run type", strings.Replace(base, "on:\n  workflow-run:\n", "on:\n  workflow-run:\n    types: [maybe]\n", 1), "not a run result"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse(".vole/workflows/handoff.yaml", tc.src)
			if len(problems) == 0 {
				t.Fatalf("accepted invalid workflow:\n%s", tc.src)
			}
			joined := strings.Join(problems, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}
}

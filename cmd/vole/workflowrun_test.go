package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeWorkflowFile(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, ".vole", "workflows", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// captureStderrErr runs fn with stderr redirected and returns both what it said
// and the error it returned, because a failed run has to be asserted on too.
func captureStderrErr(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	runErr := fn()
	_ = w.Close()
	os.Stderr = old
	return <-done, runErr
}

func selectionFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  one:
    image: alpine:3.22
    steps:
      - run: printf one > one.txt
  two:
    image: alpine:3.22
    steps:
      - run: printf two > two.txt
`)
	writeWorkflowFile(t, root, "release.yaml", `version: 1
on:
  push:
    tags: ['v*']
jobs:
  ship:
    image: alpine:3.22
    steps:
      - run: printf ship > ship.txt
`)
	return root
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestWorkflowRunExecutesInWorkingTree is the contract: a local run uses the
// checkout, ignores what a push would use to decide where and whether to run,
// and says plainly what it did not publish.
func TestWorkflowHelp(t *testing.T) {
	stdout := captureStdout(t, func() error {
		return cmdWorkflow([]string{"--help"})
	})
	if !strings.Contains(stdout, "run") || !strings.Contains(stdout, "without a server") {
		t.Fatalf("help does not describe a local run:\n%s", stdout)
	}
}

func TestWorkflowRunExecutesInWorkingTree(t *testing.T) {
	t.Setenv("CI", "false")
	t.Setenv("VOLE_CI", "false")
	t.Setenv("VOLE_CI_LOCAL", "false")

	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
on:
  push:
    branches: [never-runs]
jobs:
  test:
    runs-on: [some-other-machine]
    artifacts:
      - path: built.txt
    pages:
      path: site/
    image: alpine:3.22
    steps:
      - name: first
        run: |
          printf '%s|%s|%s' "$CI" "$VOLE_CI" "$VOLE_CI_LOCAL" > env.txt
          printf 'built\n' > built.txt
      - name: second
        run: printf 'second\n' > second.txt
`)

	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root})
	})
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	}

	if got := readTestFile(t, filepath.Join(root, "env.txt")); got != "true|1|1" {
		t.Fatalf("step environment = %q, want true|1|1", got)
	}
	if got := readTestFile(t, filepath.Join(root, "built.txt")); got != "built\n" {
		t.Fatalf("built.txt = %q", got)
	}
	if got := readTestFile(t, filepath.Join(root, "second.txt")); got != "second\n" {
		t.Fatalf("second.txt = %q", got)
	}
	for _, want := range []string{
		"=== .vole/workflows/ci.yaml · test",
		"--- first",
		"--- second",
		"note: a local run does not publish artifacts",
		"note: a local run does not deploy the site",
		"ok: 1 job(s)",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("output does not mention %q:\n%s", want, stderr)
		}
	}
}

func TestWorkflowRunSelectsJobsAndWorkflows(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		files map[string]bool
	}{
		{
			name:  "all jobs",
			args:  []string{"run"},
			files: map[string]bool{"one.txt": true, "two.txt": true, "ship.txt": true},
		},
		{
			name:  "named workflow",
			args:  []string{"run", "ci"},
			files: map[string]bool{"one.txt": true, "two.txt": true, "ship.txt": false},
		},
		{
			name:  "named workflow with extension",
			args:  []string{"run", "ci.yaml"},
			files: map[string]bool{"one.txt": true, "two.txt": true, "ship.txt": false},
		},
		{
			name:  "job in every workflow",
			args:  []string{"run", "--job", "one"},
			files: map[string]bool{"one.txt": true, "two.txt": false, "ship.txt": false},
		},
		{
			name:  "job in one workflow",
			args:  []string{"run", "release.yaml", "-j", "ship"},
			files: map[string]bool{"one.txt": false, "two.txt": false, "ship.txt": true},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := selectionFixture(t)
			args := append(append([]string{}, tc.args...), "--dir", root)
			stderr, err := captureStderrErr(t, func() error {
				return cmdWorkflow(args)
			})
			if err != nil {
				t.Fatalf("run: %v\n%s", err, stderr)
			}
			for name, want := range tc.files {
				if got := fileExists(filepath.Join(root, name)); got != want {
					t.Fatalf("%s exists = %v, want %v\n%s", name, got, want, stderr)
				}
			}
		})
	}
}

// TestWorkflowRunDoesNotRunAWorkflowTwice: naming a workflow twice is still one
// selection, not two runs of the same jobs.
func TestWorkflowRunDoesNotRunAWorkflowTwice(t *testing.T) {
	root := selectionFixture(t)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "ci", "ci"})
	})
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr)
	}
	if n := strings.Count(stderr, "=== .vole/workflows/ci.yaml · one\n"); n != 1 {
		t.Fatalf("job one ran %d times:\n%s", n, stderr)
	}
}

func TestWorkflowRunStopsWithStepStatus(t *testing.T) {
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  fail:
    image: alpine:3.22
    steps:
      - name: first
        run: printf 'before\n' > before.txt
      - name: stop
        run: exit 7
      - name: never
        run: printf 'after\n' > after.txt
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root})
	})
	if err == nil {
		t.Fatalf("a failing step did not fail the command:\n%s", stderr)
	}
	var ec interface{ ExitCode() int }
	if !errors.As(err, &ec) || ec.ExitCode() != 7 {
		t.Fatalf("error = %v, want exit status 7", err)
	}
	if !strings.Contains(stderr, `step "stop" exited 7`) {
		t.Fatalf("output does not name the failing step:\n%s", stderr)
	}
	if fileExists(filepath.Join(root, "after.txt")) {
		t.Fatal("a step after the failure ran")
	}
}

func TestWorkflowRunTimesOutAStep(t *testing.T) {
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  slow:
    image: alpine:3.22
    steps:
      - name: wait
        run: sleep 10
        timeout: 100ms
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root})
	})
	if err == nil {
		t.Fatalf("a timed-out step did not fail the command:\n%s", stderr)
	}
	var ec interface{ ExitCode() int }
	if !errors.As(err, &ec) || ec.ExitCode() != 1 {
		t.Fatalf("error = %v, want exit status 1", err)
	}
	if !strings.Contains(stderr, `step "wait" timed out after 100ms`) {
		t.Fatalf("output does not mention the timeout:\n%s", stderr)
	}
}

func TestWorkflowRunUnknownSelection(t *testing.T) {
	root := selectionFixture(t)

	// A job name belongs after --job, not in the workflow position.
	_, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "one"})
	})
	if !isUsageErr(err) {
		t.Fatalf("error = %v, want a usage error", err)
	}
	for _, want := range []string{"no workflow matches", "ci.yaml", "release.yaml", "--job"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error does not mention %q: %v", want, err)
		}
	}
	if fileExists(filepath.Join(root, "one.txt")) {
		t.Fatal("a job name used as a workflow ran something")
	}

	_, err = captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "ci", "--job", "nope"})
	})
	if !isUsageErr(err) {
		t.Fatalf("error = %v, want a usage error", err)
	}
	for _, want := range []string{"no job matches", "one", "two"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error does not mention %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "ship") {
		t.Fatalf("the job error lists a job from an unselected workflow: %v", err)
	}
}

func TestWorkflowRunWithNoWorkflows(t *testing.T) {
	root := t.TempDir()
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root})
	})
	if err != nil {
		t.Fatalf("run in a tree with no workflows: %v", err)
	}
	if !strings.Contains(stderr, "no workflows in") {
		t.Fatalf("output does not say there was nothing to run:\n%s", stderr)
	}
}

func TestWorkflowRunRejectsAnInvalidWorkflow(t *testing.T) {
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", "version: 1\njobs: {}\n")
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root})
	})
	if err == nil || !strings.Contains(err.Error(), "problem(s)") {
		t.Fatalf("error = %v, want a validation failure", err)
	}
	if !strings.Contains(stderr, "at least one job") {
		t.Fatalf("the validator's message was not shown:\n%s", stderr)
	}
}

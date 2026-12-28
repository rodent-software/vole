package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkflowRunResolvesReusableWorkflowLocally(t *testing.T) {
	fakeRuntime(t)
	base := t.TempDir()
	src := t.TempDir()
	runGitCmd := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.test",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.test")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGitCmd(src, "init", "-q", "-b", "main")
	write := func(root, rel, body string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	const image = `version: v1alpha3
name: verify
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`
	const called = `version: 1
on:
  workflow-call:
jobs:
  review:
    guest: linux-amd64
    image-file: verify
    steps:
      - run: |
          test -n "$VOLE_LIBRARY_ROOT"
          echo "$VOLE_LIBRARY_ROOT" > library-root.txt
          /opt/vole-library/.vole/agents/review.sh
`
	write(src, ".vole/images/verify.yaml", image, 0o644)
	write(src, ".vole/agents/review.sh", "#!/bin/sh\necho library-local > local.txt\n", 0o755)
	write(src, ".vole/workflows/reviewer.yaml", called, 0o644)
	runGitCmd(src, "add", "-A")
	runGitCmd(src, "commit", "-qm", "library")
	commit := runGitCmd(src, "rev-parse", "HEAD")
	lib := filepath.Join(base, "factory.git")
	runGitCmd("", "clone", "-q", "--bare", src, lib)
	remote := "file://" + filepath.ToSlash(filepath.Join(base, "caller.git"))

	root := t.TempDir()
	write(root, ".vole/workflows/ci.yaml", `version: 1
jobs:
  review:
    uses: factory/.vole/workflows/reviewer.yaml@`+commit+`
`, 0o644)

	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64", "--remote", remote})
	})
	if err != nil {
		t.Fatalf("local reusable run: %v\n%s", err, stderr)
	}
	if got := strings.TrimSpace(readTestFile(t, filepath.Join(root, "library-root.txt"))); got != "/opt/vole-library" {
		t.Fatalf("VOLE_LIBRARY_ROOT = %q", got)
	}
	if got := strings.TrimSpace(readTestFile(t, filepath.Join(root, "local.txt"))); got != "library-local" {
		t.Fatalf("library script output = %q", got)
	}
	if !strings.Contains(stderr, "library source: factory/.vole/workflows/reviewer.yaml@"+commit) {
		t.Fatalf("local run lacks library provenance:\n%s", stderr)
	}
}

func TestWorkflowRunReportsUnresolvableReusableWorkflow(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(".vole/workflows/ci.yaml", `version: 1
jobs:
  review:
    uses: factory/.vole/workflows/reviewer.yaml@0123456789abcdef0123456789abcdef01234567
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root})
	})
	if err == nil {
		t.Fatal("unresolvable reusable workflow was ignored")
	}
	if !strings.Contains(stderr, "not a git checkout") || !strings.Contains(stderr, "factory@0123456789abcdef0123456789abcdef01234567") {
		t.Fatalf("local run error is not actionable:\n%s", stderr)
	}
}

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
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
    inputs:
      model:
        type: string
        default: default-model
      extra:
        type: string
        default: from-default
jobs:
  review:
    guest: linux-amd64
    image-file: verify
    steps:
      - run: |
          set -eu
          test -n "$VOLE_LIBRARY_ROOT"
          test -n "$VOLE_EVENT_PATH"
          echo "$VOLE_LIBRARY_ROOT" > library-root.txt
          printf '%s|%s' "$VOLE_EVENT" "$VOLE_EVENT_ACTION" > event-env.txt
          cp "$VOLE_EVENT_PATH" event.json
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
    with:
      model: deepseek/deepseek-flash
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
	if got := readTestFile(t, filepath.Join(root, "event-env.txt")); got != "workflow_dispatch|dispatched" {
		t.Fatalf("local call event env = %q", got)
	}
	var payload struct {
		Event  string            `json:"event"`
		Action string            `json:"action"`
		Inputs map[string]string `json:"inputs"`
	}
	if err := json.Unmarshal([]byte(readTestFile(t, filepath.Join(root, "event.json"))), &payload); err != nil {
		t.Fatalf("local call event payload is not JSON: %v", err)
	}
	if payload.Event != "workflow_dispatch" || payload.Action != "dispatched" ||
		payload.Inputs["model"] != "deepseek/deepseek-flash" || payload.Inputs["extra"] != "from-default" {
		t.Fatalf("local call event payload = %+v", payload)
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

func TestWorkflowRunRejectsOversizedLocalCallPayload(t *testing.T) {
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
	var inputs strings.Builder
	for i := 0; i < ci.MaxDispatchInputs; i++ {
		fmt.Fprintf(&inputs, "      in%d:\n        type: string\n", i)
	}
	called := fmt.Sprintf(`version: 1
on:
  workflow-call:
    inputs:
%sjobs:
  review:
    guest: linux-amd64
    image-file: verify
    steps:
      - run: printf ran > ran.txt
`, inputs.String())
	write(src, ".vole/images/verify.yaml", image, 0o644)
	write(src, ".vole/workflows/reviewer.yaml", called, 0o644)
	runGitCmd(src, "add", "-A")
	runGitCmd(src, "commit", "-qm", "library")
	commit := runGitCmd(src, "rev-parse", "HEAD")
	runGitCmd("", "clone", "-q", "--bare", src, filepath.Join(base, "factory.git"))
	remote := "file://" + filepath.ToSlash(filepath.Join(base, "caller.git"))

	big := strings.Repeat(`"`, ci.MaxDispatchValueBytes)
	var with strings.Builder
	for i := 0; i < ci.MaxDispatchInputs; i++ {
		fmt.Fprintf(&with, "      in%d: '%s'\n", i, big)
	}
	root := t.TempDir()
	write(root, ".vole/workflows/ci.yaml", fmt.Sprintf(`version: 1
jobs:
  review:
    uses: factory/.vole/workflows/reviewer.yaml@%s
    with:
%s`, commit, with.String()), 0o644)

	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64", "--remote", remote})
	})
	if err == nil || !strings.Contains(err.Error(), "event payload") || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversized local call payload error = %v\n%s", err, stderr)
	}
	if fileExists(filepath.Join(root, "ran.txt")) {
		t.Fatal("a local job ran with an oversized call payload")
	}
}

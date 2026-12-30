package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkflowCheckResolvesLocalAndReportsRemoteUnavailable(t *testing.T) {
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
	write(".vole/images/go.yaml", validScratchImageForTest)
	write(".vole/workflows/ci.yaml", `version: 1
jobs:
  test:
    image-file: go
    guest: linux-amd64
    steps:
      - run: true
`)
	stderr, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"check", "--dir", root})
	})
	if err != nil {
		t.Fatalf("local workflow check failed: %v\n%s", err, stderr)
	}

	// A remote reference outside a git checkout reports an actionable resolution
	// error rather than silently accepting an unresolved definition.
	write(".vole/workflows/ci.yaml", `version: 1
jobs:
  test:
    image-file:
      repo: factory
      path: .vole/images/agent.yaml
      ref: 0123456789abcdef0123456789abcdef01234567
    guest: linux-amd64
    steps:
      - run: true
`)
	stderr, err = captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"check", "--dir", root})
	})
	if err == nil {
		t.Fatal("remote reference in a non-git directory was accepted")
	}
	if !strings.Contains(stderr, "factory:.vole/images/agent.yaml@0123456789abcdef0123456789abcdef01234567") ||
		!strings.Contains(stderr, "not a git checkout") {
		t.Fatalf("unresolved remote error is not actionable:\n%s", stderr)
	}
	if strings.Contains(stderr, "version: v1alpha3") {
		t.Fatalf("error leaked image content:\n%s", stderr)
	}

	// Malformed syntax is rejected locally before any resolution is attempted.
	write(".vole/workflows/ci.yaml", `version: 1
jobs:
  test:
    image-file:
      repo: factory
      path: .vole/images/agent.yaml
      ref: abcdef01
    guest: linux-amd64
    steps:
      - run: true
`)
	stderr, err = captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"check", "--dir", root})
	})
	if err == nil || !strings.Contains(stderr, "immutable full-length commit SHA") {
		t.Fatalf("malformed ref check = %v\n%s", err, stderr)
	}
}

const validScratchImageForTest = `version: v1alpha3
name: go
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`

func TestWorkflowCheckResolvesSharedJobDefinitionFromPinnedLibrary(t *testing.T) {
	base := t.TempDir()
	src := t.TempDir()
	lib := filepath.Join(base, "factory.git")
	run := func(dir string, args ...string) string {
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
	run(src, "init", "-q", "-b", "main")
	write := func(rel, body string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	const image = `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`
	const called = `version: 1
inputs:
  model:
    type: string
    default: default-model
secrets:
  API_KEY:
    required: true
job:
  guest: linux-amd64
  image-file: agent
  secrets: [API_KEY]
  steps:
    - run: bash "$VOLE_LIBRARY_ROOT/.vole/agents/review.sh"
`
	write(".vole/images/agent.yaml", image, 0o644)
	write(".vole/agents/review.sh", "#!/bin/sh\ntrue\n", 0o755)
	write(".vole/jobs/reviewer.yaml", called, 0o644)
	run(src, "add", "-A")
	run(src, "commit", "-qm", "library")
	commit := run(src, "rev-parse", "HEAD")
	run("", "clone", "-q", "--bare", src, lib)

	root := t.TempDir()
	caller := `version: 1
on:
  issue:
jobs:
  review:
    uses: factory/.vole/jobs/reviewer.yaml@` + commit + `
    with:
      model: deepseek/deepseek-flash
    secrets:
      API_KEY: MODEL_API_KEY
`
	p := filepath.Join(root, ".vole/workflows/ci.yaml")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(caller), 0o644); err != nil {
		t.Fatal(err)
	}
	remote := "file://" + filepath.ToSlash(filepath.Join(base, "caller.git"))
	out, errs, err := captureCommand(t, func() error {
		return cmdWorkflow([]string{"check", "--dir", root, "--remote", remote})
	})
	if err != nil {
		t.Fatalf("workflow check failed: %v\n%s\n%s", err, out, errs)
	}
	if !strings.Contains(out, "ok: 1 workflow") {
		t.Fatalf("check output = %q", out)
	}

	// Wrong commit bytes are refused; a mutable ref is refused before resolution.
	other := strings.Repeat("0", 40)
	if err := os.WriteFile(p, []byte(strings.Replace(caller, commit, other, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := captureCommand(t, func() error {
		return cmdWorkflow([]string{"check", "--dir", root, "--remote", remote})
	})
	if err == nil || !strings.Contains(stderr, "does not exist") {
		t.Fatalf("wrong commit check = %v\n%s", err, stderr)
	}
}

func TestWorkflowCheckValidatesRemoteImagesInsideSharedJobDefinitions(t *testing.T) {
	base := t.TempDir()
	src := t.TempDir()
	run := func(dir string, args ...string) string {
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
	run(src, "init", "-q", "-b", "main")
	writeSrc := func(rel, body string) {
		t.Helper()
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commitSrc := func() string {
		t.Helper()
		run(src, "add", "-A")
		run(src, "commit", "-qm", "library")
		return run(src, "rev-parse", "HEAD")
	}

	image := `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: true
`
	writeSrc(".vole/images/agent.yaml", image)
	commit := commitSrc()
	run("", "clone", "-q", "--bare", src, filepath.Join(base, "factory.git"))
	remote := "file://" + filepath.ToSlash(filepath.Join(base, "caller.git"))

	root := t.TempDir()
	definitionPath := filepath.Join(root, ".vole", "jobs", "reviewer.yaml")
	if err := os.MkdirAll(filepath.Dir(definitionPath), 0o755); err != nil {
		t.Fatal(err)
	}
	definition := func(ref string) string {
		return `version: 1
job:
  guest: linux-amd64
  image-file:
    repo: factory
    path: .vole/images/agent.yaml
    ref: ` + ref + `
  steps:
    - run: true
`
	}
	if err := os.WriteFile(definitionPath, []byte(definition(commit)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errs, err := captureCommand(t, func() error {
		return cmdWorkflow([]string{"check", "--dir", root, "--remote", remote})
	})
	if err != nil {
		t.Fatalf("valid remote image in job definition rejected: %v\n%s\n%s", err, out, errs)
	}

	// A broken remote image is reported against the definition file.
	writeSrc(".vole/images/agent.yaml", strings.Replace(image, "name: agent", "name: wrong", 1))
	badCommit := commitSrc()
	run("", "clone", "-q", "--bare", src, filepath.Join(base, "factory-bad.git"))
	if err := os.Rename(filepath.Join(base, "factory.git"), filepath.Join(base, "factory-old.git")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(base, "factory-bad.git"), filepath.Join(base, "factory.git")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(definitionPath, []byte(definition(badCommit)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, errs, err = captureCommand(t, func() error {
		return cmdWorkflow([]string{"check", "--dir", root, "--remote", remote})
	})
	if err == nil {
		t.Fatal("broken remote image in job definition was accepted")
	}
	for _, want := range []string{".vole/jobs/reviewer.yaml", "job.image-file", "must match the definition name"} {
		if !strings.Contains(errs, want) {
			t.Fatalf("workflow check error does not mention %q:\n%s", want, errs)
		}
	}
}

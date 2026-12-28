package main

import (
	"os"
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
      ref: main
    guest: linux-amd64
    steps:
      - run: true
`)
	stderr, err = captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"check", "--dir", root})
	})
	if err == nil || !strings.Contains(stderr, "immutable full-length commit SHA") {
		t.Fatalf("mutable ref check = %v\n%s", err, stderr)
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

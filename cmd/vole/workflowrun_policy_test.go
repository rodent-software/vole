package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkflowRunAppliesJobAndOperatorPolicies(t *testing.T) {
	state := fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    policy:
      version: 1
      default: deny
      rules:
        - action: allow
          ip: 10.20.0.0/16
          ports: [443]
          protocols: [tcp]
    steps:
      - run: printf 'ok\n' > policy.txt
`)
	if _, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64", "--policy", "closed"})
	}); err != nil {
		t.Fatalf("run: %v", err)
	}
	name := fmt.Sprintf("vole-workflow-run-%d-build", os.Getpid())
	if got := strings.TrimSpace(readTestFile(t, filepath.Join(state, "network."+name))); got != "nat" {
		t.Fatalf("network = %q, want nat for a policy job", got)
	}
	calls := runtimeCalls(t, state)
	if !strings.Contains(calls, "policy closed") {
		t.Fatalf("operator policy was not passed to Paca:\n%s", calls)
	}
	if !strings.Contains(calls, "policy /") {
		t.Fatalf("job policy document was not passed to Paca:\n%s", calls)
	}
	content := readTestFile(t, filepath.Join(state, "policy.content"))
	if !strings.Contains(content, "default: deny") || !strings.Contains(content, "10.20.0.0/16") {
		t.Fatalf("pinned policy content = %q", content)
	}
}

func TestWorkflowRunRefusesInvalidPolicySource(t *testing.T) {
	fakeRuntime(t)
	root := t.TempDir()
	writeWorkflowFile(t, root, "ci.yaml", `version: 1
jobs:
  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: true
`)
	_, err := captureStderrErr(t, func() error {
		return cmdWorkflow([]string{"run", "--dir", root, "--guest", "linux-amd64", "--policy", filepath.Join(root, "missing.yaml")})
	})
	if err == nil || !strings.Contains(err.Error(), "--policy") {
		t.Fatalf("invalid operator policy error = %v", err)
	}
}

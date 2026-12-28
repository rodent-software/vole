package client

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A Windows local remote such as C:/repos/demo.git has a colon but is not an
// SSH remote. Image resolution must fall through to the local sibling repository
// rather than entering the SSH branch.
func TestResolveImageTreatsColonLocalRemoteAsLocal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test creates a POSIX directory named C: to mimic a Windows path")
	}
	const definition = `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo local
`
	source := t.TempDir()
	runGit(t, source, "init", "-q", "-b", "main")
	runGit(t, source, "config", "user.email", "test@example.test")
	runGit(t, source, "config", "user.name", "test")
	image := filepath.Join(source, ".vole", "images", "agent.yaml")
	if err := os.MkdirAll(filepath.Dir(image), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(image, []byte(definition), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, source, "add", ".vole/images/agent.yaml")
	runGit(t, source, "commit", "-qm", "image")
	commit := strings.TrimSpace(runGit(t, source, "rev-parse", "HEAD"))

	base := t.TempDir()
	target := filepath.Join(base, "C:", "repos", "factory.git")
	runGit(t, "", "clone", "-q", "--bare", source, target)
	remote := "C:/repos/factory.git"
	if _, _, _, err := ParseSSHRemote(remote); err == nil {
		t.Fatalf("ParseSSHRemote(%q) accepted a Windows drive path", remote)
	}
	got, err := ResolveImage(filepath.Join(base, ".git"), remote,
		"factory", ".vole/images/agent.yaml", commit)
	if err != nil {
		t.Fatalf("resolve local colon remote: %v", err)
	}
	if got != definition {
		t.Fatalf("definition mismatch: %q", got)
	}
}

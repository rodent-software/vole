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

// Reading a sibling repository directly enforces the same 64 KiB image limit as
// the server resolver, checking the blob size before reading its contents.
func TestResolveImageRejectsOversizedLocalSibling(t *testing.T) {
	const definition = `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo local
`
	oversized := definition + strings.Repeat("# padding to exceed the image limit\n", 2000)
	if len(oversized) <= 64<<10 {
		t.Fatalf("test content is only %d bytes", len(oversized))
	}
	source := t.TempDir()
	runGit(t, source, "init", "-q", "-b", "main")
	runGit(t, source, "config", "user.email", "test@example.test")
	runGit(t, source, "config", "user.name", "test")
	image := filepath.Join(source, ".vole", "images", "agent.yaml")
	if err := os.MkdirAll(filepath.Dir(image), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(image, []byte(oversized), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, source, "add", ".vole/images/agent.yaml")
	runGit(t, source, "commit", "-qm", "image")
	commit := strings.TrimSpace(runGit(t, source, "rev-parse", "HEAD"))

	base := t.TempDir()
	target := filepath.Join(base, "factory.git")
	runGit(t, "", "clone", "-q", "--bare", source, target)
	_, err := ResolveImage(filepath.Join(base, ".git"), fileURLOf(target),
		"factory", ".vole/images/agent.yaml", commit)
	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversized local image error = %v", err)
	}
}

// A file URL remote resolves the sibling repository on every platform. On
// Windows the URL path is /C:/... and must be normalized before the absolute
// path check, or it would be joined under the git directory instead.
func TestResolveImageAcceptsFileURLRemote(t *testing.T) {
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
	target := filepath.Join(base, "factory.git")
	runGit(t, "", "clone", "-q", "--bare", source, target)
	got, err := ResolveImage(filepath.Join(base, ".git"), fileURLOf(target),
		"factory", ".vole/images/agent.yaml", commit)
	if err != nil {
		t.Fatalf("resolve file URL remote: %v", err)
	}
	if got != definition {
		t.Fatalf("definition mismatch: %q", got)
	}
}

func TestNormalizeFileURLPathWindowsDrive(t *testing.T) {
	if got := normalizeFileURLPath("/C:/repos/factory.git", "windows"); got != "C:/repos/factory.git" {
		t.Fatalf("windows drive path = %q", got)
	}
	if got := normalizeFileURLPath("/srv/repos/factory.git", "windows"); got != "/srv/repos/factory.git" {
		t.Fatalf("windows UNC-style path changed: %q", got)
	}
	if got := normalizeFileURLPath("/C:/repos/factory.git", "linux"); got != "/C:/repos/factory.git" {
		t.Fatalf("POSIX path changed: %q", got)
	}
}

// fileURLOf renders an absolute path as a file:// URL, including the extra slash
// a Windows drive path needs: C:/repos/factory.git becomes file:///C:/repos/factory.git.
func fileURLOf(path string) string {
	urlPath := filepath.ToSlash(path)
	if !strings.HasPrefix(urlPath, "/") {
		urlPath = "/" + urlPath
	}
	return "file://" + urlPath
}

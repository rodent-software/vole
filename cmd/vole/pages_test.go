package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A site is a branch, so these tests assert on the branch the far side ends up
// with — not on the intermediate commits. A bare repository on disk stands in for
// the server: `git push` is the same push either way.

func bareRemote(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "site.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", "-b", "main", dir).CombinedOutput(); err != nil {
		t.Fatalf("init bare: %v: %s", err, out)
	}
	return dir
}

func cloneWithRemote(t *testing.T, remote string) string {
	t.Helper()
	dir := t.TempDir()
	runGitDir(t, dir, "init", "-q", "-b", "main")
	runGitDir(t, dir, "remote", "add", "origin", remote)
	return dir
}

func runGitDir(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func remoteRef(t *testing.T, remote, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "-C", remote, "rev-parse", "--verify", "--quiet", ref)
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func remoteFile(t *testing.T, remote, ref, path string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", remote, "cat-file", "-p", ref+":"+path).Output()
	if err != nil {
		return "" // not in the tree
	}
	return string(out)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestPagesDeployIsASnapshot is the whole point of the command: the branch's tree
// becomes the directory, so a file deleted from the build stops being served
// instead of living on until someone notices.
func TestPagesDeployIsASnapshot(t *testing.T) {
	remote := bareRemote(t)
	work := cloneWithRemote(t, remote)
	t.Chdir(work)

	dist := filepath.Join(work, "dist")
	writeFile(t, filepath.Join(dist, "index.html"), "<h1>v1</h1>\n")
	writeFile(t, filepath.Join(dist, "assets", "app.css"), "body{color:#000}\n")
	writeFile(t, filepath.Join(dist, ".nojekyll"), "") // dotfiles are part of a site

	if err := cmdPages([]string{"deploy", "dist"}); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if got := remoteFile(t, remote, "refs/heads/pages", "index.html"); got != "<h1>v1</h1>\n" {
		t.Fatalf("published index.html = %q", got)
	}
	if got := remoteFile(t, remote, "refs/heads/pages", "assets/app.css"); got == "" {
		t.Fatal("nested file was not published")
	}
	if _, err := exec.Command("git", "-C", remote, "cat-file", "-e", "refs/heads/pages:.nojekyll").Output(); err != nil {
		t.Fatal("dotfile was not published")
	}
	// The local repository is not switched to the site branch: deploying is not
	// checking out, and a user mid-task should stay where they were.
	if cur := runGitDir(t, work, "symbolic-ref", "--short", "HEAD"); cur != "main" {
		t.Fatalf("deploy moved the checkout to %q", cur)
	}

	// Second deploy: one file gone, one changed, one added.
	if err := os.Remove(filepath.Join(dist, "assets", "app.css")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dist, "index.html"), "<h1>v2</h1>\n")
	writeFile(t, filepath.Join(dist, "about.html"), "about\n")
	if err := cmdPages([]string{"deploy", "dist"}); err != nil {
		t.Fatalf("second deploy: %v", err)
	}
	if got := remoteFile(t, remote, "refs/heads/pages", "index.html"); got != "<h1>v2</h1>\n" {
		t.Fatalf("index.html = %q after the second deploy", got)
	}
	if got := remoteFile(t, remote, "refs/heads/pages", "assets/app.css"); got != "" {
		t.Fatalf("a file deleted from the build is still published: %q", got)
	}
	if got := remoteFile(t, remote, "refs/heads/pages", "about.html"); got != "about\n" {
		t.Fatalf("added file = %q", got)
	}

	// Deploying the same bytes again is not a push: a build that reruns on every
	// commit must not add an empty commit per run.
	before := remoteRef(t, remote, "refs/heads/pages")
	if err := cmdPages([]string{"deploy", "dist", "--dry-run"}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if err := cmdPages([]string{"deploy", "dist"}); err != nil {
		t.Fatalf("no-op deploy: %v", err)
	}
	if after := remoteRef(t, remote, "refs/heads/pages"); after != before {
		t.Fatalf("a no-op deploy moved the branch from %.8s to %.8s", before, after)
	}
}

func TestPagesStatusAndUnpublish(t *testing.T) {
	remote := bareRemote(t)
	work := cloneWithRemote(t, remote)
	t.Chdir(work)

	// Nothing published yet is a state, not an error.
	out := captureStdout(t, func() error { return cmdPages([]string{"status"}) })
	if !strings.Contains(out, "no site published") {
		t.Fatalf("status on an unpublished site = %q", out)
	}

	dist := filepath.Join(work, "dist")
	writeFile(t, filepath.Join(dist, "index.html"), "hello\n")
	if err := cmdPages([]string{"deploy", "dist"}); err != nil {
		t.Fatalf("deploy: %v", err)
	}
	out = captureStdout(t, func() error { return cmdPages([]string{"status"}) })
	for _, want := range []string{"pages", "1 file(s)", "site: publish"} {
		if !strings.Contains(out, want) {
			t.Fatalf("status does not mention %q:\n%s", want, out)
		}
	}

	out = captureStdout(t, func() error { return cmdPages([]string{"unpublish"}) })
	if !strings.Contains(out, "unpublished") {
		t.Fatalf("unpublish said %q", out)
	}
	if ref := remoteRef(t, remote, "refs/heads/pages"); ref != "" {
		t.Fatalf("pages still exists at %s after unpublish", ref)
	}
	if out := captureStdout(t, func() error { return cmdPages([]string{"status"}) }); !strings.Contains(out, "no site published") {
		t.Fatalf("status after unpublish = %q", out)
	}
	// Unpublishing twice is not an error: the desired state is already true.
	out = captureStdout(t, func() error { return cmdPages([]string{"unpublish"}) })
	if !strings.Contains(out, "nothing to unpublish") {
		t.Fatalf("second unpublish said %q", out)
	}

	// Publishing again after an unpublish must create the branch, not mistake the
	// stale local ref for a live site: the local branch survives the delete.
	if err := cmdPages([]string{"deploy", "dist"}); err != nil {
		t.Fatalf("re-deploy after unpublish: %v", err)
	}
	if ref := remoteRef(t, remote, "refs/heads/pages"); ref == "" {
		t.Fatal("re-deploy after unpublish did not publish anything")
	}
	if out := captureStdout(t, func() error { return cmdPages([]string{"status"}) }); strings.Contains(out, "no site published") {
		t.Fatalf("status after re-deploy = %q", out)
	}
}

func TestPagesDeployRefusesAnEmptyDirectory(t *testing.T) {
	remote := bareRemote(t)
	work := cloneWithRemote(t, remote)
	t.Chdir(work)
	empty := filepath.Join(work, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	err := cmdPages([]string{"deploy", "empty"})
	if err == nil || !strings.Contains(err.Error(), "unpublish") {
		t.Fatalf("deploying nothing = %v, want a refusal that names unpublish", err)
	}
	// The branch must not have been created by the refusal.
	if ref := remoteRef(t, remote, "refs/heads/pages"); ref != "" {
		t.Fatalf("a refused deploy created %s", ref)
	}
}

// captureStdout runs fn with stdout redirected, so a command that reports rather
// than returns can be asserted on.
func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				b.Write(buf[:n])
			}
			if err != nil {
				break
			}
		}
		done <- b.String()
	}()
	runErr := fn()
	w.Close()
	os.Stdout = old
	out := <-done
	if runErr != nil {
		t.Fatalf("command failed: %v", runErr)
	}
	return out
}

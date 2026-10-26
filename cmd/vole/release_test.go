package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The release command exists to write one thing correctly: an annotated tag with
// a message. A lightweight tag would be invisible as a release and an empty
// message would leave a release page with no notes, so both are refused here
// rather than in the web view later.

func gitRepoWithCommit(t *testing.T) string {
	t.Helper()
	// cmdReleaseCreate shells out to `git tag -a`, which needs a committer identity
	// from config or the environment. Setting it here keeps the test independent of
	// whether the machine running it has a ~/.gitconfig.
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com",
	} {
		t.Setenv(k, v)
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-qm", "first")
	return dir
}

func tagField(t *testing.T, dir, name, format string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "for-each-ref", "--format="+format,
		"refs/tags/"+name).Output()
	if err != nil {
		t.Fatalf("read tag %s: %v", name, err)
	}
	return strings.TrimSpace(string(out))
}

func TestReleaseCreateWritesAnAnnotatedTag(t *testing.T) {
	dir := gitRepoWithCommit(t)
	t.Chdir(dir)

	notes := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(notes, []byte("Ship it\n\n- one\n- two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cmdRelease([]string{"create", "v1.0.0", "-F", notes}); err != nil {
		t.Fatalf("release create: %v", err)
	}
	if typ := tagField(t, dir, "v1.0.0", "%(objecttype)"); typ != "tag" {
		t.Fatalf("tag object type = %q, want an annotated tag", typ)
	}
	body := tagField(t, dir, "v1.0.0", "%(contents)")
	for _, want := range []string{"Ship it", "- one", "- two"} {
		if !strings.Contains(body, want) {
			t.Fatalf("tag message %q does not contain %q", body, want)
		}
	}

	// -m is the other half of git's pair, and options after the argument are
	// git's dialect too: `git commit -m msg path` is what people type.
	if err := cmdRelease([]string{"create", "v1.1.0", "-m", "second"}); err != nil {
		t.Fatalf("release create -m: %v", err)
	}
	if body := tagField(t, dir, "v1.1.0", "%(contents)"); body != "second" {
		t.Fatalf("tag message = %q", body)
	}
}

func TestReleaseCreateRefusesWhatIsNotARelease(t *testing.T) {
	dir := gitRepoWithCommit(t)
	t.Chdir(dir)

	// A tag that already exists is what the web is already serving; re-tagging
	// silently is how a download link comes to mean different bytes.
	if err := cmdRelease([]string{"create", "v1.0.0", "-m", "one"}); err != nil {
		t.Fatalf("first create: %v", err)
	}
	err := cmdRelease([]string{"create", "v1.0.0", "-m", "two"})
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("re-tagging the same name = %v, want an error naming the existing tag", err)
	}

	// An annotated tag with no message is a bare tag wearing an annotation.
	err = cmdRelease([]string{"create", "v2.0.0"})
	if err == nil || !isUsageErr(err) {
		t.Fatalf("empty notes = %v, want a usage error", err)
	}
	// -m and -F together is the same mistake git rejects.
	err = cmdRelease([]string{"create", "v2.0.0", "-m", "x", "-F", "y"})
	if err == nil || !isUsageErr(err) {
		t.Fatalf("-m with -F = %v, want a usage error", err)
	}
	// No name at all.
	if err := cmdRelease([]string{"create", "-m", "x"}); err == nil || !isUsageErr(err) {
		t.Fatalf("missing tag name = %v, want a usage error", err)
	}
	// The tag must not have been created by any of the refusals above.
	if typ := tagField(t, dir, "v2.0.0", "%(objecttype)"); typ != "" {
		t.Fatalf("a refused create left tag v2.0.0 behind (%q)", typ)
	}
}

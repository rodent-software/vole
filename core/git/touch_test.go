package git

// TouchTimes answers "when was this file last changed?" for a whole subtree in
// one `git log`. These tests pin the two properties the issue list depends on:
// the newest commit wins, and a commit range only names the paths it touched.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func touchRepo(t *testing.T) *Repo {
	t.Helper()
	dir := t.TempDir()
	run := func(at time.Time, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		date := at.Format(time.RFC3339)
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	second := first.Add(24 * time.Hour)
	third := second.Add(24 * time.Hour)

	run(first, "init", "-q", "-b", "main")
	write("issues/a/issue.md", "a\n")
	write("issues/b/issue.md", "b\n")
	run(first, "add", "-A")
	run(first, "commit", "-qm", "open both")

	write("issues/b/issue.md", "b, edited\n")
	run(second, "add", "-A")
	run(second, "commit", "-qm", "edit b")

	write("issues/b/comments/c.md", "a comment\n")
	run(third, "add", "-A")
	run(third, "commit", "-qm", "comment on b")
	return open(t, dir)
}

func TestTouchTimesKeepsTheNewestCommitPerPath(t *testing.T) {
	t.Parallel()
	r := touchRepo(t)
	first := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	second := first.Add(24 * time.Hour)
	third := second.Add(24 * time.Hour)

	times, err := r.TouchTimes("HEAD", "issues")
	if err != nil {
		t.Fatalf("TouchTimes: %v", err)
	}
	want := map[string]int64{
		"issues/a/issue.md":      first.Unix(),
		"issues/b/issue.md":      second.Unix(),
		"issues/b/comments/c.md": third.Unix(),
	}
	if len(times) != len(want) {
		t.Fatalf("TouchTimes = %v, want %v", times, want)
	}
	for path, when := range want {
		if got, ok := times[path]; !ok || got != when {
			t.Fatalf("%s = %d (present %v), want %d", path, got, ok, when)
		}
	}
}

func TestTouchTimesReadsOnlyTheRangeItIsGiven(t *testing.T) {
	t.Parallel()
	r := touchRepo(t)
	third := time.Date(2026, 1, 3, 12, 0, 0, 0, time.UTC)

	times, err := r.TouchTimes("HEAD~1..HEAD", "issues")
	if err != nil {
		t.Fatalf("TouchTimes: %v", err)
	}
	if len(times) != 1 || times["issues/b/comments/c.md"] != third.Unix() {
		t.Fatalf("range TouchTimes = %v, want only the comment at %d", times, third.Unix())
	}

	empty, err := r.TouchTimes("", "issues")
	if err != nil || empty != nil {
		t.Fatalf("TouchTimes with no rev = %v, %v; want no rows and no error", empty, err)
	}
}

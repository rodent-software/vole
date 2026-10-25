package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// contributorsRepo writes two commits by one author and one by another, so the
// order and the identity parsing are both exercised.
func contributorsRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=vole", "GIT_AUTHOR_EMAIL=vole@example.com",
			"GIT_COMMITTER_NAME=vole", "GIT_COMMITTER_EMAIL=vole@example.com")
		cmd.Env = append(cmd.Env, env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	run(nil, "init", "-q", "-b", "main")
	commit := func(file, who, email string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(file+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		run(nil, "add", "-A")
		run([]string{"GIT_AUTHOR_NAME=" + who, "GIT_AUTHOR_EMAIL=" + email}, "commit", "-qm", who)
	}
	commit("a.txt", "Ada", "ada@example.com")
	commit("b.txt", "Ada", "ada@example.com")
	commit("c.txt", "Grace", "grace@example.com")
	return dir
}

func TestContributorsCountsAuthors(t *testing.T) {
	r := open(t, contributorsRepo(t))
	got, err := r.Contributors("main")
	if err != nil {
		t.Fatalf("Contributors: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("contributors = %+v, want two", got)
	}
	if got[0].Name != "Ada" || got[0].Commits != 2 || got[0].Email != "ada@example.com" {
		t.Fatalf("first contributor = %+v", got[0])
	}
	if got[1].Name != "Grace" || got[1].Commits != 1 {
		t.Fatalf("second contributor = %+v", got[1])
	}
}

func TestContributorsEmptyRevision(t *testing.T) {
	r := open(t, contributorsRepo(t))
	got, err := r.Contributors("")
	if err != nil || got != nil {
		t.Fatalf("empty revision = %+v, %v", got, err)
	}
}

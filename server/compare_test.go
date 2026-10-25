package server_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareShowsCommitsAndDiff(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "v1\nkeep\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("main push: %s", errs)
	}
	if _, errs, err := runGit(t, work, "checkout", "-qb", "feature/x"); err != nil {
		t.Fatalf("branch: %s", errs)
	}
	if err := os.WriteFile(filepath.Join(work, "readme.md"), []byte("v2\nkeep\nnew line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "commit", "-qam", "change on feature"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "feature/x:refs/heads/feature/x"); err != nil {
		t.Fatalf("feature push: %s", errs)
	}

	code, body := f.get("/r/" + f.repo + "/compare/main...feature/x")
	if code != 200 {
		t.Fatalf("compare = %d", code)
	}
	for _, want := range []string{"change on feature", "readme.md", "v2", "new line", "Commits", "Files"} {
		if !strings.Contains(body, want) {
			t.Fatalf("compare does not show %q:\n%s", want, body)
		}
	}

	if code, body := f.get("/r/" + f.repo + "/compare?base=main&head=feature/x"); code != 200 || !strings.Contains(body, "change on feature") {
		t.Fatalf("query compare = %d:\n%s", code, body)
	}
	if code, body := f.get("/r/" + f.repo + "/compare?base=main&head=main"); code != 200 || !strings.Contains(body, "No differences") {
		t.Fatalf("empty compare = %d:\n%s", code, body)
	}
	if code, body := f.get("/r/" + f.repo + "/compare?base=main&head=nope"); code != 400 || !strings.Contains(body, "does not exist") {
		t.Fatalf("unknown head = %d:\n%s", code, body)
	}
	if code, body := f.get("/r/" + f.repo + "/compare"); code != 200 || !strings.Contains(body, "Compare") {
		t.Fatalf("compare form = %d:\n%s", code, body)
	}
}

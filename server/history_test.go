package server_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileHistoryAndBlame(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)
	work := workRepo(t, map[string]string{"readme.md": "v1 line\nkeep me\n"})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("initial push: %s", errs)
	}
	if err := os.WriteFile(filepath.Join(work, "readme.md"), []byte("v2 line\nkeep me\nbrand new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errs, err := runGit(t, work, "commit", "-qam", "change the readme"); err != nil {
		t.Fatalf("commit: %s", errs)
	}
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("second push: %s", errs)
	}

	code, body := f.get("/r/" + f.repo + "/commits/main/readme.md")
	if code != 200 {
		t.Fatalf("history = %d", code)
	}
	for _, want := range []string{"readme.md", "change the readme", "initial"} {
		if !strings.Contains(body, want) {
			t.Fatalf("history does not show %q:\n%s", want, body)
		}
	}

	code, body = f.get("/r/" + f.repo + "/blame/main/readme.md")
	if code != 200 {
		t.Fatalf("blame = %d", code)
	}
	for _, want := range []string{"v2 line", "brand new", "keep me", "t"} {
		if !strings.Contains(body, want) {
			t.Fatalf("blame does not show %q:\n%s", want, body)
		}
	}

	if code, body := f.get("/r/" + f.repo + "/blob/main/readme.md"); code != 200 || !strings.Contains(body, "/blame/main/readme.md") || !strings.Contains(body, "/commits/main/readme.md") {
		t.Fatalf("blob page has no history/blame links: %d\n%s", code, body)
	}
	if code, _ := f.get("/r/" + f.repo + "/commits/main/nope.md"); code != 404 {
		t.Fatalf("unknown file history = %d, want 404", code)
	}
	if code, _ := f.get("/r/" + f.repo + "/blame/main/nope.md"); code != 404 {
		t.Fatalf("unknown blame = %d, want 404", code)
	}
}

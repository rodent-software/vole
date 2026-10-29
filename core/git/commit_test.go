package git

// The per-file commit view reads the name list and then one file's patch. These
// tests pin the two together, because a list that disagrees with the patch is a
// tree row that opens nothing.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// changeRepo builds a repository whose second commit adds, modifies, deletes and
// renames, with a space and a non-ASCII byte in the renamed path so git's quoting
// is exercised.
func changeRepo(t *testing.T) (*Repo, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
			// Without this a platform can quote every non-ASCII path into an
			// escape sequence, and the test would be reading a different format.
			"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.quotepath", "GIT_CONFIG_VALUE_0=false")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	write("readme.md", "v1\n")
	write("keep.txt", "keep\n")
	write("old name.txt", "moved\n")
	run("add", "-A")
	run("commit", "-qm", "first")

	write("readme.md", "v1\nv2\n")
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	write("docs/guide.md", "a guide\n")
	if err := os.Remove(filepath.Join(dir, "keep.txt")); err != nil {
		t.Fatal(err)
	}
	run("mv", "old name.txt", "nëw name.txt")
	run("add", "-A")
	run("commit", "-qm", "second")
	return open(t, dir), "HEAD"
}

func TestShowNameStatusNamesEveryPathThePatchWillPrint(t *testing.T) {
	r, rev := changeRepo(t)

	changes, err := r.ShowNameStatus(rev)
	if err != nil {
		t.Fatalf("ShowNameStatus: %v", err)
	}
	got := map[string]PathChange{}
	for _, c := range changes {
		got[c.New+c.Old] = c
	}
	if len(changes) != 4 {
		t.Fatalf("ShowNameStatus returned %d changes, want 4: %+v", len(changes), changes)
	}
	for _, want := range []PathChange{
		{Status: "A", Old: "", New: "docs/guide.md"},
		{Status: "D", Old: "keep.txt", New: ""},
		{Status: "R", Old: "old name.txt", New: "nëw name.txt"},
		{Status: "M", Old: "readme.md", New: "readme.md"},
	} {
		c, ok := got[want.New+want.Old]
		if !ok {
			t.Fatalf("ShowNameStatus has no %+v: %+v", want, changes)
		}
		if c.Status != want.Status {
			t.Fatalf("%s status = %q, want %q", want.New, c.Status, want.Status)
		}
	}
}

func TestShowPatchPathReadsOneFile(t *testing.T) {
	r, rev := changeRepo(t)

	patch, truncated, err := r.ShowPatchPath(rev, []string{"readme.md"}, 1<<20)
	if err != nil {
		t.Fatalf("ShowPatchPath: %v", err)
	}
	if truncated {
		t.Fatal("a small patch was reported as cut")
	}
	if !strings.Contains(patch, "+v2") {
		t.Fatalf("the patch does not hold the change:\n%s", patch)
	}
	if strings.Contains(patch, "a guide") {
		t.Fatalf("the patch holds another file:\n%s", patch)
	}

	// A rename needs both paths: with only the destination named, git reports what
	// is left as a new file and the view would lose the rename.
	onlyNew, _, err := r.ShowPatchPath(rev, []string{"nëw name.txt"}, 1<<20)
	if err != nil {
		t.Fatalf("ShowPatchPath (new only): %v", err)
	}
	if strings.Contains(onlyNew, "rename from") {
		t.Fatalf("one path should not have been enough for a rename:\n%s", onlyNew)
	}
	both, _, err := r.ShowPatchPath(rev, []string{"old name.txt", "nëw name.txt"}, 1<<20)
	if err != nil {
		t.Fatalf("ShowPatchPath (both): %v", err)
	}
	if !strings.Contains(both, "rename from old name.txt") || !strings.Contains(both, "similarity index 100%") {
		t.Fatalf("the patch is not the whole rename:\n%s", both)
	}

	// A root commit has no parent to diff against; the file is an addition.
	root := strings.TrimSpace(mustGit(t, r, "rev-list", "--max-parents=0", "HEAD"))
	changes, err := r.ShowNameStatus(root)
	if err != nil {
		t.Fatalf("ShowNameStatus (root): %v", err)
	}
	if len(changes) != 3 {
		t.Fatalf("root commit lists %d files, want 3: %+v", len(changes), changes)
	}
	for _, c := range changes {
		if c.Status != "A" || c.Old != "" {
			t.Fatalf("root commit change = %+v, want an addition", c)
		}
	}
}

// mustGit runs one read command through the repository under test.
func mustGit(t *testing.T, r *Repo, args ...string) string {
	t.Helper()
	out, errs, err := r.run(nil, args...)
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, errs)
	}
	return string(out)
}

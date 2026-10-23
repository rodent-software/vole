package gitx

// The merge check is the one thing a reviewer needs that a diff cannot answer:
// a branch can look right line by line and still refuse to merge. These tests pin
// the two shapes (clean, conflicted) and the parse, which is the part that would
// silently pass a broken branch if it were wrong.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// conflictRepo builds main and a side branch that both change the middle line of
// one file, so merging them conflicts, plus a second branch that touches a
// different file so a clean merge can be asked for too.
func conflictRepo(t *testing.T) string {
	t.Helper()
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
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	write("f.txt", "a\nb\nc\n")
	write("g.txt", "x\n")
	run("add", "-A")
	run("commit", "-qm", "base")

	run("switch", "-q", "-c", "side")
	write("f.txt", "a\nSIDE\nc\n")
	run("commit", "-qam", "side changes the middle")

	run("switch", "-q", "main")
	write("f.txt", "a\nMAIN\nc\n")
	write("g.txt", "x\ny\n")
	run("add", "-A")
	run("commit", "-qm", "main changes the middle too")

	run("switch", "-q", "-c", "elsewhere", "main")
	write("g.txt", "x\nz\n")
	run("commit", "-qam", "elsewhere touches another file")
	run("switch", "-q", "main")
	return dir
}

func TestMergeConflictsNamesThePaths(t *testing.T) {
	r := open(t, conflictRepo(t))
	paths, err := r.MergeConflicts("main", "side")
	if err != nil {
		t.Fatalf("MergeConflicts: %v", err)
	}
	if len(paths) != 1 || paths[0] != "f.txt" {
		t.Fatalf("conflicts = %v, want [f.txt]", paths)
	}
}

func TestMergeConflictsIsEmptyWhenItWouldLand(t *testing.T) {
	r := open(t, conflictRepo(t))
	paths, err := r.MergeConflicts("main", "elsewhere")
	if err != nil {
		t.Fatalf("MergeConflicts: %v", err)
	}
	if len(paths) != 0 {
		t.Fatalf("a clean merge reported conflicts: %v", paths)
	}
	// Merging a branch into itself is the trivial case and must stay clean.
	if paths, err := r.MergeConflicts("main", "main"); err != nil || len(paths) != 0 {
		t.Fatalf("self-merge: %v %v", paths, err)
	}
}

// TestMergeConflictsReportsAnUnaskableQuestion: an unknown revision is an error,
// not "no conflicts". A page that treated it as clean would vouch for a branch it
// never checked.
func TestMergeConflictsReportsAnUnaskableQuestion(t *testing.T) {
	r := open(t, conflictRepo(t))
	if _, err := r.MergeConflicts("main", "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"); err == nil {
		t.Fatal("an unknown revision was reported as no conflicts")
	}
}

// TestParseMergeTree covers the output shapes merge-tree can produce, including
// the informational section that follows the paths when messages are enabled.
func TestParseMergeTree(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want []string
	}{
		{"clean", "904a7da1538496ad28d0611296e5bcf7bb0cbe58\n", nil},
		{"empty", "", nil},
		{"one path", "baadc1af8cd4fcf7d36031de2001ae4346cfacc5\nf.txt\n", []string{"f.txt"}},
		{"two paths", "tree-oid\na.txt\nb.txt\n", []string{"a.txt", "b.txt"}},
		{"messages after a blank line", "tree-oid\nf.txt\n\nAuto-merging f.txt\nCONFLICT (content): Merge conflict in f.txt\n", []string{"f.txt"}},
	}
	for _, c := range cases {
		got := parseMergeTree(c.out)
		if len(got) != len(c.want) {
			t.Fatalf("%s: %v, want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: %v, want %v", c.name, got, c.want)
			}
		}
	}
}

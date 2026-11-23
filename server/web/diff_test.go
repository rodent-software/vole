package web

import (
	"strings"
	"testing"
)

// The parser reads what git prints. These fixtures are real `git diff` output,
// because a hand-written approximation is what lets a parser drift from git.
const patchTwoFiles = `diff --git a/readme.md b/readme.md
index 1111111..2222222 100644
--- a/readme.md
+++ b/readme.md
@@ -1,3 +1,4 @@
 # Title
 
-old line
+new line
+another line
diff --git a/notes.txt b/notes.txt
deleted file mode 100644
index 3333333..0000000
--- a/notes.txt
+++ /dev/null
@@ -1,2 +0,0 @@
-gone
-gone too
`

func TestParseDiff(t *testing.T) {
	t.Parallel()
	files := parseDiff(patchTwoFiles)
	if len(files) != 2 {
		t.Fatalf("parsed %d files, want 2: %+v", len(files), files)
	}
	first := files[0]
	if first.OldPath != "readme.md" || first.NewPath != "readme.md" {
		t.Fatalf("paths = %q -> %q", first.OldPath, first.NewPath)
	}
	if first.Added != 2 || first.Removed != 1 {
		t.Fatalf("counts = +%d −%d, want +2 −1", first.Added, first.Removed)
	}
	if first.Language != "markdown" {
		t.Fatalf("readme language = %q, want markdown", first.Language)
	}
	if len(first.Hunks) != 1 || len(first.Hunks[0].Lines) != 5 {
		t.Fatalf("hunk shape = %+v", first.Hunks)
	}
	lines := first.Hunks[0].Lines
	if lines[0].Kind != "ctx" || lines[0].Text != "# Title" || lines[0].OldNo != 1 || lines[0].NewNo != 1 {
		t.Fatalf("first line = %+v", lines[0])
	}
	if lines[2].Kind != "del" || lines[2].OldNo != 3 || lines[2].NewNo != 0 {
		t.Fatalf("deleted line = %+v", lines[2])
	}
	if lines[3].Kind != "add" || lines[3].NewNo != 3 || lines[3].Text != "new line" {
		t.Fatalf("added line = %+v", lines[3])
	}
	second := files[1]
	if second.NewPath != "" || second.Label() != "notes.txt" {
		t.Fatalf("deletion = %+v, label %q", second, second.Label())
	}
	if second.Removed != 2 {
		t.Fatalf("deletion counts = −%d", second.Removed)
	}
	if second.Language != "" {
		t.Fatalf("plain-text deletion language = %q, want none", second.Language)
	}
}

// A deletion has no new path, so its language comes from the old one. A rename
// uses the new name, which is the file a reviewer sees in the review tree.
func TestDiffLanguageUsesTheVisiblePath(t *testing.T) {
	t.Parallel()
	files := parseDiff(`diff --git a/gone.go b/gone.go
deleted file mode 100644
--- a/gone.go
+++ /dev/null
@@ -1 +0,0 @@
-package gone
diff --git a/old.py b/new.py
similarity index 90%
rename from old.py
rename to new.py
--- a/old.py
+++ b/new.py
@@ -1 +1 @@
-old
+new
`)
	if len(files) != 2 {
		t.Fatalf("parsed %d files, want 2: %+v", len(files), files)
	}
	if files[0].Language != "go" {
		t.Fatalf("deletion language = %q, want go", files[0].Language)
	}
	if files[1].Language != "python" {
		t.Fatalf("rename language = %q, want python", files[1].Language)
	}
}

func TestParseDiffOfABinaryFile(t *testing.T) {
	t.Parallel()
	files := parseDiff(`diff --git a/logo.png b/logo.png
index 4444444..5555555 100644
Binary files a/logo.png and b/logo.png differ
`)
	if len(files) != 1 || !files[0].Binary {
		t.Fatalf("binary file not recognised: %+v", files)
	}
	// A binary file has no ---/+++ pair, so the diff --git header is the only
	// place it names itself. Without those paths no raw URL can be built and the
	// picture cannot be shown.
	if files[0].OldPath != "logo.png" || files[0].NewPath != "logo.png" {
		t.Fatalf("binary paths = %+v", files[0])
	}
}

// A binary file that one side does not have says which side that is in a mode
// line, not in a /dev/null pair: showing a before image for a file that was added
// would fetch a blob that does not exist.
func TestParseDiffOfAnAddedOrDeletedBinary(t *testing.T) {
	t.Parallel()
	added := parseDiff(`diff --git a/new.png b/new.png
new file mode 100644
index 0000000..5555555
Binary files /dev/null and b/new.png differ
`)
	if len(added) != 1 || added[0].OldPath != "" || added[0].NewPath != "new.png" {
		t.Fatalf("added binary = %+v", added)
	}
	deleted := parseDiff(`diff --git a/gone.png b/gone.png
deleted file mode 100644
index 5555555..0000000
Binary files a/gone.png and /dev/null differ
`)
	if len(deleted) != 1 || deleted[0].OldPath != "gone.png" || deleted[0].NewPath != "" {
		t.Fatalf("deleted binary = %+v", deleted)
	}
}

// Git quotes a name it cannot print byte for byte, and the quoting is per name, so
// one side of a rename may be quoted while the other is not.
func TestParseDiffOfQuotedPaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, header, old, new string
	}{
		{
			name:   "both quoted",
			header: `"a/caf\303\251.png" "b/caf\303\251.png"`,
			old:    "café.png", new: "café.png",
		},
		{
			name:   "only the new side quoted",
			header: `a/plain.png "b/caf\303\251.png"`,
			old:    "plain.png", new: "café.png",
		},
		{
			name:   "only the old side quoted",
			header: `"a/caf\303\251.png" b/plain.png`,
			old:    "café.png", new: "plain.png",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			old, new := diffGitPaths(tc.header)
			if old != tc.old || new != tc.new {
				t.Fatalf("diffGitPaths(%q) = %q, %q; want %q, %q", tc.header, old, new, tc.old, tc.new)
			}
		})
	}
}

func TestParseDiffOfANewFile(t *testing.T) {
	t.Parallel()
	files := parseDiff(`diff --git a/new.txt b/new.txt
new file mode 100644
index 0000000..6666666
--- /dev/null
+++ b/new.txt
@@ -0,0 +1,2 @@
+one
+two
`)
	if len(files) != 1 {
		t.Fatalf("files = %+v", files)
	}
	f := files[0]
	if f.OldPath != "" || f.NewPath != "new.txt" || f.Added != 2 {
		t.Fatalf("new file = %+v", f)
	}
}

func TestParseDiffOfARename(t *testing.T) {
	t.Parallel()
	files := parseDiff(`diff --git a/old.md b/new.md
similarity index 100%
rename from old.md
rename to new.md
`)
	if len(files) != 1 {
		t.Fatalf("files = %+v", files)
	}
	// A pure rename has no ---/+++ lines, so the diff --git header is what names
	// it: both paths are read, and the language follows the new name.
	if files[0].OldPath != "old.md" || files[0].NewPath != "new.md" || files[0].Language != "markdown" {
		t.Fatalf("rename = %+v", files[0])
	}
}

func TestParseDiffIgnoresPlumbing(t *testing.T) {
	t.Parallel()
	files := parseDiff(`diff --git a/app.go b/app.go
index aaa..bbb 100644
--- a/app.go
+++ b/app.go
@@ -10,3 +10,3 @@ func main() {
 	ctx := context.Background()
-	run(ctx)
+	run(ctx, cfg)
`)
	got := files[0].Hunks[0].Lines
	for _, l := range got {
		if strings.HasPrefix(l.Text, "index aaa") {
			t.Fatalf("plumbing leaked into the rendered lines: %+v", got)
		}
	}
	if got[1].OldNo != 11 || got[2].NewNo != 11 {
		t.Fatalf("line numbers = %+v", got)
	}
}

func TestParseDiffToleratesAPatchThatEndsMidHunk(t *testing.T) {
	t.Parallel()
	// A patch can end mid-hunk, whether git was interrupted or a caller handed
	// the parser an excerpt: it must render what it has, not panic or claim the
	// missing lines were unchanged.
	files := parseDiff(`diff --git a/big.txt b/big.txt
--- a/big.txt
+++ b/big.txt
@@ -1,2 +1,2 @@
- first
+ second`)
	if len(files) != 1 {
		t.Fatalf("files = %+v", files)
	}
	if files[0].Added != 1 || files[0].Removed != 1 {
		t.Fatalf("counts = %+v", files[0])
	}
}

func TestDiffSummary(t *testing.T) {
	t.Parallel()
	added, removed := diffSummary(parseDiff(patchTwoFiles))
	if added != 2 || removed != 3 {
		t.Fatalf("summary = +%d −%d, want +2 −3", added, removed)
	}
}

// TestPathspecNamesTheSideThatExists: git refuses an empty pathspec, and a
// deletion has only an old side. Handing it both sides used to fail the page for
// any deleted file; handing it none would print the whole commit instead.
func TestPathspecNamesTheSideThatExists(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		file diffFile
		want []string
	}{
		{"modified", diffFile{OldPath: "a.go", NewPath: "a.go"}, []string{"a.go"}},
		{"added", diffFile{NewPath: "a.go"}, []string{"a.go"}},
		{"deleted", diffFile{OldPath: "a.go"}, []string{"a.go"}},
		{"renamed", diffFile{OldPath: "old.go", NewPath: "new.go"}, []string{"old.go", "new.go"}},
		{"unset", diffFile{}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.file.pathspec()
			if len(got) != len(tc.want) {
				t.Fatalf("pathspec = %q, want %q", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("pathspec = %q, want %q", got, tc.want)
				}
				if got[i] == "" {
					t.Fatalf("pathspec holds an empty path: %q", got)
				}
			}
		})
	}
}

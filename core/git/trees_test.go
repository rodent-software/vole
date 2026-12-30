package git

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBlobIDMatchesGit pins the one piece of object formatting this package does
// itself. It only decides whether a blob needs writing; git still writes it.
func TestBlobIDMatchesGit(t *testing.T) {
	g := blobRepo(t, nil)
	for _, content := range [][]byte{
		nil,
		{},
		[]byte("hello\n"),
		{0, 1, 2, 255, '\n', 0},
		bytes.Repeat([]byte("0123456789abcdef"), 4096),
	} {
		want, err := g.HashObject(content)
		if err != nil {
			t.Fatal(err)
		}
		if got := blobID(content, false); got != want {
			t.Fatalf("blobID(%d bytes) = %s, want %s", len(content), got, want)
		}
	}
}

// TestBlobsBySHABinary pins the batch framing: content may contain newlines and
// NULs, an empty blob still has a header, and asking for the same object twice
// answers twice.
func TestBlobsBySHABinary(t *testing.T) {
	files := map[string][]byte{
		"empty":    {},
		"nul":      {0, '\n', 0, 255},
		"newlines": []byte("\n\n\n"),
		"text":     []byte("no trailing newline"),
	}
	g := blobRepo(t, files)
	head, err := g.RevParse("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := g.LsTree(head)
	if err != nil {
		t.Fatal(err)
	}
	shas := make([]string, 0, len(entries))
	for _, e := range entries {
		shas = append(shas, e.SHA)
	}
	blobs, err := g.BlobsBySHA(append(shas, shas...))
	if err != nil {
		t.Fatal(err)
	}
	if len(blobs) != len(entries) {
		t.Fatalf("BlobsBySHA returned %d objects, want %d", len(blobs), len(entries))
	}
	for _, e := range entries {
		if !bytes.Equal(blobs[e.SHA], files[e.Name]) {
			t.Fatalf("%s = %q, want %q", e.Name, blobs[e.SHA], files[e.Name])
		}
	}
}

func TestUsesSHA256(t *testing.T) {
	if usesSHA256(nil) {
		t.Fatal("an empty tree claimed SHA-256")
	}
	if usesSHA256(map[string]Entry{"a": {SHA: strings.Repeat("a", 40)}}) {
		t.Fatal("a 40-character id claimed SHA-256")
	}
	if !usesSHA256(map[string]Entry{"a": {SHA: strings.Repeat("a", 64)}}) {
		t.Fatal("a 64-character id did not claim SHA-256")
	}
}

// TestCommitFilesIncrementalEdits checks that a change, an add, and a delete
// produce the tree the caller asked for while leaving unrelated subtrees alone.
func TestCommitFilesIncrementalEdits(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r.git")
	if err := InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := Open(dir)
	ref := "refs/heads/main"
	if _, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		files["top.txt"] = []byte("top\n")
		files["stable/one.txt"] = []byte("one\n")
		files["dir/keep.txt"] = []byte("keep\n")
		files["dir/change.txt"] = []byte("before\n")
		files["dir/sub/gone.txt"] = []byte("gone\n")
		return nil
	}, "seed", "test"); err != nil {
		t.Fatal(err)
	}
	before, err := g.RevParse(ref)
	if err != nil {
		t.Fatal(err)
	}
	beforeTree := treeID(t, g, before)
	beforeRoot, err := g.LsTree(before)
	if err != nil {
		t.Fatal(err)
	}

	after, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		files["dir/change.txt"] = []byte("after\n")
		files["dir/new.txt"] = []byte("new\n")
		delete(files, "dir/sub/gone.txt")
		return nil
	}, "edit", "test")
	if err != nil {
		t.Fatal(err)
	}
	afterRoot, err := g.LsTree(after)
	if err != nil {
		t.Fatal(err)
	}
	root := func(entries []Entry) map[string]Entry {
		out := map[string]Entry{}
		for _, e := range entries {
			out[e.Name] = e
		}
		return out
	}
	if got, want := root(afterRoot)["stable"].SHA, root(beforeRoot)["stable"].SHA; got != want {
		t.Fatalf("unchanged subtree was rewritten: %s, want %s", got, want)
	}
	if root(afterRoot)["dir"].SHA == root(beforeRoot)["dir"].SHA {
		t.Fatal("the changed subtree kept its old id")
	}

	files, err := g.FlatTree(after)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"top.txt":        "top\n",
		"stable/one.txt": "one\n",
		"dir/keep.txt":   "keep\n",
		"dir/change.txt": "after\n",
		"dir/new.txt":    "new\n",
	}
	if len(files) != len(want) {
		t.Fatalf("tree has %d files, want %d: %v", len(files), len(want), files)
	}
	for path, content := range want {
		if got := string(files[path]); got != content {
			t.Fatalf("%s = %q, want %q", path, got, content)
		}
	}
	if _, ok := files["dir/sub/gone.txt"]; ok {
		t.Fatal("the deleted file is still in the tree")
	}
	afterTree := treeID(t, g, after)
	if afterTree == beforeTree {
		t.Fatal("the root tree did not change")
	}
}

// TestCommitFilesReusesTreeWhenNothingChanged guards the reuse path: a mutator
// that writes the same bytes must not move the tree.
func TestCommitFilesReusesTreeWhenNothingChanged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r.git")
	if err := InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := Open(dir)
	ref := "refs/heads/main"
	if _, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		files["a.txt"] = []byte("same\n")
		files["dir/b.txt"] = []byte("same\n")
		return nil
	}, "seed", "test"); err != nil {
		t.Fatal(err)
	}
	before := treeID(t, g, ref)
	commit, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		files["a.txt"] = []byte("same\n")
		files["dir/b.txt"] = []byte("same\n")
		return nil
	}, "no-op", "test")
	if err != nil {
		t.Fatal(err)
	}
	after := treeID(t, g, commit)
	if after != before {
		t.Fatalf("tree moved from %s to %s without a content change", before, after)
	}
}

// TestCommitFilesStaysProportionalToTheChange is the regression test for the
// thousands of git processes a one-file write used to start. GIT_TRACE counts
// every child git, and a changed file at depth two needs a bounded handful.
func TestCommitFilesStaysProportionalToTheChange(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r.git")
	if err := InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := Open(dir)
	ref := "refs/heads/main"
	seed := map[string][]byte{}
	for i := 0; i < 200; i++ {
		seed[fmt.Sprintf("runs/r%03d/1/record.md", i)] = []byte("record\n")
	}
	seed["issues/change/issue.md"] = []byte("before\n")
	if _, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		for path, content := range seed {
			files[path] = content
		}
		return nil
	}, "seed", "test"); err != nil {
		t.Fatal(err)
	}

	trace := filepath.Join(t.TempDir(), "git.trace")
	traced := *g
	traced.ExtraEnv = append(traced.ExtraEnv, "GIT_TRACE="+trace)
	if _, err := CommitFiles(&traced, ref, func(files map[string][]byte) error {
		files["issues/change/issue.md"] = []byte("after\n")
		return nil
	}, "change", "test"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	// rev-parse, ls-tree, one cat-file --batch, one hash-object, three mktree
	// (issues/change, issues, root), commit-tree, update-ref. A full rewrite
	// starts one git per file and per directory: over 400 here.
	const limit = 20
	if starts := bytes.Count(data, []byte("built-in: git ")); starts > limit {
		t.Fatalf("one changed file started %d git processes (limit %d):\n%s", starts, limit, data)
	}
}

func treeID(t *testing.T, g *Repo, rev string) string {
	t.Helper()
	out, err := g.Run(nil, "rev-parse", "--verify", rev+"^{tree}")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func BenchmarkCommitFilesOneFile(b *testing.B) {
	dir := filepath.Join(b.TempDir(), "r.git")
	if err := InitBare(dir, "main"); err != nil {
		b.Fatal(err)
	}
	g := Open(dir)
	ref := "refs/heads/main"
	const unrelated = 2000
	if _, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		for i := 0; i < unrelated; i++ {
			files[fmt.Sprintf("runs/r%04d/1/record.md", i)] = []byte("record\n")
		}
		return nil
	}, "seed", "bench"); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		content := []byte(fmt.Sprintf("change %d\n", i))
		if _, err := CommitFiles(g, ref, func(files map[string][]byte) error {
			files["issues/one/issue.md"] = content
			return nil
		}, "change", "bench"); err != nil {
			b.Fatal(err)
		}
	}
}

// TestLsTreeRStreamStopsEarly proves the streaming listing stops calling the
// callback and kills git when the callback asks to stop, rather than decoding
// the whole tree first.
func TestLsTreeRStreamStopsEarly(t *testing.T) {
	files := map[string][]byte{}
	for i := 0; i < 50; i++ {
		files[fmt.Sprintf("dir/f%02d", i)] = []byte("x")
	}
	g := blobRepo(t, files)
	stop := fmt.Errorf("stop after prefix")
	count := 0
	err := g.LsTreeRStream("refs/heads/main", func(Entry) error {
		count++
		if count == 3 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatalf("LsTreeRStream error = %v, want sentinel", err)
	}
	if count != 3 {
		t.Fatalf("callback called %d times, want 3", count)
	}

	// A complete stream returns the same records as LsTreeR.
	var streamed []Entry
	if err := g.LsTreeRStream("refs/heads/main", func(e Entry) error {
		streamed = append(streamed, e)
		return nil
	}); err != nil {
		t.Fatalf("complete stream: %v", err)
	}
	want, err := g.LsTreeR("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(streamed) != fmt.Sprint(want) {
		t.Fatalf("streamed = %v, want %v", streamed, want)
	}
}

func TestCommitFileFromPreservesGitlinksAndUnchangedTrees(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r.git")
	if err := InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := Open(dir)
	ref := "refs/heads/main"
	seed, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		files["keep.txt"] = []byte("keep\n")
		files[".vole/workflows/agent.yaml"] = []byte("before\n")
		files["unrelated/large.txt"] = []byte("unrelated\n")
		return nil
	}, "seed", "test")
	if err != nil {
		t.Fatal(err)
	}
	rootEntries, err := g.LsTree(seed)
	if err != nil {
		t.Fatal(err)
	}
	// Add a gitlink entry (mode 160000, type commit) at the root. It points at
	// seed so the object exists; the tree writer must carry it through untouched.
	rootEntries = append(rootEntries, Entry{Mode: "160000", Type: "commit", SHA: seed, Name: "sub"})
	rootTree, err := g.MkTree(rootEntries)
	if err != nil {
		t.Fatal(err)
	}
	base, err := g.CommitTreeAs(rootTree, seed, "add gitlink", "test")
	if err != nil {
		t.Fatal(err)
	}
	before, err := g.LsTree(base)
	if err != nil {
		t.Fatal(err)
	}
	afterCommit, err := CommitFileFrom(g, base, ".vole/workflows/agent.yaml", []byte("after\n"), "update pin", "test")
	if err != nil {
		t.Fatalf("CommitFileFrom: %v", err)
	}
	content, err := g.BlobAt(afterCommit, ".vole/workflows/agent.yaml")
	if err != nil || string(content) != "after\n" {
		t.Fatalf("updated content = %q, %v", content, err)
	}
	if got, err := g.BlobAt(afterCommit, "keep.txt"); err != nil || string(got) != "keep\n" {
		t.Fatalf("keep.txt = %q, %v", got, err)
	}
	afterEntries, err := g.LsTree(afterCommit)
	if err != nil {
		t.Fatal(err)
	}
	find := func(es []Entry, name string) Entry {
		for _, e := range es {
			if e.Name == name {
				return e
			}
		}
		t.Fatalf("entry %q missing", name)
		return Entry{}
	}
	beforeSub, afterSub := find(before, "sub"), find(afterEntries, "sub")
	if afterSub != beforeSub {
		t.Fatalf("gitlink changed: %+v -> %+v", beforeSub, afterSub)
	}
	if find(before, "unrelated") != find(afterEntries, "unrelated") {
		t.Fatal("unrelated subtree was rewritten")
	}
}

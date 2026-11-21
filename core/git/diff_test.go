package git

// The diff is the input to every path gate: locks, protected scopes, CI path
// filters, the index refresh. A path that comes back in a different spelling
// than the one git stores is a gate that silently does not fire, so these tests
// use the filenames that make git quote and the ones that make tab-separated
// parsing ambiguous.

import "testing"

func TestDiffStatusKeepsPathsGitWouldQuote(t *testing.T) {
	g, rev := changeRepo(t)
	// changeRepo's second commit modifies readme, adds docs/guide.md, deletes
	// keep.txt and renames a path with a space and a non-ASCII byte.
	old, err := g.RevParse(rev + "^")
	if err != nil {
		t.Fatal(err)
	}
	next, err := g.RevParse(rev)
	if err != nil {
		t.Fatal(err)
	}
	status, err := g.DiffStatus(old, next)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"readme.md":     "M",
		"docs/guide.md": "A",
		"keep.txt":      "D",
		"old name.txt":  "D",
		"nëw name.txt":  "A",
	}
	for path, code := range want {
		if status[path] != code {
			t.Errorf("DiffStatus[%q] = %q, want %q (got %v)", path, status[path], code, status)
		}
	}
	for path := range status {
		if path == "" {
			t.Errorf("DiffStatus has an empty path: %v", status)
			continue
		}
		if path[0] == '"' {
			t.Errorf("DiffStatus kept git's quoted spelling %s: %v", path, status)
		}
	}
}

func TestDiffStatusPreservesAwkwardFileNames(t *testing.T) {
	files := map[string][]byte{
		"plain.txt":     []byte("one\n"),
		"with\ttab.txt": []byte("one\n"),
		" leading.txt":  []byte("one\n"),
		"trailing.txt ": []byte("one\n"),
		"café.txt":      []byte("one\n"),
	}
	g := blobRepo(t, files)
	old, err := g.RevParse("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CommitFiles(g, "refs/heads/main", func(dst map[string][]byte) error {
		for name := range files {
			dst[name] = []byte("two\n")
		}
		return nil
	}, "edit every awkward name", "test"); err != nil {
		t.Fatal(err)
	}
	next, err := g.RevParse("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	status, err := g.DiffStatus(old, next)
	if err != nil {
		t.Fatal(err)
	}
	for name := range files {
		if status[name] != "M" {
			t.Errorf("DiffStatus[%q] = %q, want M (got %v)", name, status[name], status)
		}
	}
}

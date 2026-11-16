package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMeasureClassifiesAndDeduplicatesHardLinks(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(rel string, data []byte) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("repos/demo.git/objects/aa/object", []byte("repo object"))
	write("lfs/objects/aa/bb/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", []byte("large object"))
	write("queue/spool/event", []byte("event"))
	write("instance.db", []byte("database"))
	write("audit.log", []byte("log"))

	before, err := Measure(root)
	if err != nil {
		t.Fatal(err)
	}
	cats := categoryMap(before)
	if cats["Repositories"].Files != 1 || cats["Databases"].Files != 1 || cats["Queue"].Files != 1 {
		t.Fatalf("categories = %+v", before.Categories)
	}
	lfsBytes := cats["LFS objects"].Bytes
	if cats["LFS objects"].Files != 1 || lfsBytes == 0 {
		t.Fatalf("LFS category = %+v", cats["LFS objects"])
	}
	if before.Disk.Total == 0 || before.Disk.Available == 0 {
		t.Fatalf("filesystem capacity = %+v", before.Disk)
	}

	// A repository's namespace is a hard link into the pool. It must not make the
	// same bytes count twice or move them into a different category.
	linked := filepath.Join(root, "lfs/repos/demo/aa/bb/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err := os.MkdirAll(filepath.Dir(linked), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "lfs/objects/aa/bb/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), linked); err != nil {
		t.Fatal(err)
	}
	after, err := Measure(root)
	if err != nil {
		t.Fatal(err)
	}
	afterCats := categoryMap(after)
	if afterCats["LFS objects"].Files != 1 || afterCats["LFS objects"].Bytes != lfsBytes {
		t.Fatalf("hard link changed LFS usage: before=%+v after=%+v", cats["LFS objects"], afterCats["LFS objects"])
	}
	if after.Bytes != before.Bytes || after.Files != before.Files {
		t.Fatalf("hard link changed total: before=%d/%d after=%d/%d", before.Bytes, before.Files, after.Bytes, after.Files)
	}
	var sum int64
	for _, c := range after.Categories {
		sum += c.Bytes
	}
	if sum != after.Bytes {
		t.Fatalf("categories sum to %d, total is %d", sum, after.Bytes)
	}
}

func categoryMap(st Stats) map[string]Category {
	out := make(map[string]Category, len(st.Categories))
	for _, c := range st.Categories {
		out[c.Name] = c
	}
	return out
}

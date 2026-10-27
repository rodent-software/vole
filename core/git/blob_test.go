package git

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// blobRepo is a bare repository whose main branch holds the files given. The
// tests here are about how bytes leave git, so they need real objects rather
// than fixtures.
func blobRepo(t *testing.T, files map[string][]byte) *Repo {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "r.git")
	if out, err := exec.Command("git", "init", "--bare", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("init: %v: %s", err, out)
	}
	g := Open(dir)
	if _, err := CommitFiles(g, "refs/heads/main", func(dst map[string][]byte) error {
		for name, data := range files {
			dst[name] = data
		}
		return nil
	}, "init", "test"); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestBlobSizeAndPrefix(t *testing.T) {
	body := bytes.Repeat([]byte("0123456789abcdef"), 4096) // 64 KiB
	g := blobRepo(t, map[string][]byte{"a.txt": body})

	size, err := g.BlobSize("refs/heads/main:a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if size != int64(len(body)) {
		t.Fatalf("BlobSize = %d, want %d", size, len(body))
	}

	head, truncated, err := g.BlobPrefixAt("refs/heads/main", "a.txt", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated {
		t.Fatal("BlobPrefixAt reported no truncation for a 64 KiB blob read at 1 KiB")
	}
	if len(head) != 1024 || !bytes.Equal(head, body[:1024]) {
		t.Fatalf("prefix = %d bytes, want the first 1024 bytes of the blob", len(head))
	}

	// A blob shorter than the cap comes back whole and says so.
	whole, truncated, err := g.BlobPrefixAt("refs/heads/main", "a.txt", int64(len(body))+10)
	if err != nil {
		t.Fatal(err)
	}
	if truncated {
		t.Fatal("BlobPrefixAt reported truncation for a cap larger than the blob")
	}
	if !bytes.Equal(whole, body) {
		t.Fatal("short read differs from the blob")
	}
}

func TestBlobSizes(t *testing.T) {
	g := blobRepo(t, map[string][]byte{
		"small": []byte("hi"),
		"big":   bytes.Repeat([]byte("x"), 5000),
	})
	tree, err := g.FlatTree("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := g.LsTreeR("refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	shas := make([]string, 0, len(entries))
	for _, e := range entries {
		shas = append(shas, e.SHA)
	}
	sizes, err := g.BlobSizes(shas)
	if err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 2 {
		t.Fatalf("BlobSizes returned %d entries, want 2: %v", len(sizes), sizes)
	}
	for _, e := range entries {
		if sizes[e.SHA] != int64(len(tree[e.Name])) {
			t.Fatalf("%s: size %d, want %d", e.Name, sizes[e.SHA], len(tree[e.Name]))
		}
	}
}

// TestStreamingLargeBlobDoesNotAllocate guards the bug this API exists for: a
// reader that copies a big blob to an io.Writer must not hold it. Before
// OpenBlob every read path called BlobAt, which allocated the object.
func TestStreamingLargeBlobDoesNotAllocate(t *testing.T) {
	const size = 16 << 20
	body := bytes.Repeat([]byte("v"), size)
	g := blobRepo(t, map[string][]byte{"huge.bin": body})
	body = nil

	stream, err := g.OpenBlobAt("refs/heads/main", "huge.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if stream.Size != size {
		t.Fatalf("Size = %d, want %d", stream.Size, size)
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var got int64
	buf := make([]byte, 32<<10)
	for {
		n, rerr := stream.Read(buf)
		got += int64(n)
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				t.Fatal(rerr)
			}
			break
		}
	}
	runtime.ReadMemStats(&after)

	if got != size {
		t.Fatalf("read %d bytes, want %d", got, size)
	}
	// The copy itself allocates nothing; allow slack for GC bookkeeping.
	if alloc := after.TotalAlloc - before.TotalAlloc; alloc > 4<<20 {
		t.Fatalf("streaming a %d byte blob allocated %d bytes", size, alloc)
	}
}

func TestPrefixReadStopsEarlyAndLeavesRepoUsable(t *testing.T) {
	g := blobRepo(t, map[string][]byte{
		"huge.bin": bytes.Repeat([]byte("v"), 4<<20),
		"tiny.txt": []byte("tiny"),
	})
	head, truncated, err := g.BlobPrefixAt("refs/heads/main", "huge.bin", 4096)
	if err != nil {
		t.Fatal(err)
	}
	if !truncated || len(head) != 4096 {
		t.Fatalf("got %d bytes, truncated=%v", len(head), truncated)
	}
	// The aborted read killed a cat-file process; the next read must not see a
	// half-consumed stream.
	small, err := g.BlobAt("refs/heads/main", "tiny.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(small) != "tiny" {
		t.Fatalf("tiny.txt = %q", small)
	}
}

func TestOpenBlobMissing(t *testing.T) {
	g := blobRepo(t, map[string][]byte{"a.txt": []byte("a")})
	if _, err := g.OpenBlobAt("refs/heads/main", "nope.txt"); err == nil {
		t.Fatal("OpenBlobAt accepted a path that does not exist")
	}
	if _, err := g.OpenBlob(""); err == nil {
		t.Fatal("OpenBlob accepted an empty revision")
	}
}

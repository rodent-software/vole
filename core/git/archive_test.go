package git

// A release tarball of a game project must contain the assets, not the LFS
// pointers that stand in for them. These tests drive the tar rewrite directly,
// with a resolver that returns bytes from a map, so the archive path is
// exercised without a server or a store.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"

	"rodent.software/vole/core/lfs"
)

func pointerFor(t *testing.T, data []byte) string {
	t.Helper()
	sum := sha256.Sum256(data)
	return string(lfs.Pointer{OID: hex.EncodeToString(sum[:]), Size: int64(len(data))}.Encode())
}

func readArchive(t *testing.T, body []byte, gzipped bool) map[string][]byte {
	t.Helper()
	var r io.Reader = bytes.NewReader(body)
	if gzipped {
		zr, err := gzip.NewReader(r)
		if err != nil {
			t.Fatalf("gzip: %v", err)
		}
		defer zr.Close()
		r = zr
	}
	out := map[string][]byte{}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("tar body %s: %v", hdr.Name, err)
		}
		out[hdr.Name] = data
	}
	return out
}

func archiveRepo(t *testing.T, files map[string][]byte) *Repo {
	t.Helper()
	return blobRepo(t, files)
}

func TestArchiveResolvingLFSReplacesPointers(t *testing.T) {
	asset := []byte("real texture bytes\x00\x01\x02")
	pointer := pointerFor(t, asset)
	files := map[string][]byte{
		".gitattributes": []byte("*.bin filter=lfs diff=lfs merge=lfs -text\n"),
		"art/hero.bin":   []byte(pointer),
		"readme.md":      []byte("hello\n"),
		"empty.txt":      {},
		// Larger than a pointer can be, and beginning with the same first line:
		// this is a real file that must pass through untouched.
		"big.bin": []byte(pointer + strings.Repeat("padding", 512)),
	}
	g := archiveRepo(t, files)
	resolve := func(oid string, size int64) (io.ReadCloser, error) {
		if size != int64(len(asset)) {
			t.Fatalf("resolver asked for %d bytes, pointer says %d", len(asset), size)
		}
		return io.NopCloser(bytes.NewReader(asset)), nil
	}

	for _, tc := range []struct {
		format  string
		gzipped bool
	}{
		{"tar", false},
		{"tar.gz", true},
	} {
		var buf bytes.Buffer
		if err := g.ArchiveResolvingLFS(&buf, "refs/heads/main", tc.format, "proj-v1/", resolve); err != nil {
			t.Fatalf("%s: %v", tc.format, err)
		}
		got := readArchive(t, buf.Bytes(), tc.gzipped)
		if string(got["proj-v1/art/hero.bin"]) != string(asset) {
			t.Fatalf("%s hero.bin = %q, want the stored asset", tc.format, got["proj-v1/art/hero.bin"])
		}
		if string(got["proj-v1/readme.md"]) != "hello\n" {
			t.Fatalf("%s readme = %q", tc.format, got["proj-v1/readme.md"])
		}
		if string(got["proj-v1/big.bin"]) != string(files["big.bin"]) {
			t.Fatalf("%s replaced a large file that only looks like a pointer", tc.format)
		}
		if !bytes.Equal(got["proj-v1/empty.txt"], nil) {
			t.Fatalf("%s empty file gained content", tc.format)
		}
	}
}

func TestArchiveResolvingLFSWithoutAResolverKeepsPointers(t *testing.T) {
	asset := []byte("asset")
	pointer := pointerFor(t, asset)
	g := archiveRepo(t, map[string][]byte{"art/hero.bin": []byte(pointer)})
	var buf bytes.Buffer
	if err := g.ArchiveResolvingLFS(&buf, "refs/heads/main", "tar", "", nil); err != nil {
		t.Fatal(err)
	}
	if got := readArchive(t, buf.Bytes(), false)["art/hero.bin"]; string(got) != pointer {
		t.Fatalf("nil resolver changed the pointer to %q", got)
	}
}

func TestArchiveResolvingLFSFailsWhenTheObjectIsMissing(t *testing.T) {
	pointer := pointerFor(t, []byte("gone"))
	g := archiveRepo(t, map[string][]byte{"art/hero.bin": []byte(pointer)})
	resolve := func(string, int64) (io.ReadCloser, error) {
		return nil, lfs.ErrNotFound
	}
	var buf bytes.Buffer
	err := g.ArchiveResolvingLFS(&buf, "refs/heads/main", "tar", "", resolve)
	if !errors.Is(err, lfs.ErrNotFound) {
		t.Fatalf("archive error = %v, want the missing object", err)
	}
}

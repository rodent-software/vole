package client

// The protocol client is tested against the real server handler rather than a
// mock: the framing, the status shape and the batch answer all have to agree with
// lfs, and a mock would agree with whatever this file happened to write.

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"

	"rodent.software/vole/core/lfs"
)

// transferSession starts the server side of an upload session over a pipe and
// returns a client holding the other end.
func transferSession(t *testing.T, store *lfs.Store) (*Transfer, func()) {
	t.Helper()
	return transferSessionOp(t, store, "upload")
}

func transferSessionOp(t *testing.T, store *lfs.Store, op string) (*Transfer, func()) {
	t.Helper()
	client, server := net.Pipe()
	tx := &Transfer{p: newPktConn(client, client)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tr := &lfs.Transfer{Store: store, Repo: "demo", CanRead: true, CanWrite: true}
		_ = tr.Serve(op, server, server)
	}()
	if err := tx.hello(); err != nil {
		t.Fatalf("version negotiation: %v", err)
	}
	return tx, func() {
		_ = client.Close()
		<-done
	}
}

func writeTempFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTransferClientUploadsAndVerifies(t *testing.T) {
	store := lfs.New(t.TempDir(), 1<<20)
	data := []byte("a signed release binary, conceptually\n")
	path := writeTempFile(t, "vole-linux-amd64", data)

	tx, done := transferSession(t, store)
	ptr, err := tx.Upload(path)
	done()
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	sum := sha256.Sum256(data)
	if want := hex.EncodeToString(sum[:]); ptr.OID != want {
		t.Fatalf("oid = %s, want %s", ptr.OID, want)
	}
	if ptr.Size != int64(len(data)) {
		t.Fatalf("size = %d, want %d", ptr.Size, len(data))
	}
	// The pointer's claim is checked against the store, not against the client.
	f, size, err := store.Open("demo", ptr.OID)
	if err != nil {
		t.Fatalf("object is not in the store: %v", err)
	}
	defer f.Close()
	got, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) || size != int64(len(data)) {
		t.Fatalf("stored %d bytes (%d claimed), want the file's %d", len(got), size, len(data))
	}
}

// TestTransferClientSkipsAnObjectTheStoreHas is the content-addressing payoff: the
// second attach of the same bytes transfers nothing, which is what makes
// re-uploading a 100 MiB binary after a failed push cheap.
func TestTransferClientSkipsAnObjectTheStoreHas(t *testing.T) {
	store := lfs.New(t.TempDir(), 1<<20)
	data := []byte("identical bytes, second upload\n")
	path := writeTempFile(t, "artifact", data)

	tx, done := transferSession(t, store)
	first, err := tx.Upload(path)
	done()
	if err != nil {
		t.Fatalf("first upload: %v", err)
	}

	tx, done = transferSession(t, store)
	second, err := tx.Upload(path)
	done()
	if err != nil {
		t.Fatalf("second upload: %v", err)
	}
	if first.OID != second.OID || first.Size != second.Size {
		t.Fatalf("second attach produced %+v, want %+v", second, first)
	}
	objects, bytes, err := store.Usage()
	if err != nil {
		t.Fatal(err)
	}
	if objects != 1 || bytes != int64(len(data)) {
		t.Fatalf("store holds %d objects / %d bytes, want 1 / %d", objects, bytes, len(data))
	}
}

// DownloadTo is the read half of the same transfer: it verifies the declared size
// and SHA-256 before installing the file, and leaves no partial file behind on a
// mismatch.
func TestTransferClientDownloadsAndVerifies(t *testing.T) {
	store := lfs.New(t.TempDir(), 1<<20)
	data := []byte("a build output handed to the next job\n")
	path := writeTempFile(t, "artifact", data)

	tx, done := transferSession(t, store)
	ptr, err := tx.Upload(path)
	done()
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	tx, done = transferSessionOp(t, store, "download")
	dest := filepath.Join(t.TempDir(), "downloaded")
	err = tx.DownloadTo(ptr.OID, ptr.Size, dest)
	done()
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("downloaded %q, want %q", got, data)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatalf("partial file remained after success: %v", err)
	}

	// A mismatched size is refused and the destination is not installed.
	tx, done = transferSessionOp(t, store, "download")
	bad := filepath.Join(t.TempDir(), "bad")
	err = tx.DownloadTo(ptr.OID, ptr.Size+1, bad)
	done()
	if err == nil {
		t.Fatal("a download with the wrong declared size was accepted")
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatalf("failed download left a destination: %v", err)
	}
}

func TestParseSSHRemote(t *testing.T) {
	cases := []struct {
		remote, host, port, path string
		wantErr                  bool
	}{
		{remote: "ssh://git@example.com/demo.git", host: "git@example.com", path: "/demo.git"},
		{remote: "ssh://git@example.com:2299/demo.git", host: "git@example.com", port: "2299", path: "/demo.git"},
		{remote: "git@example.com:demo.git", host: "git@example.com", path: "/demo.git"},
		{remote: "ssh://example.com", wantErr: true},
		{remote: "https://example.com/demo.git", wantErr: true},
	}
	for _, c := range cases {
		host, port, path, err := ParseSSHRemote(c.remote)
		if c.wantErr {
			if err == nil {
				t.Errorf("%q parsed as %s %s %s, want an error", c.remote, host, port, path)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.remote, err)
			continue
		}
		if host != c.host || port != c.port || path != c.path {
			t.Errorf("%q -> host=%q port=%q path=%q, want %q %q %q",
				c.remote, host, port, path, c.host, c.port, c.path)
		}
	}
}

package server_test

// End-to-end LFS tests. The client-driven one runs the real git-lfs binary when
// it is installed and skips otherwise; the protocol tests speak HTTP directly so
// the server's half is always checked.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/rodent-software/vole/forge"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rodent-software/vole/core/lfs"
)

func needGitLFS(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git-lfs"); err != nil {
		t.Skip("git-lfs is not installed; install it to exercise the LFS client protocol")
	}
}

// lfsRepo prepares a working clone that tracks *.bin through LFS.
func lfsRepo(t *testing.T, f *fixture) string {
	t.Helper()
	dir := workRepo(t, map[string]string{"readme.md": "lfs test\n"})
	if _, errs, err := f.git(dir, "lfs", "install", "--local"); err != nil {
		t.Fatalf("git lfs install: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(dir, "lfs", "track", "*.bin"); err != nil {
		t.Fatalf("git lfs track: %v\n%s", err, errs)
	}
	return dir
}

// TestLFSClientPushThenClone is the phase's first exit criterion: a clone pulls
// real objects through the HTTP proxy, and the push that put them there happened
// over SSH with no token of any kind.
func TestLFSClientPushThenClone(t *testing.T) {
	t.Parallel()
	needGitLFS(t)
	f := newFixture(t)
	f.publish(f.repo)

	dir := lfsRepo(t, f)
	payload := make([]byte, 256<<10)
	for i := range payload {
		payload[i] = byte(i * 7)
	}
	if err := os.WriteFile(filepath.Join(dir, "artifact.bin"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	wantOID := hex.EncodeToString(sum[:])

	if _, errs, err := f.git(dir, "add", "-A"); err != nil {
		t.Fatalf("add: %v\n%s", err, errs)
	}
	if _, errs, err := f.git(dir, "commit", "-qm", "artifact"); err != nil {
		t.Fatalf("commit: %v\n%s", err, errs)
	}
	if out, errs, err := f.git(dir, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %v\n%s%s", err, out, errs)
	}

	// The pointer, not the bytes, is what git received.
	if !f.srv.LFS.Has(f.repo, wantOID) {
		t.Fatalf("LFS object %s is not in the store after the push", wantOID)
	}

	// A fresh anonymous clone over HTTP, then a pull: the only source of the
	// bytes is this server.
	dst := filepath.Join(t.TempDir(), "clone")
	if _, errs, err := runGit(t, "", "clone", "-q", f.httpURL(f.repo), dst); err != nil {
		t.Fatalf("clone: %v\n%s", err, errs)
	}
	if _, errs, err := runGit(t, dst, "lfs", "install", "--local"); err != nil {
		t.Fatalf("git lfs install in the clone: %v\n%s", err, errs)
	}
	if _, errs, err := runGit(t, dst, "lfs", "pull"); err != nil {
		t.Fatalf("git lfs pull: %v\n%s", err, errs)
	}
	got, err := os.ReadFile(filepath.Join(dst, "artifact.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("cloned artifact is %d bytes and does not match the pushed %d", len(got), len(payload))
	}
}

// TestLFSPointerWithoutObjectIsRejected is the second exit criterion. --no-verify
// skips the client's own pre-push check, which is the only way to test the
// server's rule: the pointer is committed and pushed, its object never uploaded.
func TestLFSPointerWithoutObjectIsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	data := []byte("content that was never uploaded")
	missing := sha256.Sum256(data)
	oid := hex.EncodeToString(missing[:])
	pointer := "version https://git-lfs.github.com/spec/v1\noid sha256:" + oid +
		"\nsize " + strconv.Itoa(len(data)) + "\n"

	dir := workRepo(t, map[string]string{"artifacts/missing.bin": pointer})
	out, errs, err := f.git(dir, "push", "--no-verify", f.sshURL(f.repo), "main:refs/heads/main")
	if err == nil {
		t.Fatalf("push of a pointer with no object was accepted:\n%s%s", out, errs)
	}
	for _, want := range []string{oid[:12], "not on this server", "git lfs push"} {
		if !strings.Contains(errs, want) {
			t.Fatalf("rejection does not mention %q:\n%s", want, errs)
		}
	}

	// Nothing moved: the ref the push would have created is still absent.
	remote, _, err := f.git(dir, "ls-remote", f.sshURL(f.repo))
	if err != nil {
		t.Fatalf("ls-remote: %v", err)
	}
	if strings.Contains(remote, "refs/heads/main") {
		t.Fatalf("ref moved despite the rejection:\n%s", remote)
	}

	// After the object is uploaded, the same push is accepted.
	if _, _, err := f.srv.LFS.Put(f.repo, oid, int64(len(data)), bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if out, errs, err := f.git(dir, "push", "--no-verify", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push rejected even though the object is present: %v\nstdout:\n%s\nstderr:\n%s", err, out, errs)
	}
}

// TestLFSBatchProtocol covers the JSON side without a client, including the two
// refusals that keep the read-only-web / SSH-write split intact.
func TestLFSBatchProtocol(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	content := []byte("downloadable artifact")
	oid, err := f.srv.LFS.PutBytes(f.repo, content)
	if err != nil {
		t.Fatal(err)
	}
	missing := strings.Repeat("a", 64)

	post := func(body lfs.BatchRequest) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, f.httpURL(f.repo)+"/info/lfs/objects/batch", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", lfs.MediaType)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		got, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(got)
	}

	code, body := post(lfs.BatchRequest{
		Operation: "download",
		Objects:   []lfs.Object{{OID: oid, Size: int64(len(content))}, {OID: missing, Size: 4}},
	})
	if code != 200 {
		t.Fatalf("download batch = %d: %s", code, body)
	}
	var res lfs.BatchResponse
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatalf("batch response is not JSON: %v\n%s", err, body)
	}
	if len(res.Objects) != 2 {
		t.Fatalf("batch answered %d objects, want 2: %s", len(res.Objects), body)
	}
	if act, ok := res.Objects[0].Actions["download"]; !ok {
		t.Fatalf("no download action for a stored object: %s", body)
	} else {
		// The href must be fetchable as given: that is the whole contract.
		resp, err := http.Get(act.Href)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !bytes.Equal(got, content) {
			t.Fatalf("GET %s = %d, %d bytes", act.Href, resp.StatusCode, len(got))
		}
		if etag := resp.Header.Get("ETag"); etag != `"`+oid+`"` {
			t.Fatalf("ETag = %q, want the object id", etag)
		}
	}
	if res.Objects[1].Error == nil || res.Objects[1].Error.Code != 404 {
		t.Fatalf("missing object should carry a 404 error: %+v", res.Objects[1])
	}

	// Uploads are not accepted over HTTP, and say where they are accepted.
	code, body = post(lfs.BatchRequest{Operation: "upload", Objects: []lfs.Object{{OID: oid, Size: 1}}})
	if code != http.StatusForbidden || !strings.Contains(body, "SSH") {
		t.Fatalf("upload batch = %d: %s", code, body)
	}

	// The object endpoint refuses unknown ids rather than looking them up.
	if code, _ := f.get("/git/" + f.repo + ".git/info/lfs/objects/" + strings.Repeat("b", 64)); code != 404 {
		t.Fatalf("GET of an absent object = %d, want 404", code)
	}
}

// TestLFSIsHiddenInPrivateRepos mirrors the clone rule: a private repository
// answers 404 for LFS too, so the read surface never confirms that it exists.
func TestLFSIsHiddenInPrivateRepos(t *testing.T) {
	t.Parallel()
	f := newFixture(t) // deliberately not published
	oid, err := f.srv.LFS.PutBytes(f.repo, []byte("private artifact"))
	if err != nil {
		t.Fatal(err)
	}
	if code, body := f.get("/git/" + f.repo + ".git/info/lfs/objects/" + oid); code != 404 {
		t.Fatalf("object GET in a private repo = %d: %s", code, body)
	}
	raw, _ := json.Marshal(lfs.BatchRequest{Operation: "download", Objects: []lfs.Object{{OID: oid}}})
	req, _ := http.NewRequest(http.MethodPost, f.httpURL(f.repo)+"/info/lfs/objects/batch", bytes.NewReader(raw))
	req.Header.Set("Content-Type", lfs.MediaType)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("batch in a private repo = %d, want 404", resp.StatusCode)
	}
}

// The LFS object endpoint takes an arbitrary object id, so it is the one read path where
// "may this repository see these bytes" is a real question. A repository that does not
// hold the object answers 404 even though the store has the bytes and the id is exact.
func TestAnObjectIsNotFetchableThroughAnotherRepository(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.publish(f.repo)

	secret := []byte("an asset that belongs to one repository")
	oid, err := f.srv.LFS.PutBytes("somewhere-else", secret)
	if err != nil {
		t.Fatal(err)
	}

	// The bytes are in the shared store.
	if _, err := os.Stat(f.srv.LFS.ObjectPath(oid)); err != nil {
		t.Fatalf("the fixture did not store the object: %v", err)
	}
	// But not through this repository.
	code, _ := f.get("/git/" + f.repo + ".git/info/lfs/objects/" + oid)
	if code != 404 {
		t.Fatalf("another repository's object answered %d, want 404", code)
	}

	// Once the repository holds it, it is served — and deduplicated, not copied.
	if _, _, err := f.srv.LFS.Put(f.repo, oid, int64(len(secret)), bytes.NewReader(secret)); err != nil {
		t.Fatal(err)
	}
	code, body := f.get("/git/" + f.repo + ".git/info/lfs/objects/" + oid)
	if code != 200 || body != string(secret) {
		t.Fatalf("own object = %d %q", code, body)
	}
}

// An instance upgrading from the unscoped store has a pool and no namespaces. Rather than
// leaving every fetch broken until somebody reads an upgrade note, the server links the
// store on first boot.
func TestAnUnscopedStoreIsLinkedOnStartup(t *testing.T) {
	// Not parallel: it mutates the fixture's store layout before the server starts.
	f := newFixture(t)
	f.publish(f.repo)

	// A committed pointer, and the bytes in the shared pool, but no link — exactly what an
	// older instance looks like.
	secret := []byte("bytes an older instance already had")
	oid := fmt.Sprintf("%x", sha256.Sum256(secret))
	if _, _, err := f.srv.LFS.Put(f.repo, oid, int64(len(secret)), bytes.NewReader(secret)); err != nil {
		t.Fatal(err)
	}
	pointer := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(secret))
	work := workRepo(t, map[string]string{"art.psd": pointer})
	if _, errs, err := f.git(work, "push", f.sshURL(f.repo), "main:refs/heads/main"); err != nil {
		t.Fatalf("push: %s", errs)
	}
	// Remove the namespace, as an instance that never had one would have none.
	if err := os.RemoveAll(filepath.Join(f.cfg.LFSDir(), "repos")); err != nil {
		t.Fatal(err)
	}
	if f.srv.LFS.NamespaceExists() {
		t.Fatal("the namespace still exists")
	}
	// The repair pass, which is what the server runs at startup.
	repos, err := f.srv.Repos.List()
	if err != nil {
		t.Fatal(err)
	}
	scan := make([]forge.GCRepo, 0, len(repos))
	for _, m := range repos {
		scan = append(scan, forge.GCRepo{Name: m.Name, Dir: m.Dir})
	}
	if _, err := forge.GCLink(forge.GCOptions{Repos: scan, Store: f.srv.LFS}); err != nil {
		t.Fatal(err)
	}
	if !f.srv.LFS.Has(f.repo, oid) {
		t.Fatal("the repair did not restore the repository's view of its object")
	}
}

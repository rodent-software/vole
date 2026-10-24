package hook

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/lfs"
	"github.com/rodent-software/vole/internal/repo"
)

// filesFixture builds a repository whose first commit contains every file, which
// is enough to test what pre-receive sees at a pushed tip.
func filesFixture(t *testing.T, files map[string][]byte) *fixture {
	t.Helper()
	root := t.TempDir()
	st := repo.New(filepath.Join(root, "repos"), "/bin/true", testACLs(t, root))
	m, err := st.Create("demo", "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry("writer", "write"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	g := m.Git()
	tree, err := gitx.WriteFlatTree(g, files)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(tree, "", "initial")
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, m: m, head: commit, usersDB: testUsersDB(root)}
}

func pointerFor(content []byte) (lfs.Pointer, []byte) {
	sum := sha256.Sum256(content)
	p := lfs.Pointer{OID: hex.EncodeToString(sum[:]), Size: int64(len(content))}
	return p, p.Encode()
}

func testStore(t *testing.T) *lfs.Store { return lfs.New(t.TempDir(), 1<<20) }

func TestPointerWithoutObjectIsAProblem(t *testing.T) {
	t.Parallel()
	p, pointer := pointerFor([]byte("artifact bytes nobody uploaded"))
	f := filesFixture(t, map[string][]byte{"artifact.bin": pointer})

	code, out := f.runWith(Config{Actor: "writer", LFS: testStore(t)}, "refs/heads/main")
	if code == 0 {
		t.Fatalf("push accepted although the pointer names an object the server lacks:\n%s", out)
	}
	for _, want := range []string{p.OID[:12], "not on this server", "git lfs push"} {
		if !strings.Contains(out, want) {
			t.Fatalf("rejection does not mention %q:\n%s", want, out)
		}
	}
}

func TestPointerWithObjectIsAccepted(t *testing.T) {
	t.Parallel()
	content := []byte("artifact bytes that were uploaded")
	p, pointer := pointerFor(content)
	store := testStore(t)
	if _, _, err := store.Put("demo", p.OID, p.Size, bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	f := filesFixture(t, map[string][]byte{"artifact.bin": pointer})

	if code, out := f.runWith(Config{Actor: "writer", LFS: store}, "refs/heads/main"); code != 0 {
		t.Fatalf("push rejected although the object is present:\n%s", out)
	}
}

func TestPointerSizeMismatchIsAProblem(t *testing.T) {
	t.Parallel()
	content := []byte("artifact bytes that were uploaded")
	p, _ := pointerFor(content)
	store := testStore(t)
	if _, _, err := store.Put("demo", p.OID, p.Size, bytes.NewReader(content)); err != nil {
		t.Fatal(err)
	}
	// Same object id, a size that does not describe it: a client would stall or
	// truncate, so the pointer is not trusted.
	lying := lfs.Pointer{OID: p.OID, Size: p.Size + 10}.Encode()
	f := filesFixture(t, map[string][]byte{"artifact.bin": lying})

	code, out := f.runWith(Config{Actor: "writer", LFS: store}, "refs/heads/main")
	if code == 0 {
		t.Fatalf("push accepted with a pointer that misstates the size:\n%s", out)
	}
	if !strings.Contains(out, "bytes") {
		t.Fatalf("rejection does not explain the size mismatch:\n%s", out)
	}
}

func TestLargeBinaryIsWarnedAboutNotRejected(t *testing.T) {
	t.Parallel()
	binary := append(bytes.Repeat([]byte{0x00, 0x01, 0x02, 0x03}, 2000), 0xff)
	f := filesFixture(t, map[string][]byte{
		"assets/logo.png": binary,
		"README.md":       []byte("text\n"),
	})

	code, out := f.runWith(Config{Actor: "writer", LFS: testStore(t), LFSWarnBytes: 1024}, "refs/heads/main")
	if code != 0 {
		t.Fatalf("a large binary should be allowed with a warning, not rejected:\n%s", out)
	}
	for _, want := range []string{"warning", "assets/logo.png", `git lfs track "*.png"`, "git lfs migrate"} {
		if !strings.Contains(out, want) {
			t.Fatalf("warning does not mention %q:\n%s", want, out)
		}
	}
}

func TestTextFileIsNotWarnedAbout(t *testing.T) {
	t.Parallel()
	text := []byte(strings.Repeat("a line of prose\n", 500))
	f := filesFixture(t, map[string][]byte{"notes.md": text})
	code, out := f.runWith(Config{Actor: "writer", LFS: testStore(t), LFSWarnBytes: 1024}, "refs/heads/main")
	if code != 0 {
		t.Fatalf("push rejected: %s", out)
	}
	if strings.Contains(out, "warning") {
		t.Fatalf("a text file was flagged as a binary to move to LFS:\n%s", out)
	}
}

func TestDeletedPointerDoesNotBlockItsOwnRemoval(t *testing.T) {
	t.Parallel()
	// A broken pointer already in the tree must be removable; otherwise the only
	// way out of the mistake is rewriting history.
	root := t.TempDir()
	st := repo.New(filepath.Join(root, "repos"), "/bin/true", testACLs(t, root))
	m, err := st.Create("demo", "owner", "")
	if err != nil {
		t.Fatal(err)
	}
	a, err := m.ACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetEntry("writer", "write"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}
	g := m.Git()
	_, pointer := pointerFor([]byte("never uploaded"))
	badBlob, err := g.HashObject(pointer)
	if err != nil {
		t.Fatal(err)
	}
	goodBlob, err := g.HashObject([]byte("text\n"))
	if err != nil {
		t.Fatal(err)
	}
	clutter, err := g.MkTree([]gitx.Entry{
		{Mode: "100644", Type: "blob", SHA: badBlob, Name: "artifact.bin"},
		{Mode: "100644", Type: "blob", SHA: goodBlob, Name: "README.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c1, err := g.CommitTree(clutter, "", "add a pointer with no object")
	if err != nil {
		t.Fatal(err)
	}
	clean, err := g.MkTree([]gitx.Entry{
		{Mode: "100644", Type: "blob", SHA: goodBlob, Name: "README.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := g.CommitTree(clean, c1, "remove it")
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	code := PreReceive(Config{
		RepoDir: m.Dir,
		Actor:   "writer",
		LFS:     testStore(t),
		// The rules live in the instance database, so the gate needs it even when a
		// test is only about pointers.
		UsersDB: testUsersDB(root),
		In:      strings.NewReader(gitx.ZeroSHA + " " + c2 + " refs/heads/main\n"),
		Out:     &out,
	})
	if code != 0 {
		t.Fatalf("removing a broken pointer was rejected:\n%s", out.String())
	}
}

// The ACL helper is used above only through repo.Meta; keep the import honest.
var _ = acl.Write

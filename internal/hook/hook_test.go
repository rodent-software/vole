package hook

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rodent-software/vole/internal/access"
	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/repo"
)

type fixture struct {
	t       *testing.T
	m       *repo.Meta
	head    string
	usersDB string
}

func newFixture(t *testing.T, blob string) *fixture {
	t.Helper()
	root := t.TempDir()
	// Access rules live in the instance database, so a fixture that pushes has to give
	// the gate the same file the repository's rules were written to.
	acls := testACLs(t, root)
	st := repo.New(filepath.Join(root, "repos"), "/bin/true", acls)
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
	if err := a.SetEntry("reader", "read"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetACL(a, "test"); err != nil {
		t.Fatal(err)
	}

	g := m.Git()
	blobSHA, err := g.HashObject([]byte(blob))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := g.MkTree([]gitx.Entry{{Mode: "100644", Type: "blob", SHA: blobSHA, Name: "readme.md"}})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(tree, "", "initial")
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, m: m, head: commit, usersDB: testUsersDB(root)}
}

// testUsersDB is the instance database a test fixture uses: one file holding the
// roster and the access rules, which is what the server has.
func testUsersDB(root string) string { return filepath.Join(root, "users.db") }

func testACLs(t *testing.T, root string) *access.Store {
	t.Helper()
	acls, err := access.Open(testUsersDB(root))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { acls.Close() })
	return acls
}

func (f *fixture) run(actor, ref string, maxBlob int64) (int, string) {
	f.t.Helper()
	return f.runWith(Config{
		Actor:        actor,
		MaxBlobBytes: maxBlob,
	}, ref)
}

// runWith runs pre-receive with a full config, so LFS rules can be exercised.
func (f *fixture) runWith(cfg Config, ref string) (int, string) {
	f.t.Helper()
	cfg.RepoDir = f.m.Dir
	if cfg.UsersDB == "" {
		cfg.UsersDB = f.usersDB
	}
	var out bytes.Buffer
	cfg.In = strings.NewReader(gitx.ZeroSHA + " " + f.head + " " + ref + "\n")
	cfg.Out = &out
	return PreReceive(cfg), out.String()
}

func (f *fixture) setACL(mut func(*acl.ACL)) {
	f.t.Helper()
	a, err := f.m.ACL()
	if err != nil {
		f.t.Fatal(err)
	}
	mut(a)
	if err := f.m.SetACL(a, "test"); err != nil {
		f.t.Fatal(err)
	}
}

func TestOwnerCanPush(t *testing.T) {
	f := newFixture(t, "hello\n")
	if code, out := f.run("owner", "refs/heads/main", 0); code != 0 {
		t.Fatalf("owner push rejected: %s", out)
	}
	if code, out := f.run("writer", "refs/heads/feature/x", 0); code != 0 {
		t.Fatalf("writer push rejected: %s", out)
	}
}

func TestReadOnlyCannotPush(t *testing.T) {
	f := newFixture(t, "hello\n")
	code, out := f.run("reader", "refs/heads/main", 0)
	if code == 0 {
		t.Fatal("read-only user was allowed to push")
	}
	if !strings.Contains(out, "does not have write access") {
		t.Fatalf("message should name the reason, got: %s", out)
	}
	if !strings.Contains(out, "reader") {
		t.Fatalf("message should name the actor, got: %s", out)
	}
}

func TestAnonymousCannotPush(t *testing.T) {
	f := newFixture(t, "hello\n")
	code, out := f.run("", "refs/heads/main", 0)
	if code == 0 {
		t.Fatal("anonymous push was allowed")
	}
	if !strings.Contains(out, "must be authenticated") {
		t.Fatalf("unclear message: %s", out)
	}
}

// TestMetadataRefsAreServerOwned is the one that matters most: refs/vole/* holds
// the ACL itself, so a client that can write it can grant itself admin.
func TestMetadataRefsAreServerOwned(t *testing.T) {
	f := newFixture(t, "hello\n")
	for _, ref := range []string{"refs/vole/acl", "refs/vole/issues/000"} {
		code, out := f.run("owner", ref, 0)
		if code == 0 {
			t.Fatalf("owner was allowed to push %s", ref)
		}
		if !strings.Contains(out, "server-owned") {
			t.Fatalf("message for %s should explain ownership, got: %s", ref, out)
		}
	}
}

func TestProtectedBranch(t *testing.T) {
	f := newFixture(t, "hello\n")
	f.setACL(func(a *acl.ACL) { a.Protected = []string{"refs/heads/main"} })

	if code, out := f.run("writer", "refs/heads/main", 0); code == 0 {
		t.Fatal("writer was allowed to push a protected branch")
	} else if !strings.Contains(out, "protected") {
		t.Fatalf("message should mention protection: %s", out)
	}
	if code, out := f.run("writer", "refs/heads/topic", 0); code != 0 {
		t.Fatalf("protection leaked to an unprotected ref: %s", out)
	}
	if code, out := f.run("owner", "refs/heads/main", 0); code != 0 {
		t.Fatalf("admin must be able to push a protected branch: %s", out)
	}
}

func TestOversizedBlobRejected(t *testing.T) {
	f := newFixture(t, strings.Repeat("x", 4096))
	code, out := f.run("owner", "refs/heads/main", 1024)
	if code == 0 {
		t.Fatal("oversized blob was accepted")
	}
	if !strings.Contains(out, "over the 1024 byte limit") {
		t.Fatalf("message should state the limit: %s", out)
	}
	if code, out := f.run("owner", "refs/heads/main", 1<<20); code != 0 {
		t.Fatalf("blob under the limit was rejected: %s", out)
	}
}

func TestArbitraryRefsRejected(t *testing.T) {
	f := newFixture(t, "hello\n")
	code, out := f.run("owner", "refs/notes/commits", 0)
	if code == 0 {
		t.Fatal("push to an unrelated ref namespace was allowed")
	}
	if !strings.Contains(out, "only refs/heads") {
		t.Fatalf("unclear message: %s", out)
	}
}

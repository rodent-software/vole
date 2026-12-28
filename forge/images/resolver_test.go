package images

import (
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
)

const testDefinition = `version: v1alpha3
name: agent
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo hello
`

func newImageRepo(t *testing.T, name string, acl func(*access.ACL)) (*repo.Store, *repo.Meta, string) {
	t.Helper()
	root := t.TempDir()
	acls, err := access.Open(filepath.Join(root, "instance.db"))
	if err != nil {
		t.Fatal(err)
	}
	acls.AuditPath = filepath.Join(root, "audit.log")
	t.Cleanup(func() { acls.Close() })
	st := repo.New(filepath.Join(root, "repos"), "/bin/true", acls)
	m, err := st.Create(name, repo.CreateOptions{Owner: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if acl != nil {
		a, err := m.ACL()
		if err != nil {
			t.Fatal(err)
		}
		acl(a)
		if err := m.SetACL(a, "test"); err != nil {
			t.Fatal(err)
		}
	}
	g := m.Git()
	blob, err := g.HashObject([]byte(testDefinition))
	if err != nil {
		t.Fatal(err)
	}
	imagesTree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: "agent.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	voleTree, err := g.MkTree([]git.Entry{{Mode: "040000", Type: "tree", SHA: imagesTree, Name: "images"}})
	if err != nil {
		t.Fatal(err)
	}
	rootTree, err := g.MkTree([]git.Entry{{Mode: "040000", Type: "tree", SHA: voleTree, Name: ".vole"}})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(rootTree, "", "add image")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef("refs/heads/main", commit); err != nil {
		t.Fatal(err)
	}
	return st, m, commit
}

func TestResolverReadsExactCommitWithReadAccess(t *testing.T) {
	t.Parallel()
	st, _, commit := newImageRepo(t, "factory", func(a *access.ACL) {
		a.Default = access.Read.String()
	})
	r := Resolver{Repos: st, Actor: "alice"}
	got, err := r.ResolveImage("factory", ".vole/images/agent.yaml", commit)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got != testDefinition {
		t.Fatalf("content mismatch: %q", got)
	}
	// An anonymous reader can still resolve a public source repository, which is
	// what event-triggered runs use.
	if got, err := (Resolver{Repos: st}).ResolveImage("factory", ".vole/images/agent.yaml", commit); err != nil || got != testDefinition {
		t.Fatalf("anonymous public resolve = %q, %v", got, err)
	}
	// A commit that does not exist is refused at the exact commit.
	if _, err := r.ResolveImage("factory", ".vole/images/agent.yaml", strings.Repeat("a", 40)); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing commit error = %v", err)
	}
	if _, err := r.ResolveImage("factory", ".vole/images/missing.yaml", commit); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing file error = %v", err)
	}
	if _, err := r.ResolveImage("missing", ".vole/images/agent.yaml", commit); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing repo error = %v", err)
	}
}

func TestResolverEnforcesReadAccessAndDoesNotLeakContents(t *testing.T) {
	t.Parallel()
	st, _, commit := newImageRepo(t, "private", nil)
	r := Resolver{Repos: st, Actor: "outsider"}
	_, err := r.ResolveImage("private", ".vole/images/agent.yaml", commit)
	if err == nil || err.Error() != `repository "private" does not exist or is not accessible` {
		t.Fatalf("private access error = %v", err)
	}
	_, missingErr := r.ResolveImage("missing", ".vole/images/agent.yaml", commit)
	if missingErr == nil || missingErr.Error() != `repository "missing" does not exist or is not accessible` {
		t.Fatalf("missing repository error = %v", missingErr)
	}
	if strings.TrimPrefix(err.Error(), `repository "private"`) !=
		strings.TrimPrefix(missingErr.Error(), `repository "missing"`) {
		t.Fatalf("missing and private repositories are distinguishable: %v vs %v", missingErr, err)
	}
	if strings.Contains(err.Error(), "echo hello") || strings.Contains(err.Error(), "bootstrap") {
		t.Fatalf("error leaked file contents: %v", err)
	}
	// An instance admin can read a private repository and gets its bytes.
	admin := Resolver{Repos: st, Actor: "root", IsAdmin: func(string) bool { return true }}
	got, err := admin.ResolveImage("private", ".vole/images/agent.yaml", commit)
	if err != nil || got != testDefinition {
		t.Fatalf("admin resolve = %q, %v", got, err)
	}
}

func TestResolverRejectsMalformedReferences(t *testing.T) {
	t.Parallel()
	st, _, commit := newImageRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() })
	r := Resolver{Repos: st, Actor: "alice"}
	for _, tc := range []struct{ repo, path, ref string }{
		{"factory", ".vole/images/agent.yaml", "main"},
		{"factory", ".vole/images/../agent.yaml", commit},
		{"../factory", ".vole/images/agent.yaml", commit},
	} {
		if _, err := r.ResolveImage(tc.repo, tc.path, tc.ref); err == nil {
			t.Errorf("accepted %s:%s@%s", tc.repo, tc.path, tc.ref)
		}
	}
	// The digest is the exact bytes read at that commit.
	if ci.ImageDigest(testDefinition) == "" {
		t.Fatal("empty digest")
	}
}

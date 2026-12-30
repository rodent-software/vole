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

func TestResolverReadsPublicExactCommit(t *testing.T) {
	t.Parallel()
	st, _, commit := newImageRepo(t, "factory", func(a *access.ACL) {
		a.Default = access.Read.String()
	})
	r := Resolver{Repos: st}
	got, err := r.ResolveImage("factory", ".vole/images/agent.yaml", commit)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if got != testDefinition {
		t.Fatalf("content mismatch: %q", got)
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

func TestResolverRejectsPrivateAndMissingSourcesWithoutLeakingContents(t *testing.T) {
	t.Parallel()
	st, _, commit := newImageRepo(t, "private", nil)
	r := Resolver{Repos: st}
	_, err := r.ResolveImage("private", ".vole/images/agent.yaml", commit)
	if err == nil || err.Error() != `repository "private" does not exist or is not accessible` {
		t.Fatalf("private source error = %v", err)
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
}

func TestResolverRejectsMalformedReferences(t *testing.T) {
	t.Parallel()
	st, _, commit := newImageRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() })
	r := Resolver{Repos: st}
	for _, tc := range []struct{ repo, path, ref string }{
		{"factory", ".vole/images/agent.yaml", "refs/remotes/origin/main"},
		{"factory", ".vole/images/agent.yaml", "deadbeef1"},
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

func TestResolverRejectsOversizedDefinition(t *testing.T) {
	t.Parallel()
	st, m, _ := newImageRepo(t, "factory", func(a *access.ACL) {
		a.Default = access.Read.String()
	})
	oversized := strings.Repeat("x", ci.MaxImageFileBytes+1)
	commit, err := git.CommitFiles(m.Git(), "refs/heads/main", func(tree map[string][]byte) error {
		tree[".vole/images/agent.yaml"] = []byte(oversized)
		return nil
	}, "oversized", "owner")
	if err != nil {
		t.Fatal(err)
	}
	r := Resolver{Repos: st}
	_, err = r.ResolveImage("factory", ".vole/images/agent.yaml", commit)
	if err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversized definition error = %v", err)
	}
}

func TestResolverResolvesBranchesTagsAndAmbiguity(t *testing.T) {
	t.Parallel()
	st, m, commit := newImageRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() })
	r := Resolver{Repos: st}

	for _, ref := range []string{"refs/heads/main", "main"} {
		res, err := r.ResolveImagePin("factory", ".vole/images/agent.yaml", ref)
		if err != nil || res.Content != testDefinition || res.Commit != commit {
			t.Fatalf("%s: res=%+v err=%v, want commit %s", ref, res, err, commit)
		}
	}

	// A lightweight tag resolves to its commit.
	if err := m.Git().UpdateRef("refs/tags/v1.0.0", commit); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"refs/tags/v1.0.0", "v1.0.0"} {
		res, err := r.ResolveImagePin("factory", ".vole/images/agent.yaml", ref)
		if err != nil || res.Commit != commit {
			t.Fatalf("%s: res=%+v err=%v", ref, res, err)
		}
	}

	// An annotated tag peels through the tag object to the same commit.
	if err := m.Git().WriteAnnotatedTag("v2.0.0", commit, "release", "owner", false); err != nil {
		t.Fatal(err)
	}
	res, err := r.ResolveImagePin("factory", ".vole/images/agent.yaml", "refs/tags/v2.0.0")
	if err != nil || res.Commit != commit {
		t.Fatalf("annotated tag: res=%+v err=%v", res, err)
	}

	// A bare name present as both a branch and a tag is ambiguous.
	if err := m.Git().UpdateRef("refs/tags/main", commit); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResolveImagePin("factory", ".vole/images/agent.yaml", "main"); err == nil ||
		!strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous bare ref error = %v", err)
	}
	// The full refs remain unambiguous.
	if res, err := r.ResolveImagePin("factory", ".vole/images/agent.yaml", "refs/heads/main"); err != nil || res.Commit != commit {
		t.Fatalf("refs/heads/main after ambiguity: res=%+v err=%v", res, err)
	}
}

func TestResolverMutableBranchTracksTipButExactCommitStaysPinned(t *testing.T) {
	t.Parallel()
	st, m, first := newImageRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() })
	r := Resolver{Repos: st}
	oldRes, err := r.ResolveImagePin("factory", ".vole/images/agent.yaml", "refs/heads/main")
	if err != nil || oldRes.Commit != first {
		t.Fatalf("initial branch resolve = %+v, %v", oldRes, err)
	}
	next := strings.Replace(testDefinition, "echo hello", "echo changed", 1)
	second, err := git.CommitFiles(m.Git(), "refs/heads/main", func(tree map[string][]byte) error {
		tree[".vole/images/agent.yaml"] = []byte(next)
		return nil
	}, "change image", "owner")
	if err != nil {
		t.Fatal(err)
	}
	newRes, err := r.ResolveImagePin("factory", ".vole/images/agent.yaml", "refs/heads/main")
	if err != nil || newRes.Commit != second || newRes.Content != next {
		t.Fatalf("branch did not follow new tip: %+v, %v", newRes, err)
	}
	oldAgain, err := r.ResolveImagePin("factory", ".vole/images/agent.yaml", oldRes.Commit)
	if err != nil || oldAgain.Commit != first || oldAgain.Content != testDefinition {
		t.Fatalf("exact commit pin changed after branch move: %+v, %v", oldAgain, err)
	}
}

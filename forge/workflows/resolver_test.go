package workflows

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
)

type treeFile struct {
	content string
	mode    string
}

func writeTestTree(t *testing.T, g *git.Repo, files map[string]treeFile) string {
	t.Helper()
	type node struct {
		files map[string]treeFile
		dirs  map[string]*node
	}
	root := &node{files: map[string]treeFile{}, dirs: map[string]*node{}}
	for p, f := range files {
		parts := strings.Split(p, "/")
		cur := root
		for _, part := range parts[:len(parts)-1] {
			if cur.dirs[part] == nil {
				cur.dirs[part] = &node{files: map[string]treeFile{}, dirs: map[string]*node{}}
			}
			cur = cur.dirs[part]
		}
		cur.files[parts[len(parts)-1]] = f
	}
	var write func(n *node) (string, error)
	write = func(n *node) (string, error) {
		var entries []git.Entry
		for name, f := range n.files {
			mode := f.mode
			if mode == "" {
				mode = "100644"
			}
			blob, err := g.HashObject([]byte(f.content))
			if err != nil {
				return "", err
			}
			entries = append(entries, git.Entry{Mode: mode, Type: "blob", SHA: blob, Name: name})
		}
		for name, d := range n.dirs {
			sha, err := write(d)
			if err != nil {
				return "", err
			}
			entries = append(entries, git.Entry{Mode: "040000", Type: "tree", SHA: sha, Name: name})
		}
		return g.MkTree(entries)
	}
	tree, err := write(root)
	if err != nil {
		t.Fatal(err)
	}
	commit, err := g.CommitTree(tree, "", "library")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef("refs/heads/main", commit); err != nil {
		t.Fatal(err)
	}
	return commit
}

func newLibraryRepo(t *testing.T, name string, acl func(*access.ACL), files map[string]treeFile) (*repo.Store, *repo.Meta, string) {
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
	commit := writeTestTree(t, m.Git(), files)
	return st, m, commit
}

func TestResolverReadsPublicExactCommitWithModes(t *testing.T) {
	t.Parallel()
	files := map[string]treeFile{
		".vole/jobs/reviewer.yaml": {content: "version: 1\nname: reviewer\n"},
		".vole/images/agent.yaml":  {content: "version: v1alpha3\nname: agent\n"},
		".vole/agents/review.sh":   {content: "#!/bin/sh\necho a\n", mode: "100755"},
	}
	st, m, commit := newLibraryRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() }, files)
	r := Resolver{Repos: st}
	got, err := r.ResolveLibrary("factory", commit)
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("files = %+v", got)
	}
	modes := map[string]uint32{}
	for _, f := range got {
		modes[f.Path] = f.Mode
	}
	if modes[".vole/agents/review.sh"] != ci.LibraryFileExec || modes[".vole/jobs/reviewer.yaml"] != ci.LibraryFileMode {
		t.Fatalf("modes = %v", modes)
	}
	if _, err := ci.ValidateLibraryFiles(got); err != nil {
		t.Fatalf("resolved library invalid: %v", err)
	}

	// A wrong commit cannot return other bytes: every commit is its own pin.
	next, err := git.CommitFiles(m.Git(), "refs/heads/main", func(tree map[string][]byte) error {
		tree[".vole/agents/review.sh"] = []byte("#!/bin/sh\necho b\n")
		return nil
	}, "second", "owner")
	if err != nil {
		t.Fatal(err)
	}
	second, err := r.ResolveLibrary("factory", next)
	if err != nil {
		t.Fatalf("resolve second: %v", err)
	}
	firstDigest, _ := ci.ValidateLibraryFiles(got)
	secondDigest, _ := ci.ValidateLibraryFiles(second)
	if firstDigest == secondDigest {
		t.Fatal("different commits produced the same pinned library digest")
	}
	again, err := r.ResolveLibrary("factory", commit)
	if err != nil {
		t.Fatal(err)
	}
	if d, _ := ci.ValidateLibraryFiles(again); d != firstDigest {
		t.Fatalf("older commit bytes changed: %s != %s", d, firstDigest)
	}
}

func TestResolverScopesListingToVoleTree(t *testing.T) {
	t.Parallel()
	files := map[string]treeFile{
		".vole/agents/review.sh": {content: "#!/bin/sh\necho ok\n", mode: "100755"},
		"huge.txt":               {content: strings.Repeat("x", ci.MaxLibraryBytes+1)},
	}
	st, m, commit := newLibraryRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() }, files)
	r := Resolver{Repos: st}
	got, err := r.ResolveLibrary("factory", commit)
	if err != nil {
		t.Fatalf("resolve with large non-library file: %v", err)
	}
	if len(got) != 1 || got[0].Path != ".vole/agents/review.sh" {
		t.Fatalf("resolved files = %+v, want only the .vole tree", got)
	}

	withoutVole := writeTestTree(t, m.Git(), map[string]treeFile{
		"README.md": {content: "no library here\n"},
	})
	none, err := ci.ReadLibraryTree(m.Git(), withoutVole)
	if err != nil || len(none) != 0 {
		t.Fatalf("library without .vole tree = %+v, %v; want empty without error", none, err)
	}
}

func TestResolverRejectsPrivateAndMissingWithoutLeaking(t *testing.T) {
	t.Parallel()
	const marker = "PRIVATE-LIBRARY-MARKER"
	files := map[string]treeFile{".vole/agents/secret.sh": {content: marker}}
	st, _, commit := newLibraryRepo(t, "private", nil, files)
	r := Resolver{Repos: st}
	_, privErr := r.ResolveLibrary("private", commit)
	_, missingErr := r.ResolveLibrary("missing", commit)
	want := func(name string) string {
		return fmt.Sprintf("repository %q does not exist or is not accessible", name)
	}
	if privErr == nil || privErr.Error() != want("private") {
		t.Fatalf("private error = %v", privErr)
	}
	if missingErr == nil || missingErr.Error() != want("missing") {
		t.Fatalf("missing error = %v", missingErr)
	}
	if strings.Contains(privErr.Error(), marker) {
		t.Fatalf("error leaked library contents: %v", privErr)
	}
}

func TestResolverRejectsMalformedAndOversizedLibraries(t *testing.T) {
	t.Parallel()
	st, m, commit := newLibraryRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() }, map[string]treeFile{
		".vole/agents/review.sh": {content: "#!/bin/sh\n"},
	})
	r := Resolver{Repos: st}
	if _, err := r.ResolveLibrary("factory", "refs/remotes/origin/main"); err == nil {
		t.Fatal("unsupported ref namespace accepted")
	}
	if _, err := r.ResolveLibrary("factory", "deadbeef1"); err == nil {
		t.Fatal("short SHA accepted")
	}
	if _, err := r.ResolveLibrary("../factory", commit); err == nil {
		t.Fatal("traversal repo accepted")
	}
	if _, err := r.ResolveLibrary("factory", strings.Repeat("a", 40)); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("missing commit error = %v", err)
	}
	over := strings.Repeat("x", ci.MaxLibraryBytes+1)
	if _, err := git.CommitFiles(m.Git(), "refs/heads/main", func(tree map[string][]byte) error {
		tree[".vole/agents/big.sh"] = []byte(over)
		return nil
	}, "big", "owner"); err != nil {
		t.Fatal(err)
	}
	bigCommit, _ := m.Git().RevParse("refs/heads/main")
	if _, err := r.ResolveLibrary("factory", bigCommit); err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("oversized library error = %v", err)
	}

	// Too many files and control characters in paths are refused by the shared
	// tree reader.
	many := map[string]treeFile{".vole/ok": {content: "ok"}}
	for i := 0; i < ci.MaxLibraryFiles; i++ {
		many[fmt.Sprintf(".vole/f%03d", i)] = treeFile{content: "x"}
	}
	tooManyCommit := writeTestTree(t, m.Git(), many)
	if _, err := r.ResolveLibrary("factory", tooManyCommit); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("too many library files error = %v", err)
	}
	badName := writeTestTree(t, m.Git(), map[string]treeFile{".vole/bad\nname": {content: "x"}})
	if _, err := r.ResolveLibrary("factory", badName); err == nil || !strings.Contains(err.Error(), "path") {
		t.Fatalf("control-character path error = %v", err)
	}
}

func TestResolverAcceptsLibraryPathAtLengthBoundary(t *testing.T) {
	t.Parallel()
	path := ".vole/" + strings.Repeat("a", ci.MaxLibraryPathBytes-len(".vole/"))
	st, _, commit := newLibraryRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() }, map[string]treeFile{
		path: {content: "x"},
	})
	r := Resolver{Repos: st}
	got, err := r.ResolveLibrary("factory", commit)
	if err != nil {
		t.Fatalf("ResolveLibrary at path boundary: %v", err)
	}
	if len(got) != 1 || got[0].Path != path {
		t.Fatalf("resolved files = %+v", got)
	}
}

func TestResolverRejectsAliasingLibraryPaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		files map[string]treeFile
	}{
		{"case file collision", map[string]treeFile{
			".vole/agents/Review.sh": {content: "a"},
			".vole/agents/review.sh": {content: "b"},
		}},
		{"ASCII i/I file collision", map[string]treeFile{
			".vole/agents/i.sh": {content: "a"},
			".vole/agents/I.sh": {content: "b"},
		}},
		{"case directory collision", map[string]treeFile{
			".vole/Agents/review.sh": {content: "a"},
			".vole/agents/other.sh":  {content: "b"},
		}},
		{"file directory collision", map[string]treeFile{
			".vole/Agents":           {content: "a"},
			".vole/agents/review.sh": {content: "b"},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, _, commit := newLibraryRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() }, tc.files)
			r := Resolver{Repos: st}
			if _, err := r.ResolveLibrary("factory", commit); err == nil || !strings.Contains(err.Error(), "collide") {
				t.Fatalf("ResolveLibrary error = %v, want collision rejection", err)
			}
		})
	}
}

func TestResolverRejectsNonPortableLibraryPaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		path string
		want string
	}{
		{"non-ASCII file", ".vole/agents/caf\u00e9.sh", "ASCII"},
		{"dotless i", ".vole/agents/\u0131.sh", "ASCII"},
		{"case variant git metadata", ".vole/.GIT/config", "git metadata"},
		{"trailing dot component", ".vole/dir./file.sh", "dot or space"},
		{"trailing space component", ".vole/dir /file.sh", "dot or space"},
		{"non-allowlisted character", ".vole/agents/a$b.sh", "allowlist"},
		{"overlong path component", ".vole/" + strings.Repeat("a", ci.MaxLibraryPathComponentBytes+1), "component"},
		{"overlong relative path", ".vole/" + strings.Repeat("a", ci.MaxLibraryPathBytes-len(".vole/")+1), "limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, _, commit := newLibraryRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() }, map[string]treeFile{
				tc.path: {content: "x"},
			})
			r := Resolver{Repos: st}
			if _, err := r.ResolveLibrary("factory", commit); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ResolveLibrary error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestResolverResolvesBranchesTagsAndAmbiguity(t *testing.T) {
	t.Parallel()
	files := map[string]treeFile{
		".vole/jobs/reviewer.yaml": {content: "version: 1\nname: reviewer\n"},
	}
	st, m, commit := newLibraryRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() }, files)
	r := Resolver{Repos: st}

	for _, ref := range []string{"refs/heads/main", "main"} {
		res, err := r.ResolveLibraryPin("factory", ref)
		if err != nil || len(res.Files) != 1 || res.Commit != commit {
			t.Fatalf("%s: res=%+v err=%v", ref, res, err)
		}
	}
	if err := m.Git().UpdateRef("refs/tags/v1.0.0", commit); err != nil {
		t.Fatal(err)
	}
	if res, err := r.ResolveLibraryPin("factory", "refs/tags/v1.0.0"); err != nil || res.Commit != commit {
		t.Fatalf("lightweight tag: res=%+v err=%v", res, err)
	}
	if err := m.Git().WriteAnnotatedTag("v2.0.0", commit, "release", "owner", false); err != nil {
		t.Fatal(err)
	}
	if res, err := r.ResolveLibraryPin("factory", "refs/tags/v2.0.0"); err != nil || res.Commit != commit {
		t.Fatalf("annotated tag: res=%+v err=%v", res, err)
	}
	if err := m.Git().UpdateRef("refs/tags/main", commit); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ResolveLibraryPin("factory", "main"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous bare ref error = %v", err)
	}
	if res, err := r.ResolveLibraryPin("factory", "refs/heads/main"); err != nil || res.Commit != commit {
		t.Fatalf("refs/heads/main after ambiguity: res=%+v err=%v", res, err)
	}
}

func TestResolverMutableBranchTracksTipButExactCommitStaysPinned(t *testing.T) {
	t.Parallel()
	st, m, first := newLibraryRepo(t, "factory", func(a *access.ACL) { a.Default = access.Read.String() }, map[string]treeFile{
		".vole/jobs/reviewer.yaml": {content: "version: 1\nname: first\n"},
	})
	r := Resolver{Repos: st}
	oldRes, err := r.ResolveLibraryPin("factory", "refs/heads/main")
	if err != nil || oldRes.Commit != first {
		t.Fatalf("initial branch resolve = %+v, %v", oldRes, err)
	}
	second, err := git.CommitFiles(m.Git(), "refs/heads/main", func(tree map[string][]byte) error {
		tree[".vole/jobs/reviewer.yaml"] = []byte("version: 1\nname: second\n")
		return nil
	}, "change library", "owner")
	if err != nil {
		t.Fatal(err)
	}
	newRes, err := r.ResolveLibraryPin("factory", "refs/heads/main")
	if err != nil || newRes.Commit != second {
		t.Fatalf("branch did not follow new tip: %+v, %v", newRes, err)
	}
	oldAgain, err := r.ResolveLibraryPin("factory", oldRes.Commit)
	if err != nil || oldAgain.Commit != first {
		t.Fatalf("exact commit pin changed after branch move: %+v, %v", oldAgain, err)
	}
}

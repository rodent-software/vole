package landing

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/access"
)

type errorResolver func(repo, ref string) ([]ci.LibraryFile, error)

func (f errorResolver) ResolveLibrary(repo, ref string) ([]ci.LibraryFile, error) {
	return f(repo, ref)
}

func (f errorResolver) ResolveImage(repo, path, ref string) (string, error) {
	return "", errors.New(`repository "` + repo + `" does not exist or is not accessible`)
}

func TestRequiredReusableWorkflowJobSkippedIsNotAWait(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	base := f.commit("", "readme.md", "v1\n", "base")
	if err := f.g.UpdateRef("refs/heads/main", base); err != nil {
		t.Fatal(err)
	}
	workflow := `version: 1
jobs:
  review:
    uses: factory/.vole/workflows/reviewer.yaml@0123456789abcdef0123456789abcdef01234567
`
	blob, err := f.g.HashObject([]byte(workflow))
	if err != nil {
		t.Fatal(err)
	}
	workflows, err := f.g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: "ci.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	vole, err := f.g.MkTree([]git.Entry{{Mode: "040000", Type: "tree", SHA: workflows, Name: "workflows"}})
	if err != nil {
		t.Fatal(err)
	}
	root, err := f.g.MkTree([]git.Entry{{Mode: "040000", Type: "tree", SHA: vole, Name: ".vole"}})
	if err != nil {
		t.Fatal(err)
	}
	head, err := f.g.CommitTree(root, base, "ci")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.g.UpdateRef("refs/heads/topic", head); err != nil {
		t.Fatal(err)
	}
	f.rules(func(a *access.ACL) {
		a.Protected = []string{"refs/heads/main"}
		n := 1
		a.ApprovalsRequired = &n
		yes := true
		a.ChecksRequired = &yes
	})
	store, err := runs.Open(filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	gate := f.gate("reviewer", access.Maintain)
	gate.Runs = func() (*runs.Store, error) { return store, nil }
	gate.Images = errorResolver(func(repo, ref string) ([]ci.LibraryFile, error) {
		return nil, errors.New(`repository "` + repo + `" does not exist or is not accessible`)
	})

	gaps, wait, err := gate.CheckSummary(head, "main")
	if err != nil {
		t.Fatal(err)
	}
	if wait {
		t.Fatalf("skipped reusable workflow job was reported as a wait: %v", gaps)
	}
	if len(gaps) != 1 || !strings.Contains(gaps[0], "not accessible") ||
		!strings.Contains(gaps[0], "reusable workflow") || !strings.Contains(gaps[0], "review") {
		t.Fatalf("gaps = %v, want one reusable-workflow gap naming the error and job", gaps)
	}

	f.review("keenan", head, "reviewer")
	if _, err := gate.Check("main", head, base); err == nil || !strings.Contains(err.Error(), "not accessible") {
		t.Fatalf("Check = %v, want a refusal naming the library error", err)
	}
}
